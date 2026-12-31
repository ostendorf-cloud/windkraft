// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// hostPoll is how often `hosts operation --wait` reads the operation. A test shortens it.
var hostPoll = 2 * time.Second

const setupFileHelp = "To add one program on a managed host, use only {\"add_agent\":\"codex\"} (claude, codex or antigravity). The runner restarts after active work ends.\n" + "The setup file holds secrets (gh_token, signing_key, claude_env, mise_env, claude_json, …). Keep it outside a repository, make it readable only by you (chmod 600) and delete it after the setup. The command does not check its mode and never prints a value of it. An error names the file and the field, never a value.\n" +
	"One JSON object. The smallest one is {\"agents\":{}}, which sets up the runner with Claude Code. All fields:\n" +
	"  {\n" +
	"    \"runner_name\": \"build-01\",\n" +
	"    \"allowed_repositories\": [\"owner/repository\"],\n" +
	"    \"agents\": {\"claude\": true, \"codex\": true, \"antigravity\": false},\n" +
	"    \"claude_slots\": 2,\n" +
	"    \"codex_slots\": 1,\n" +
	"    \"antigravity_slots\": 1,\n" +
	"    \"git_name\": \"Build Bot\",\n" +
	"    \"git_email\": \"bot@example.com\",\n" +
	"    \"signing_key\": \"-----BEGIN OPENSSH PRIVATE KEY-----\\n…\",\n" +
	"    \"gh_token\": \"…\",\n" +
	"    \"claude_env\": \"KEY=value\",\n" +
	"    \"mise_env\": \"GITHUB_TOKEN=…\",\n" +
	"    \"claude_settings\": \"{}\",\n" +
	"    \"claude_json\": \"{}\",\n" +
	"    \"plugins\": [{\"marketplace\": \"owner/skills\", \"plugin\": \"skills@owner-skills\", \"ref\": \"v1.2.0\"}]\n" +
	"  }\n" +
	"Only agents is required. Claude Code is chosen unless claude is false. Without runner_name the runner is named like the host, without allowed_repositories the host keeps its list and [] removes it (a host without a list serves every repository), and a plugin without ref follows the default branch."

func (a *app) hostsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hosts",
		Short: "List, create, rename and delete hosts, run operations on them",
		Long: "A host is a machine that Windkraft sets up to run a runner, through a service that one command installs on the machine. These commands list the hosts, show one, create one, rename or delete one, make the command that adds its machine, and start an operation on it (check, setup, update, logins, remove) and follow it.\n" +
			"A host is named by its ID or its name. The secrets of a setup come only from a file, never from a flag or the standard input, and are never printed.\n" +
			"A server without WINDKRAFT_HOSTS_SECRET refuses every host request with 409: the commands show its text.",
		Args: cobra.NoArgs,
		RunE: helpRun,
	}
	cmd.AddCommand(a.hostsList(), a.hostsShow(), a.hostsCreate(), a.hostsMakeCommand(), a.hostsUpdate(), a.hostsDelete(), a.hostsOperation())
	return cmd
}

// connectionText says whether the machine of a host is connected.
func connectionText(h gen.Host) string {
	switch {
	case h.Connected:
		return "connected"
	case h.LastSeenAt == nil:
		return "never connected"
	}
	return "not connected since " + h.LastSeenAt.UTC().Format(time.RFC3339)
}

// loginStateText says what the host has of the stored login.
func loginStateText(h gen.Host) string {
	if h.LoginState == "" {
		return "-"
	}
	return string(h.LoginState)
}

// lastOperationText says kind, state and time of the last operation of a host.
func lastOperationText(op *gen.HostOperation) string {
	if op == nil {
		return "-"
	}
	at := op.StartedAt
	if op.EndedAt != nil {
		at = *op.EndedAt
	}
	return fmt.Sprintf("%s %s %s", op.Kind, op.State, at.UTC().Format(time.RFC3339))
}

