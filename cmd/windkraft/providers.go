// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

func accountSignIn(r gen.ProviderAccountRunner) string {
	text := cli.SignInText(r.SignIn)
	if r.SignIn.Reason != nil && *r.SignIn.Reason == string(gen.ProgramMissing) {
		return oneLine(string(r.AgentType)) + " " + text
	}
	return text
}

func (a *app) providersCommand() *cobra.Command {
	providers := &cobra.Command{
		Use:   "providers",
		Short: "Work with the provider accounts of the agent programs",
		Long:  "Lists, adds, changes and removes provider accounts and puts them on runners. An account is a login of one agent program: claude, codex, antigravity or opencode. A runner holds several accounts of Claude Code and of Codex, and one of every other program.\nA subscription login is made on the host of the runner: the commands print the command to run there. No code or token passes through Windkraft.",
		Args:  cobra.NoArgs,
		RunE:  helpRun,
	}
	providers.AddCommand(a.providersList(), a.providersAdd(), a.providersEdit(), a.providersRemove(), a.providersAttach(), a.providersDetach(), a.providersDefault(), a.providersOpinions())
	return providers
}

func (a *app) providersList() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the accounts with their limits, usage and runners",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			list, err := c.ListProviderAccounts(cmd.Context())
			if err != nil {
				return err
			}
			if a.output == "json" {
				if list == nil {
					list = []gen.ProviderAccount{}
				}
				return a.json(list)
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "ACCOUNT\tPROVIDER\tKIND\tRESERVE\tBLOCKED\tTODAY\tWEEK\tLIMITS\tRUNNERS")
			for _, p := range list {
				blocked := "-"
				if p.BlockedBy != nil {
					blocked = string(*p.BlockedBy)
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%d%%\t%s\t%s\t%s\t%s\t%s\n", oneLine(p.Name), p.Provider, p.Billing, p.ReservePercent, blocked,
					tokens(p.Usage.TodayTokens), tokens(p.Usage.WeekTokens), limitsText(p.Limits), runnersText(p.Runners))
			}
			if err := w.Flush(); err != nil {
				return err
			}
			for _, p := range list {
				for _, r := range p.Runners {
					a.printHint(p.Name, r)
				}
			}
			return nil
		},
	}
}

// tokens writes a count of tokens short: 1.2M, 9.8k.
func tokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

// limitsText writes the limits on one line: the window, the share left and the reset time, or why it is not known.
func limitsText(limits []gen.ProviderLimit) string {
	if len(limits) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(limits))
	for _, l := range limits {
		window := oneLine(l.Window)
		switch {
		case l.LeftPercent == nil && l.Unavailable != nil:
			parts = append(parts, fmt.Sprintf("%s n/a (%s)", window, *l.Unavailable))
		case l.LeftPercent == nil:
			parts = append(parts, window+" n/a")
		case l.ResetsAt != nil:
			parts = append(parts, fmt.Sprintf("%s %d%% (resets %s)", window, *l.LeftPercent, l.ResetsAt.UTC().Format(time.RFC3339)))
		default:
			parts = append(parts, fmt.Sprintf("%s %d%%", window, *l.LeftPercent))
		}
	}
	return strings.Join(parts, ", ")
}

func runnersText(runners []gen.ProviderAccountRunner) string {
	if len(runners) == 0 {
		return "-"
	}
	parts := make([]string, len(runners))
	for i, r := range runners {
		parts[i] = fmt.Sprintf("%s (%s)", oneLine(r.RunnerName), accountSignIn(r))
	}
	return strings.Join(parts, ", ")
}

// printHint names the command to run on the host while the program there is not signed in.
func (a *app) printHint(account string, r gen.ProviderAccountRunner) {
	if cmd := cli.SignInHint(r); cmd != "" {
		_, _ = fmt.Fprintf(a.stdout, "sign in %s on %s: run %q on that host\n", oneLine(account), oneLine(r.RunnerName), cmd)
	}
}

