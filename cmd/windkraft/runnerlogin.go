// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

func (a *app) runnerLoginCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "runner-login",
		Short: "Show, store and delete the GitHub login of the runner hosts",
		Long: "Windkraft can store one GitHub login, encrypted, for the hosts it sets up: git name, email, signing key and GitHub token, plus an optional list of plugins for Claude Code, Codex and Antigravity. A change goes to every host Windkraft wrote a login to.\n" +
			"A token and a signing key come only from files, never from a flag or the standard input, and are never printed. Logins of the agent programs are not stored.\n" +
			"A server without WINDKRAFT_HOSTS_SECRET refuses these requests with 409: the commands show its text.",
		Args: cobra.NoArgs,
		RunE: helpRun,
	}
	cmd.AddCommand(a.runnerLoginShow(), a.runnerLoginSet(), a.runnerLoginDelete())
	return cmd
}

func (a *app) printRunnerLogin(l gen.RunnerLogin) {
	w := a.table()
	row := func(k, v string) { _, _ = fmt.Fprintf(w, "%s\t%s\n", k, v) }
	text := func(v *string) string {
		if v == nil {
			return "-"
		}
		return oneLine(*v)
	}
	token := "not stored"
	if l.GhTokenSet {
		token = "stored"
	}
	row("git name", text(l.GitName))
	row("git email", text(l.GitEmail))
	row("GitHub token", token)
	row("public signing key", text(l.SigningPublicKey))
	var plugins []string
	for _, p := range l.Plugins {
		plugins = append(plugins, p.Plugin)
	}
	list := "-"
	if len(plugins) > 0 {
		list = oneLine(strings.Join(plugins, ", "))
	}
	row("plugins", list)
	row("changed", timeText(l.UpdatedAt))
	_ = w.Flush()
}

// loginHosts names the hosts windkraft wrote a login to.
func loginHosts(ctx context.Context, c *cli.Client) (string, error) {
	hosts, err := c.ListHosts(ctx)
	if err != nil {
		return "", err
	}
	var names []string
	for _, h := range hosts {
		if h.LoginState != gen.HostLoginStateNone {
			names = append(names, oneLine(h.Name))
		}
	}
	return strings.Join(names, ", "), nil
}

func (a *app) runnerLoginShow() *cobra.Command {
	return &cobra.Command{
		Use:     "show",
		Short:   "Show the stored login without its secrets",
		Long:    "Shows git name, email, whether a token is stored, the public part of the signing key and the plugins. Add the public key to GitHub as a signing key.\n-o json prints what the API returns.",
		Example: "  windkraft runner-login show\n  windkraft runner-login show -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			l, err := c.GetRunnerLogin(cmd.Context())
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(l)
			}
			a.printRunnerLogin(l)
			return nil
		},
	}
}