// hostRunnerNames maps the runner IDs to names, as far as they can be read. A failed read gives an empty map.
func hostRunnerNames(ctx context.Context, c *cli.Client) map[uuid.UUID]string {
	out := map[uuid.UUID]string{}
	if runners, err := c.ListRunners(ctx); err == nil {
		for _, r := range runners {
			out[r.Id] = r.Name
		}
	}
	return out
}

func hostRunnerText(id *uuid.UUID, names map[uuid.UUID]string) string {
	if id == nil {
		return "-"
	}
	if n, ok := names[*id]; ok {
		return oneLine(n)
	}
	return id.String()
}

func (a *app) hostsList() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the hosts with their connection, runner and last operation",
		Long: "Lists the hosts with their ID, name, connection, runner, login state and last operation.\n" +
			"The connection is `connected`, `never connected` (the command of the host did not run on a machine yet) or `not connected since <time>`.\n" +
			"The login state says what the host has of the stored GitHub login: `none` (nothing was written there), `current` or `outdated` (send it with `hosts operation <host> logins`).\n" +
			"-o json prints the hosts as the API returns them.",
		Example: "  windkraft hosts list\n  windkraft hosts list -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			hosts, err := c.ListHosts(ctx)
			if err != nil {
				return err
			}
			if a.output == "json" {
				if hosts == nil {
					hosts = []gen.Host{}
				}
				return a.json(hosts)
			}
			names := hostRunnerNames(ctx, c)
			w := a.table()
			_, _ = fmt.Fprintln(w, "ID\tNAME\tCONNECTION\tRUNNER\tLOGIN\tLAST OPERATION")
			for _, h := range hosts {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", h.Id, oneLine(h.Name), connectionText(h),
					hostRunnerText(h.RunnerId, names), loginStateText(h), lastOperationText(h.LastOperation))
			}
			return w.Flush()
		},
	}
}

func (a *app) hostsShow() *cobra.Command {
	return &cobra.Command{
		Use:   "show <id|name>",
		Short: "Show a host: connection, runner and the steps of the last operation",
		Long: "Shows what list shows, plus the version of the service on the machine and the steps of the last operation.\n" +
			"-o json prints the host as the API returns it.",
		Example: "  windkraft hosts show build-01\n  windkraft hosts show build-01 -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			found, err := c.FindHost(ctx, args[0])
			if err != nil {
				return err
			}
			h, err := c.HostDetails(ctx, found.Id)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(h)
			}
			names := map[uuid.UUID]string{}
			if h.Runner != nil {
				names[h.Runner.Id] = h.Runner.Name
			}
			a.printHost(h.Host, names)
			if h.Runner != nil {
				a.printSignIn(a.stdout, h.Runner.Capacity)
			}
			if h.LastOperation != nil {
				_, _ = fmt.Fprintln(a.stdout)
				a.printSteps(a.stdout, h.LastOperation.Steps)
			}
			return nil
		},
	}
}

func (a *app) printHost(h gen.Host, names map[uuid.UUID]string) {
	w := a.table()
	row := func(k, v string) { _, _ = fmt.Fprintf(w, "%s\t%s\n", k, v) }
	row("ID", h.Id.String())
	row("name", oneLine(h.Name))
	row("connection", connectionText(h))
	if h.ServiceVersion != nil {
		row("service version", oneLine(*h.ServiceVersion))
	}
	row("runner", hostRunnerText(h.RunnerId, names))
	row("login state", loginStateText(h))
	row("last operation", lastOperationText(h.LastOperation))
	_ = w.Flush()
}

func (a *app) printSteps(out io.Writer, steps []gen.HostStep) {
	if len(steps) == 0 {
		_, _ = fmt.Fprintln(out, "No steps yet.")
		return
	}
	w := a.table()
	_, _ = fmt.Fprintln(w, "STEP\tSTATE\tMESSAGE")
	for _, s := range steps {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", oneLine(s.Key), s.State, oneLine(s.Message))
	}
	_ = w.Flush()
}