// printCheckHint says how to read the answer while the runner checks the sign-in.
func (a *app) printCheckHint(r gen.ProviderAccountRunner) {
	if r.SignIn.Checking {
		_, _ = fmt.Fprintf(a.stdout, "the runner %s checks the sign-in: read the answer with `windkraft runners check-sign-in %s`\n", oneLine(r.RunnerName), r.RunnerId)
	}
}

func (a *app) providersAdd() *cobra.Command {
	var (
		program, kind string
		reserve       int
		public        bool
		runners       []string
	)
	cmd := &cobra.Command{
		Use:   "add <name>",
		Short: "Add an account and put it on runners",
		Long: "Adds an account of one agent program. --runner puts it on a runner, by name or ID, and may be given more than once.\n" +
			"A runner that is not signed in needs the sign-in command on its host: it is printed. A connected runner is asked for its sign-in first: then the command says checking and names `windkraft runners check-sign-in`.",
		Example: "  windkraft providers add simon-max --provider claude --kind subscription --runner hetzner-1",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			family, err := cli.FamilyOf(program)
			if err != nil {
				return usagef("--provider: %v", err)
			}
			billing, err := cli.BillingOf(kind)
			if err != nil {
				return usagef("--kind: %v", err)
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			added, err := c.AddProviderAccount(cmd.Context(), gen.ProviderAccountWrite{
				Name: args[0], Family: family, Billing: billing, ReservePercent: reserve, PublicProjects: public,
			}, runners)
			if err != nil {
				return err
			}
			return a.printAdded("added", added)
		},
	}
	f := cmd.Flags()
	f.StringVar(&program, "provider", "", "the agent program: "+strings.Join(cli.Programs, ", "))
	f.StringVar(&kind, "kind", "subscription", "subscription or api")
	f.IntVar(&reserve, "reserve", 20, "the share of the limit that stays unused, 0 to 90")
	f.BoolVar(&public, "public-projects", false, "let the account serve public projects")
	f.StringArrayVar(&runners, "runner", nil, "a runner to put the account on, by name or ID, repeatable")
	return cmd
}

func (a *app) printAdded(verb string, added cli.AddedProviderAccount) error {
	if a.output == "json" {
		return a.json(added)
	}
	_, _ = fmt.Fprintf(a.stdout, "%s account %s\n", verb, oneLine(added.Account.Name))
	for _, r := range added.Runners {
		_, _ = fmt.Fprintf(a.stdout, "on runner %s: %s\n", oneLine(r.RunnerName), accountSignIn(r))
		a.printHint(added.Account.Name, r)
		a.printCheckHint(r)
	}
	return nil
}

