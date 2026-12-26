// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

func (a *app) usageExternalCommand() *cobra.Command {
	var query cli.ExternalUsageQuery
	cmd := &cobra.Command{
		Use:   "external",
		Short: "Show and report the usage of sessions outside windkraft",
		Long: "Sums the requests of Claude Code sessions outside windkraft on a range of UTC days, the last 30 without --from and --to: one row per computer, account and model, the most tokens first. The cost is an estimate at list price.\n" +
			"enable sets this computer up to report its sessions by itself, status shows how that goes and disable ends it.",
		Example: "  windkraft usage external\n  windkraft usage external --from 2026-12-01 --account claude-a -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			for _, f := range []struct{ name, day string }{{"from", query.From}, {"to", query.To}} {
				if _, err := time.Parse(time.DateOnly, f.day); f.day != "" && err != nil {
					return usagef("--%s is a day as YYYY-MM-DD, not %q", f.name, f.day)
				}
			}
			return a.externalUsage(cmd.Context(), query)
		},
	}
	f := cmd.Flags()
	f.StringVar(&query.From, "from", "", "the first day, UTC, as YYYY-MM-DD (default 29 days before --to)")
	f.StringVar(&query.To, "to", "", "the last day, UTC, as YYYY-MM-DD, inclusive (default today)")
	f.StringVar(&query.Account, "account", "", "only the sessions of this provider account")
	cmd.AddCommand(a.usageExternalEnable(), a.usageExternalDisable(), a.usageExternalStatus(), a.usageExternalHook(), a.usageExternalSend())
	return cmd
}

func (a *app) externalUsage(ctx context.Context, query cli.ExternalUsageQuery) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	report, err := c.ExternalUsage(ctx, query)
	if err != nil {
		return err
	}
	if a.output == "json" {
		return a.json(report)
	}
	_, _ = fmt.Fprintf(a.stdout, "External sessions from %s to %s (UTC days)\n", report.From, report.To)
	if len(report.Rows) == 0 {
		_, _ = fmt.Fprintln(a.stdout, "No usage. \"windkraft usage external enable\" sets a computer up to report its sessions.")
		return nil
	}
	w := a.table()
	_, _ = fmt.Fprintln(w, "NAME\tACCOUNT\tMODEL\tSESSIONS\tINPUT\tOUTPUT\tCACHE READ\tCACHE WRITE\tCACHED\tCOST USD\tLAST REQUEST")
	row := func(name, account, model string, sessions int64, s gen.UsageSums, last string) {
		cached := "-"
		if s.CacheShare != nil {
			cached = shareText(*s.CacheShare)
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%d\t%d\t%d\t%d\t%s\t%.2f\t%s\n", name, account, model, sessions,
			s.InputTokens, s.OutputTokens, s.CacheReadTokens, s.CacheCreationTokens, cached, s.CostUsd, last)
	}
	for _, r := range report.Rows {
		row(oneLine(r.Name), oneLine(r.Account), oneLine(r.Model), r.Sessions, gen.UsageSums{
			InputTokens: r.InputTokens, OutputTokens: r.OutputTokens, CacheReadTokens: r.CacheReadTokens,
			CacheCreationTokens: r.CacheCreationTokens, CacheShare: r.CacheShare, CostUsd: r.CostUsd,
		}, bucketTime(r.LastRequestAt))
	}
	t := report.Totals
	totals := gen.UsageSums{
		InputTokens: t.InputTokens, OutputTokens: t.OutputTokens, CacheReadTokens: t.CacheReadTokens,
		CacheCreationTokens: t.CacheCreationTokens, CacheShare: t.CacheShare, CostUsd: t.CostUsd,
		Requests: t.Requests, CostedRequests: t.CostedRequests, EstimatedRequests: t.EstimatedRequests,
	}
	row("TOTAL", "", "", t.Sessions, totals, "")
	if err := w.Flush(); err != nil {
		return err
	}
	a.costNotes(totals)
	return nil
}

// reportDirs are the config directory of the command and the folder of Claude
// Code whose setup a command works on.
func (a *app) reportDirs() (configDir, claudeDir string, err error) {
	if a.output != "text" && a.output != "json" {
		return "", "", usagef("--output is %q: use text or json", a.output)
	}
	if v, _ := a.lookup(cli.EnvNoConfig); strings.TrimSpace(v) != "" {
		return "", "", usagef("%s is set, so the config directory is not used", cli.EnvNoConfig)
	}
	if configDir, err = cli.ConfigDir(a.lookup, runtime.GOOS); err != nil {
		return "", "", usageError{err}
	}
	if claudeDir, err = cli.ClaudeDir(a.lookup); err != nil {
		return "", "", usageError{err}
	}
	return configDir, claudeDir, nil
}

// ownPath is the program as it was called, found on the PATH and with its links
// kept, so that an update by a package manager keeps the hooks working.
func ownPath() (string, error) {
	path, err := exec.LookPath(os.Args[0])
	if err != nil {
		if path, err = os.Executable(); err != nil {
			return "", fmt.Errorf("find the program windkraft: %w", err)
		}
	}
	return filepath.Abs(path)
}