func (a *app) hostsCreate() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "create --name <name>",
		Short: "Create a host and print the command that adds its machine",
		Long: "Creates a host and prints the command to run on the machine, which works once and for one hour (make a new one with `hosts command`). No address, key or SSH server is needed.\n" +
			"A server without WINDKRAFT_HOSTS_SECRET answers 409, and the command shows its text.\n" +
			"-o json prints the host, the command and its end.",
		Example: "  windkraft hosts create --name build-01",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(name) == "" {
				return usagef("--name is required")
			}
			return a.createHost(cmd.Context(), strings.TrimSpace(name))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "the name of the host (required)")
	return cmd
}

func (a *app) createHost(ctx context.Context, name string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	h, err := c.CreateHost(ctx, gen.HostCreate{Name: name})
	if err != nil {
		return err
	}
	command, err := c.CreateHostCommand(ctx, h.Id)
	if err != nil {
		return fmt.Errorf("the host %s was created, but its command could not be made (try `windkraft hosts command %s`): %w", h.Id, h.Id, err)
	}
	if a.output == "json" {
		return a.json(struct {
			Host gen.Host `json:"host"`
			gen.HostCommand
		}{h, command})
	}
	_, _ = fmt.Fprintf(a.stdout, "Created host %s (%s)\n", oneLine(h.Name), h.Id)
	a.printHostCommand(h, command)
	return nil
}

func (a *app) printHostCommand(h gen.Host, c gen.HostCommand) {
	_, _ = fmt.Fprintf(a.stdout, "\nRun this on the machine. It works once, until %s:\n%s\n\nThe host is connected when `windkraft hosts show %s` says so.\n",
		c.ExpiresAt.UTC().Format(time.RFC3339), oneLine(c.Command), h.Id)
}

func (a *app) hostsMakeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "command <id|name>",
		Short: "Make the command that adds the machine of a host",
		Long: "Makes a new command for a host and prints it. It ends a command made before. Run it on the machine: it works once and for one hour.\n" +
			"Use it for a new host and for a machine whose service is lost.\n" +
			"-o json prints the command and its end.",
		Example: "  windkraft hosts command build-01",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			h, err := c.FindHost(ctx, args[0])
			if err != nil {
				return err
			}
			command, err := c.CreateHostCommand(ctx, h.Id)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(command)
			}
			a.printHostCommand(h, command)
			return nil
		},
	}
}

func (a *app) hostsUpdate() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "update <id|name> --name <name>",
		Short: "Rename a host",
		Long: "Renames a host. A host has no other field to change.\n" +
			"-o json prints the host as the API returns it.",
		Example: "  windkraft hosts update build-01 --name build-main",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(name) == "" {
				return usagef("--name is required")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			found, err := c.FindHost(ctx, args[0])
			if err != nil {
				return err
			}
			h, err := c.ReplaceHost(ctx, found.Id, gen.HostUpdate{Name: strings.TrimSpace(name)})
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(h)
			}
			_, _ = fmt.Fprintf(a.stdout, "Updated host %s (%s)\n", oneLine(h.Name), h.Id)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "the new name (required)")
	return cmd
}

func (a *app) hostsDelete() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id|name>",
		Short: "Delete the record of a host and its operations",
		Long: "Deletes the record of a host and its operations. A runner that was set up on the host stays on it: run `hosts operation <host> remove` first to take it off.\n" +
			"-o json prints the ID of the deleted host.",
		Example: "  windkraft hosts delete build-01",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			h, err := c.FindHost(ctx, args[0])
			if err != nil {
				return err
			}
			if err := c.DeleteHost(ctx, h.Id); err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(map[string]uuid.UUID{"id": h.Id})
			}
			_, _ = fmt.Fprintf(a.stdout, "Deleted host %s (%s)\n", oneLine(h.Name), h.Id)
			return nil
		},
	}
}