func (a *app) providersEdit() *cobra.Command {
	var (
		name, program, kind string
		reserve             int
		public              bool
	)
	cmd := &cobra.Command{
		Use:   "edit <name>",
		Short: "Change an account",
		Long: "Changes the fields that are given. --name renames the account: usage, limits, budgets, runners, workflows and settings follow, and running work goes on. " +
			"A name of another account, or one that earlier records still use, is refused. Comments and messages written before keep the old name, and so do the login directory and the sign-in command on a host.",
		Example: "  windkraft providers edit claude --name ultra",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var patch gen.ProviderAccountPatch
			set := false
			f := cmd.Flags()
			if f.Changed("name") {
				patch.Name, set = &name, true
			}
			if f.Changed("provider") {
				family, err := cli.FamilyOf(program)
				if err != nil {
					return usagef("--provider: %v", err)
				}
				patch.Family, set = &family, true
			}
			if f.Changed("kind") {
				billing, err := cli.BillingOf(kind)
				if err != nil {
					return usagef("--kind: %v", err)
				}
				patch.Billing, set = &billing, true
			}
			if f.Changed("reserve") {
				patch.ReservePercent, set = &reserve, true
			}
			if f.Changed("public-projects") {
				patch.PublicProjects, set = &public, true
			}
			if !set {
				return usagef("give at least one of --name, --provider, --kind, --reserve and --public-projects")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			out, err := c.UpdateProviderAccount(cmd.Context(), args[0], patch)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			if out.Name != args[0] {
				_, _ = fmt.Fprintf(a.stdout, "renamed account %s to %s\n", oneLine(args[0]), oneLine(out.Name))
				return nil
			}
			_, _ = fmt.Fprintf(a.stdout, "changed account %s\n", oneLine(out.Name))
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "a new name of the account")
	f.StringVar(&program, "provider", "", "the agent program: "+strings.Join(cli.Programs, ", "))
	f.StringVar(&kind, "kind", "", "subscription or api")
	f.IntVar(&reserve, "reserve", 0, "the share of the limit that stays unused, 0 to 90")
	f.BoolVar(&public, "public-projects", false, "let the account serve public projects (--public-projects=false to stop)")
	return cmd
}

func (a *app) providersRemove() *cobra.Command {
	var detach bool
	cmd := &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove an account",
		Long: "Removes an account. The server refuses the removal while a runner uses the account, unless --detach is given, " +
			"and always while a workflow or a setting names it. Nothing changes then.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			if err := c.DeleteProviderAccount(cmd.Context(), args[0], detach); err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(map[string]string{"removed": args[0]})
			}
			_, _ = fmt.Fprintf(a.stdout, "removed account %s\n", oneLine(args[0]))
			return nil
		},
	}
	cmd.Flags().BoolVar(&detach, "detach", false, "take the account off every runner in the same step")
	return cmd
}

func (a *app) providersAttach() *cobra.Command {
	var replace bool
	cmd := &cobra.Command{
		Use:   "attach <name> <runner>",
		Short: "Put an account on a runner",
		Long: "Puts an account on a runner, by name or ID. A runner without a capacity for the program gets one with 1 slot.\n" +
			"A runner holds several accounts of Claude Code and of Codex, each with a sign-in of its own: a further one is added beside the others. " +
			"It holds one account of every other program. --replace puts the account on the default login of the runner user in place of the one there. When no account is there, the account takes the place of the only account of the program, which is taken off the runner.\n" +
			"A connected runner is asked for its sign-in: the command then says checking and names `windkraft runners check-sign-in`, which reads the answer.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.providerAttach(cmd.Context(), args[0], args[1], replace)
		},
	}
	cmd.Flags().BoolVar(&replace, "replace", false, "replace the account on the default login of this program, or its only account when none is there")
	return cmd
}

func (a *app) providerAttach(ctx context.Context, name, runner string, replace bool) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	r, err := c.FindRunnerRecord(ctx, runner)
	if err != nil {
		return err
	}
	out, err := c.AttachProviderAccount(ctx, name, r.Id, replace)
	if err != nil {
		return err
	}
	if a.output == "json" {
		return a.json(out)
	}
	_, _ = fmt.Fprintf(a.stdout, "account %s is on runner %s: %s\n", oneLine(name), oneLine(out.RunnerName), accountSignIn(out))
	a.printHint(name, out)
	a.printCheckHint(out)
	return nil
}

func (a *app) providersDetach() *cobra.Command {
	return &cobra.Command{
		Use:   "detach <name> <runner>",
		Short: "Take an account off a runner",
		Long:  "Takes an account off a runner, by name or ID. The capacity of the runner for the account goes with it. The login stays on the host.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			r, err := c.FindRunnerRecord(cmd.Context(), args[1])
			if err != nil {
				return err
			}
			if err := c.DetachProviderAccount(cmd.Context(), args[0], r.Id); err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(map[string]string{"detached": args[0], "runner": r.Id.String()})
			}
			_, _ = fmt.Fprintf(a.stdout, "account %s is off runner %s\n", oneLine(args[0]), oneLine(r.Name))
			return nil
		},
	}
}

