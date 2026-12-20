// SPDX-License-Identifier: Elastic-2.0

// Command runner is the windkraft runner: it connects to the server and runs
// agent sessions and checks on its host. `run` is the default, `check` verifies the host.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// Set at build time: -ldflags "-X main.version=1.2.3 -X main.revision=<commit>".
var (
	version  = "dev"
	revision = "unknown"
)

func main() {
	os.Exit(execute(context.Background(), os.Args[1:], os.Stdout, os.Stderr, os.LookupEnv))
}

// exitError carries an exit code through cobra.
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit code %d", e.code) }

func execute(ctx context.Context, args []string, stdout, stderr io.Writer, lookup config.Lookup) int {
	app := &app{stdout: stdout, stderr: stderr, lookup: lookup}
	root := app.command()
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SilenceUsage = true
	root.SilenceErrors = true
	if err := root.ExecuteContext(ctx); err != nil {
		var exit exitError
		if errors.As(err, &exit) {
			return exit.code
		}
		_, _ = fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	return 0
}

type app struct {
	stdout, stderr io.Writer
	lookup         config.Lookup

	configFile string
	// mergeWithoutChecks is the value of the flag, used only when the flag was given.
	mergeWithoutChecks bool
	// usage is the value of the flag, used only when the flag was given.
	usage bool
	flags config.Sources
}

func (a *app) command() *cobra.Command {
	root := &cobra.Command{
		Use:     "runner",
		Short:   "The windkraft runner",
		Long:    "The windkraft runner connects to the windkraft server and runs agent sessions and checks on this host.\nWithout a command it runs. The token comes from " + config.Prefix + "TOKEN or the file named in " + config.Prefix + "TOKEN_FILE, never from the command line.",
		Version: version + " (" + revision + ")",
		Args:    cobra.NoArgs,
		RunE:    a.run,
	}
	// The flag --version and the command version print the same line.
	root.SetVersionTemplate("windkraft-runner {{.Version}}\n")
	f := root.PersistentFlags()
	f.StringVar(&a.configFile, "config", "", "path of the config file (env "+config.Prefix+"CONFIG)")
	f.StringVar(&a.flags.ServerURL, "server", "", "base URL of the server (env "+config.Prefix+"SERVER)")
	f.StringVar(&a.flags.TokenFile, "token-file", "", "file that holds the token (env "+config.Prefix+"TOKEN_FILE)")
	f.StringVar(&a.flags.WorkDir, "work-dir", "", "directory for mirrors, worktrees, run directories and the spool (env "+config.Prefix+"WORK_DIR)")
	f.StringVar(&a.flags.LogLevel, "log-level", "", "debug, info, warn or error (env "+config.Prefix+"LOG_LEVEL)")
	f.StringVar(&a.flags.ClaudeBinary, "claude-binary", "", "the claude program (env "+config.Prefix+"CLAUDE_BINARY)")
	f.StringVar(&a.flags.CodexBinary, "codex-binary", "", "the codex program, empty turns the agent type off (env "+config.Prefix+"CODEX_BINARY)")
	f.StringVar(&a.flags.OpenCodeBinary, "opencode-binary", "", "the opencode program, empty turns the agent type off (env "+config.Prefix+"OPENCODE_BINARY)")

	f.StringSliceVar(&a.flags.AllowedArguments, "allowed-agent-argument", nil, "agent option a start frame may pass besides the defaults, repeatable (env "+config.Prefix+"ALLOWED_AGENT_ARGUMENTS)")
	f.StringSliceVar(&a.flags.AllowedFlags, "allowed-agent-flag", nil, "agent option without a value a start frame may pass, repeatable (env "+config.Prefix+"ALLOWED_AGENT_FLAGS)")
	f.BoolVar(&a.mergeWithoutChecks, "allow-merge-without-checks", false, "let the merge check merge a pull request that has no check (env "+config.Prefix+"ALLOW_MERGE_WITHOUT_CHECKS)")
	f.BoolVar(&a.usage, "usage", true, "collect the tokens and the estimated cost of agent runs; sets the OTEL_* variables of the agent (env "+config.Prefix+"USAGE)")
	f.StringSliceVar(&a.flags.AllowedRepositories, "allowed-repository", nil, "owner or owner/repository this runner serves, repeatable, empty means all (env "+config.Prefix+"ALLOWED_REPOSITORIES)")

	f.IntVar(&a.flags.MaxOutputMiB, "max-output-mib", 0, "most terminal output a run keeps, default 256 (env "+config.Prefix+"MAX_OUTPUT_MIB)")

	root.AddCommand(&cobra.Command{
		Use:   "run",
		Short: "Connect to the server and run work (the default)",
		Args:  cobra.NoArgs,
		RunE:  a.run,
	}, &cobra.Command{
		Use:   "check",
		Short: "Verify the host: git, gh login and the agent program",
		Args:  cobra.NoArgs,
		RunE:  a.check,
	}, &cobra.Command{
		Use:   "version",
		Short: "Print the version and the revision",
		Args:  cobra.NoArgs,
		Run: func(_ *cobra.Command, _ []string) {
			_, _ = fmt.Fprintf(a.stdout, "windkraft-runner %s (%s)\n", version, revision)
		},
	})
	return root
}

func (a *app) file() (config.File, error) {
	path := a.configFile
	if path == "" {
		path, _ = a.lookup(config.Prefix + "CONFIG")
	}
	return config.LoadFile(path)
}

func (a *app) run(cmd *cobra.Command, _ []string) error {
	if cmd.Flags().Changed("allow-merge-without-checks") {
		a.flags.AllowMergeWithoutChecks = &a.mergeWithoutChecks
	}
	if cmd.Flags().Changed("usage") {
		a.flags.Usage = &a.usage
	}
	file, err := a.file()
	if err != nil {
		return a.fail(err)
	}
	cfg, err := config.Resolve(a.flags, file, a.lookup)
	if err != nil {
		return a.fail(err)
	}
	config.ScrubEnvironment() // the token must not reach git, gh or an agent
	logger := slog.New(slog.NewJSONHandler(a.stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	url, err := cfg.ConnectURL()
	if err != nil {
		return a.fail(err)
	}
	if err := runner.PlatformProblem(); err != nil {
		return a.fail(err)
	}
	ws, err := workspace.New(cfg.WorkDir)
	if err != nil {
		return a.fail(err)
	}
	adapters := adaptersFor(config.Binaries{Claude: cfg.ClaudeBinary, Codex: cfg.CodexBinary, OpenCode: cfg.OpenCodeBinary})
	exec := checks.OSExec(cfg.WorkDir)
	r := runner.New(runner.Options{
		ConnectURL: url, ServerURL: strings.TrimRight(cfg.ServerURL, "/"), Token: cfg.Token, Policy: cfg.Policy, SpoolLimit: int64(cfg.MaxOutputMiB) << 20, Version: version, Workspace: ws, Adapters: adapters, Usage: cfg.Usage,
		Checker:      &checks.Checker{Exec: exec, Opts: checksOptions(cfg)},
		HostProblems: func(ctx context.Context) []string { return host.Problems(ctx, exec) },
		Logger:       logger,
	})

	ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	logger.Info("runner starting", "version", version, "server", cfg.ServerURL, "work_dir", cfg.WorkDir)
	if err := r.Run(ctx); err != nil {
		logger.Error("runner ended", "error", err.Error())
		_, _ = fmt.Fprintln(a.stderr, "runner stopped:", err)
		return exitError{code: 1}
	}
	logger.Info("runner stopped")
	return nil
}

func (a *app) check(cmd *cobra.Command, _ []string) error {
	file, err := a.file()
	if err != nil {
		return a.fail(err)
	}
	adapters := adaptersFor(config.ResolveBinaries(a.flags, file, a.lookup))
	types, problems := runner.Probe(cmd.Context(), adapters, func(ctx context.Context) []string {
		return host.Problems(ctx, checks.OSExec(os.TempDir()))
	})
	for _, t := range types {
		_, _ = fmt.Fprintf(a.stdout, "found agent type %s\n", t)
	}
	if len(problems) == 0 {
		_, _ = fmt.Fprintln(a.stdout, "the host is ready")
		return nil
	}
	for _, p := range problems {
		_, _ = fmt.Fprintln(a.stdout, "problem:", p)
	}
	return exitError{code: 1}
}

// adaptersFor builds the adapters of the runner: always claude, and codex and
// opencode when their program is set.
func adaptersFor(b config.Binaries) []agent.Adapter {
	adapters := []agent.Adapter{agent.Claude{Binary: b.Claude}}
	if b.Codex != "" {
		adapters = append(adapters, agent.Codex{Binary: b.Codex})
	}
	if b.OpenCode != "" {
		adapters = append(adapters, agent.OpenCode{Binary: b.OpenCode})
	}
	return adapters
}

// fail prints a configuration problem and ends with exit code 1.
func (a *app) fail(err error) error {
	_, _ = fmt.Fprintln(a.stderr, "error:", err)
	return exitError{code: 1}
}

func checksOptions(cfg config.Config) checks.Options {
	o := checks.DefaultOptions()
	o.AllowMergeWithoutChecks = cfg.AllowMergeWithoutChecks
	return o
}