func (a *app) hostsOperation() *cobra.Command {
	var (
		wait      bool
		setupFile string
	)
	cmd := &cobra.Command{
		Use:   "operation <id|name> check|setup|update|logins|remove [--wait] [--setup-file <path>]",
		Short: "Start an operation on a host and follow it",
		Long: "Starts an operation on a host in the background and prints its ID. One operation runs on a host at a time.\n" +
			"  check    reads the host and changes nothing.\n" +
			"  setup    makes the host a runner host. It needs --setup-file. A git login or plugins the file does not name come from the stored login (`runner-login`).\n" +
			"  update   brings the packages, the agents and the runner binary to the versions of this server. Only for a host this server set up.\n" +
			"  logins   writes the stored GitHub login and list of plugins to the host and removes what was cleared. Only for a host Windkraft wrote a login to. It restarts nothing.\n" +
			"  remove   deletes the runner from the host and cuts its registration off. Only for a host this server set up, and not while a run is active.\n" +
			"A host takes an operation only while it is connected, and each operation first brings the service to the version of the server.\n" +
			"--wait reads the operation every 2 seconds and prints each step whose state or message is new, until the operation ends. It has no time limit: Ctrl-C stops the command, and the operation keeps running on the server (read it with `hosts operation show`). The exit code is not 0 when the operation failed. After a successful setup the command prints the commands to sign in on the host: run them on the host as the user windkraft.\n" +
			"--setup-file is only for setup. " + setupFileHelp + "\n" +
			"A host that is named show is reached by its ID, because the first word show means the subcommand `hosts operation show`.\n" +
			"-o json prints the operation as the API returns it, after the end with --wait.",
		Example: "  windkraft hosts operation build-01 check --wait\n  windkraft hosts operation build-01 setup --setup-file ./setup.json --wait\n  windkraft hosts operation build-01 update\n  windkraft hosts operation show build-01 0192f0a0-0000-7000-8000-000000000123",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind := gen.HostOperationKind(strings.ToLower(strings.TrimSpace(args[1])))
			if !kind.Valid() {
				return usagef("the operation %q is unknown: use check, setup, update, logins or remove", args[1])
			}
			in := gen.HostOperationStart{Kind: kind}
			switch {
			case kind == gen.HostOperationKindSetup && setupFile == "":
				return usagef("setup needs --setup-file")
			case kind != gen.HostOperationKindSetup && setupFile != "":
				return usagef("--setup-file is only for setup: the API refuses a setup body for %s", kind)
			case kind == gen.HostOperationKindSetup:
				setup, err := cli.ReadHostSetupFile(setupFile)
				if err != nil {
					return usageError{err}
				}
				in.Setup = &setup
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			host, err := c.FindHost(ctx, args[0])
			if err != nil {
				return err
			}
			if in.Setup != nil && in.Setup.AddAgent == nil {
				a.warnMissingLogin(ctx, c, host, *in.Setup)
			}
			op, err := c.StartHostOperation(ctx, host.Id, in)
			if err != nil {
				return err
			}
			if a.output != "json" {
				_, _ = fmt.Fprintf(a.stdout, "Started %s %s on host %s\n", op.Kind, op.Id, oneLine(host.Name))
			}
			if !wait {
				if a.output == "json" {
					return a.json(op)
				}
				_, _ = fmt.Fprintf(a.stdout, "Follow it with: windkraft hosts operation show %s %s\n", host.Id, op.Id)
				return nil
			}
			return a.waitHostOperation(ctx, c, host, op)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&wait, "wait", false, "wait until the operation ends and print its steps")
	f.StringVar(&setupFile, "setup-file", "", "a JSON file with the setup form, for setup only; it holds secrets")
	cmd.AddCommand(a.hostsOperationShow())
	return cmd
}

// warnMissingLogin says before a setup that the runner will lack a login. It does not stop the
// setup: what the last check saw may be old. A store that cannot be read gives no warning.
func (a *app) warnMissingLogin(ctx context.Context, c *cli.Client, host gen.Host, form gen.HostSetup) {
	if host.HasLogin != nil && *host.HasLogin {
		return
	}
	stored, err := c.GetRunnerLogin(ctx)
	if err != nil {
		return
	}
	if missing := cli.MissingLogin(stored, form); len(missing) > 0 {
		_, _ = fmt.Fprintf(a.stderr, "Warning: no %s is stored or in the setup file, and the host is not known to have a login, so the setup will fail at runner-check. Store it with: windkraft runner-login set\n", strings.Join(missing, ", "))
	}
}

// waitHostOperation prints the steps of an operation as they change, until it ends. It ends with an error
// when the operation failed or the person stopped it.
func (a *app) waitHostOperation(ctx context.Context, c *cli.Client, host gen.Host, op gen.HostOperation) error {
	onStep := func(s gen.HostStep) {
		_, _ = fmt.Fprintf(a.stdout, "%s %s %s\n", oneLine(s.Key), s.State, oneLine(s.Message))
	}
	if a.output == "json" {
		onStep = nil
	}
	started := op.Id
	op, err := c.WaitHostOperation(ctx, host.Id, started, hostPoll, onStep)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return fmt.Errorf("stopped waiting: the operation keeps running on the server, read it with `windkraft hosts operation show %s %s`", host.Id, started)
		}
		return err
	}
	if a.output == "json" {
		if err := a.json(op); err != nil {
			return err
		}
	} else {
		a.printSignInCommands(op)
	}
	if op.State == gen.HostOperationStateFailed {
		return fmt.Errorf("the %s operation failed", op.Kind)
	}
	return nil
}