func (a *app) runnerLoginSet() *cobra.Command {
	var (
		name, email, tokenFile, keyFile, pluginsFile string
		generate                                     bool
		clearFields                                  []string
	)
	cmd := &cobra.Command{
		Use:   "set [--git-name <name>] [--git-email <email>] [--gh-token-file <path>] [--signing-key-file <path> | --generate-signing-key] [--plugins-file <path>] [--clear <field>]",
		Short: "Change the stored login; a field you do not name stays",
		Long: "Changes the fields a flag names. The server then writes the change to every host it wrote a login to, over a login entered there by hand. A host that is busy or cannot be reached stays outdated: send it with `hosts operation <host> logins`.\n" +
			"  --gh-token-file           a file with a GitHub token. Limit the token to the repositories the runners need.\n" +
			"  --signing-key-file        a file with a private key in OpenSSH form, without a passphrase.\n" +
			"  --generate-signing-key    the server makes the key. Add the printed public key to GitHub as a signing key.\n" +
			"  --plugins-file            a JSON array like [{\"marketplace\":\"owner/skills\",\"plugin\":\"skills@owner-skills\",\"ref\":\"v1.2.0\"}]. [] removes the plugins the list installed.\n" +
			"  --clear                   git_name, git_email, gh_token or signing_key, once per field. The hosts remove it, and runs there fail until a new one is stored.\n" +
			"-o json prints the stored login as the API returns it.",
		Example: "  windkraft runner-login set --git-name \"Build Bot\" --git-email bot@example.com --gh-token-file ./token --generate-signing-key\n  windkraft runner-login set --clear gh_token",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fl := cmd.Flags()
			var in gen.RunnerLoginUpdate
			if generate && keyFile != "" {
				return usagef("name at most one of --signing-key-file and --generate-signing-key")
			}
			for _, f := range []struct {
				flag, value string
				into        **string
			}{{"git-name", name, &in.GitName}, {"git-email", email, &in.GitEmail}} {
				if !fl.Changed(f.flag) {
					continue
				}
				v := strings.TrimSpace(f.value)
				if v == "" {
					return usagef("--%s is empty: clear a field with --clear", f.flag)
				}
				*f.into = &v
			}
			if fl.Changed("gh-token-file") {
				token, err := cli.ReadTokenFile(tokenFile)
				if err != nil {
					return usageError{err}
				}
				in.GhToken = &token
			}
			switch {
			case generate:
				source := gen.Generate
				in.SigningKeySource = &source
			case fl.Changed("signing-key-file"):
				key, err := cli.ReadSigningKeyFile(keyFile)
				if err != nil {
					return usageError{err}
				}
				source := gen.Paste
				in.SigningKeySource, in.SigningKey = &source, &key
			}
			if fl.Changed("plugins-file") {
				list, err := cli.ReadPluginsFile(pluginsFile)
				if err != nil {
					return usageError{err}
				}
				in.Plugins = &list
			}
			if len(clearFields) > 0 {
				var fields []gen.RunnerLoginField
				for _, v := range clearFields {
					f := gen.RunnerLoginField(v)
					if !f.Valid() {
						return usagef("--clear %q is unknown: use git_name, git_email, gh_token or signing_key", v)
					}
					fields = append(fields, f)
				}
				in.Clear = &fields
			}
			if in == (gen.RunnerLoginUpdate{}) {
				return usagef("name what to change, see windkraft runner-login set --help")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			l, err := c.UpdateRunnerLogin(ctx, in)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(l)
			}
			a.printRunnerLogin(l)
			names, err := loginHosts(ctx, c)
			switch {
			case err != nil:
				_, _ = fmt.Fprintf(a.stderr, "The login is stored, but the hosts cannot be listed: %s\n", safeBlock(err.Error()))
			case names != "":
				_, _ = fmt.Fprintf(a.stdout, "\nThese hosts get the change now: %s. See `windkraft hosts list` for the result.\n", names)
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "git-name", "", "the git name of the commits")
	f.StringVar(&email, "git-email", "", "the git email of the commits")
	f.StringVar(&tokenFile, "gh-token-file", "", "a file with the GitHub token")
	f.StringVar(&keyFile, "signing-key-file", "", "a file with the private signing key, without a passphrase")
	f.BoolVar(&generate, "generate-signing-key", false, "let the server make the signing key")
	f.StringVar(&pluginsFile, "plugins-file", "", "a file with the JSON array of plugins")
	f.StringArrayVar(&clearFields, "clear", nil, "a field to clear: git_name, git_email, gh_token or signing_key")
	return cmd
}

func (a *app) runnerLoginDelete() *cobra.Command {
	return &cobra.Command{
		Use:     "delete",
		Short:   "Delete the stored login; the hosts keep their copy",
		Long:    "Deletes git name, email, signing key and token from the server. Nothing is sent to the hosts: they keep their copy, and only revoking the token at GitHub ends its access. The list of plugins stays.",
		Example: "  windkraft runner-login delete",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if err := c.DeleteRunnerLogin(ctx); err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(map[string]bool{"deleted": true})
			}
			_, _ = fmt.Fprintln(a.stdout, "Deleted the stored login.")
			names, err := loginHosts(ctx, c)
			switch {
			case err != nil:
				_, _ = fmt.Fprintf(a.stderr, "The hosts cannot be listed: %s\n", safeBlock(err.Error()))
			case names != "":
				_, _ = fmt.Fprintf(a.stdout, "These hosts keep their copy: %s. Only revoking the token at GitHub ends its access.\n", names)
			}
			return nil
		},
	}
}