// runText writes a run choice of the settings, or what a missing one means.
func runText(raw json.RawMessage, none string) (string, error) {
	r, err := cli.RunOf(raw)
	if err != nil {
		return "", err
	}
	if r == nil {
		return none, nil
	}
	return cli.FormatRunChoice(*r), nil
}

func (a *app) providersDefault() *cobra.Command {
	var limits cli.TokenChange
	var (
		set, clearIt                       bool
		provider, account, model, thinking string
	)
	cmd := &cobra.Command{
		Use:   "default",
		Short: "Show or change what runs a step without a run choice of its own",
		Long: "Shows default_run.\n" +
			"--set sets default_run from --provider and, optionally, --account, --model and --thinking. --clear removes it, so a step without a run choice takes any signed-in account.",
		Example: "  windkraft providers default --set --provider claude --thinking high",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			f := cmd.Flags()
			given := f.Changed("provider") || f.Changed("account") || f.Changed("model") || f.Changed("thinking")
			switch {
			case set && clearIt:
				return usagef("--set and --clear exclude each other")
			case given && !set && !clearIt:
				return usagef("--provider, --account, --model and --thinking need --set or --clear")
			case clearIt && given:
				return usagef("--clear takes no --provider, --account, --model or --thinking")
			}
			var change cli.RunChange
			if set {
				if provider == "" {
					return usagef("--set needs --provider: %s", strings.Join(cli.Programs, ", "))
				}
				run, err := cli.RunChoiceOf(provider, account, model, thinking)
				if err != nil {
					return usagef("--provider: %v", err)
				}
				change.Set = &run
			}
			change.Clear = clearIt
			c, err := a.client()
			if err != nil {
				return err
			}
			var s gen.Settings
			switch {
			case limits != (cli.TokenChange{}):
				if set || clearIt {
					return usagef("change limits separately from the provider")
				}
				s, err = c.SetDefaultLimits(cmd.Context(), limits)
			case set || clearIt:
				s, err = c.SetDefaultRun(cmd.Context(), change)
			default:
				s, err = c.GetSettings(cmd.Context())
			}
			if err != nil {
				return err
			}
			return a.printDefaults(s)
		},
	}
	f := cmd.Flags()
	limitFlags(cmd, &limits)
	f.BoolVar(&set, "set", false, "set the choice from --provider, --account, --model and --thinking")
	f.BoolVar(&clearIt, "clear", false, "remove the choice")
	runFlags(cmd, &provider, &account, &model, &thinking)
	return cmd
}

func (a *app) printDefaults(s gen.Settings) error {
	def, err := runText(s.DefaultRun, "none: any signed-in account")
	if err != nil {
		return err
	}
	if a.output == "json" {
		return a.json(map[string]any{"default_run": orNull(s.DefaultRun), "command_output_chars": s.CommandOutputChars, "run_warning_tokens": s.RunWarningTokens, "run_stop_tokens": s.RunStopTokens, "task_limits": s.TaskLimits})
	}
	_, _ = fmt.Fprintf(a.stdout, "default_run: %s\n", def)
	if s.CommandOutputChars != nil {
		_, _ = fmt.Fprintln(a.stdout, "command_output_chars:", *s.CommandOutputChars)
	}
	if s.RunWarningTokens != nil {
		_, _ = fmt.Fprintln(a.stdout, "run_warning_tokens:", *s.RunWarningTokens)
	}
	if s.RunStopTokens != nil {
		_, _ = fmt.Fprintln(a.stdout, "run_stop_tokens:", *s.RunStopTokens)
	}
	if s.TaskLimits != nil && len(s.TaskLimits.Tokens) > 0 {
		_, _ = fmt.Fprintln(a.stdout, "task_limit_tokens:", string(s.TaskLimits.Tokens))
	}
	return nil
}

func orNull(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("null")
	}
	return raw
}