func (a *app) usageExternalEnable() *cobra.Command {
	return &cobra.Command{
		Use:   "enable",
		Short: "Report the sessions of Claude Code on this computer",
		Long: "Reads the token of a computer from the standard input, or asks for it without showing it. Add the computer in the settings of the web app to get one. It checks the token, stores it in the config directory, readable by you only, and adds two hooks to the settings of Claude Code: after each turn and at the end of a session.\n" +
			"The folder of Claude Code is CLAUDE_CONFIG_DIR, else ~/.claude. Each folder has its own setup. From then on every session of the folder reports the model and the token counts of its requests, with hashes of the request and session IDs, under the name and account of the token. No prompt, path, project name or email leaves the computer.\n" +
			"The server comes from --server, the environment or the context. No personal API token is needed.",
		Example: "  windkraft usage external enable --server https://api.example.com",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			configDir, claudeDir, err := a.reportDirs()
			if err != nil {
				return err
			}
			server, err := cli.ResolveServer(a.flags, a.lookup)
			if err != nil {
				return usageError{err}
			}
			program, err := ownPath()
			if err != nil {
				return err
			}
			input, err := a.readToken(cmd.Context())
			if err != nil {
				return err
			}
			setup, err := cli.EnableReport(cmd.Context(), configDir, claudeDir, server, input, program, "windkraft/"+version)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(map[string]string{"name": setup.Name, "account": setup.Account, "server": setup.Server, "claude_dir": claudeDir})
			}
			_, _ = fmt.Fprintf(a.stdout, "Sessions of %s report as %s on the account %s.\n", oneLine(claudeDir), oneLine(setup.Name), oneLine(setup.Account))
			return nil
		},
	}
}

func (a *app) usageExternalDisable() *cobra.Command {
	return &cobra.Command{
		Use:   "disable",
		Short: "Stop reporting the sessions of this computer",
		Long:  "Removes the hooks, the stored token and the state of the folder of Claude Code. It does not revoke the token: do that in the settings of the web app. The usage that was reported stays.",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			configDir, claudeDir, err := a.reportDirs()
			if err != nil {
				return err
			}
			removed, err := cli.DisableReport(configDir, claudeDir)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(map[string]bool{"removed": removed})
			}
			if !removed {
				_, _ = fmt.Fprintf(a.stdout, "%s reports no sessions.\n", oneLine(claudeDir))
				return nil
			}
			_, _ = fmt.Fprintf(a.stdout, "Sessions of %s report no more. The token still works: revoke it in the settings of the web app.\n", oneLine(claudeDir))
			return nil
		},
	}
}

// reportStatus is the answer of status. It never holds the token.
type reportStatus struct {
	ClaudeDir   string     `json:"claude_dir"`
	Enabled     bool       `json:"enabled"`
	Server      string     `json:"server,omitempty"`
	Name        string     `json:"name,omitempty"`
	Account     string     `json:"account,omitempty"`
	Hooks       bool       `json:"hooks"`
	LastSuccess *time.Time `json:"last_success,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
	LastErrorAt *time.Time `json:"last_error_at,omitempty"`
}

func (a *app) usageExternalStatus() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show how this computer reports its sessions",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			configDir, claudeDir, err := a.reportDirs()
			if err != nil {
				return err
			}
			out := reportStatus{ClaudeDir: claudeDir}
			path := cli.SetupPath(configDir, claudeDir)
			setup, err := cli.LoadSetup(path)
			switch {
			case errors.Is(err, fs.ErrNotExist):
			case err != nil:
				return err
			default:
				state := setup.State()
				out.Enabled, out.Server, out.Name, out.Account = true, setup.Server, setup.Name, setup.Account
				out.LastSuccess, out.LastError, out.LastErrorAt = state.LastSuccess, state.LastError, state.LastErrorAt
			}
			if out.Hooks, err = cli.HooksInstalled(claudeDir, path); err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			if !out.Enabled {
				_, _ = fmt.Fprintf(a.stdout, "%s reports no sessions. \"windkraft usage external enable\" sets it up.\n", oneLine(claudeDir))
				return nil
			}
			hooks := "installed"
			if !out.Hooks {
				hooks = "missing: run enable again"
			}
			last := "never"
			if out.LastSuccess != nil {
				last = bucketTime(*out.LastSuccess)
			}
			w := a.table()
			_, _ = fmt.Fprintf(w, "Folder:\t%s\nServer:\t%s\nName:\t%s\nAccount:\t%s\nHooks:\t%s\nLast report:\t%s\n",
				oneLine(out.ClaudeDir), oneLine(out.Server), oneLine(out.Name), oneLine(out.Account), hooks, last)
			if out.LastError != "" && out.LastErrorAt != nil {
				_, _ = fmt.Fprintf(w, "Last error:\t%s at %s\n", oneLine(out.LastError), bucketTime(*out.LastErrorAt))
			}
			return w.Flush()
		},
	}
}

// usageExternalHook is what Claude Code calls. It prints nothing and succeeds
// whatever fails: an exit code of a hook can hold a session up.
func (a *app) usageExternalHook() *cobra.Command {
	var config string
	cmd := &cobra.Command{
		Use:    "hook",
		Short:  "Note a session of Claude Code and start the sender",
		Hidden: true,
		Args:   cobra.ArbitraryArgs,
		// A flag of a newer version must not make an older one fail.
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
		RunE: func(_ *cobra.Command, _ []string) error {
			defer func() { _ = recover() }()
			if !cli.NoteSession(config, a.stdin, a.lookup) {
				return nil
			}
			if program, err := os.Executable(); err == nil {
				_ = a.startSender(program, "usage", "external", "send", "--config", config)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&config, "config", "", "config file of the setup")
	return cmd
}

func (a *app) usageExternalSend() *cobra.Command {
	var config string
	cmd := &cobra.Command{
		Use:    "send",
		Short:  "Report the new requests of the noted sessions",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cli.SendUsage(cmd.Context(), config, "windkraft/"+version)
		},
	}
	cmd.Flags().StringVar(&config, "config", "", "config file of the setup")
	return cmd
}