// printSignInCommands prints the commands to sign in on a host after a setup. A command is for the host,
// not a link or a code for a browser.
func (a *app) printSignInCommands(op gen.HostOperation) {
	if op.SignIn == nil || len(*op.SignIn) == 0 || op.State != gen.HostOperationStateSucceeded {
		return
	}
	_, _ = fmt.Fprintln(a.stdout, "\nSign in on the host: run each command on the host, as the user windkraft.")
	for _, s := range *op.SignIn {
		_, _ = fmt.Fprintf(a.stdout, "  %s: %s\n", oneLine(string(s.AgentType)), oneLine(s.Command))
	}
	_, _ = fmt.Fprint(a.stdout, "\nEach agent also needs an account:\n"+
		"  windkraft providers list\n"+
		"  windkraft providers add <account> --provider <program> --runner <runner>\n"+
		"  windkraft providers attach <account> <runner>\n"+
		"An account that pays per use (--kind api) starts no run without a budget: set it in the web app.\n")
}

func (a *app) hostsOperationShow() *cobra.Command {
	return &cobra.Command{
		Use:   "show <host id|name> <operation id>",
		Short: "Show an operation of a host with the result of each step",
		Long: "Shows an operation: its kind, state, start and end, the result of each step and, after a successful setup, the commands to sign in on the host.\n" +
			"The API reads an operation under its host, so the command needs both. The operation ID is printed when the operation starts and is part of `hosts show -o json`.\n" +
			"-o json prints the operation as the API returns it.",
		Example: "  windkraft hosts operation show build-01 0192f0a0-0000-7000-8000-000000000123",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			opID, err := uuid.Parse(strings.TrimSpace(args[1]))
			if err != nil {
				return usagef("the operation %q is not an ID", args[1])
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			host, err := c.FindHost(ctx, args[0])
			if err != nil {
				return err
			}
			op, err := c.GetHostOperation(ctx, host.Id, opID)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(op)
			}
			w := a.table()
			row := func(k, v string) { _, _ = fmt.Fprintf(w, "%s\t%s\n", k, v) }
			row("ID", op.Id.String())
			row("host", fmt.Sprintf("%s (%s)", oneLine(host.Name), host.Id))
			row("kind", string(op.Kind))
			row("state", string(op.State))
			row("started", op.StartedAt.UTC().Format(time.RFC3339))
			row("ended", timeText(op.EndedAt))
			_ = w.Flush()
			_, _ = fmt.Fprintln(a.stdout)
			a.printSteps(a.stdout, op.Steps)
			a.printSignInCommands(op)
			return nil
		},
	}
}
