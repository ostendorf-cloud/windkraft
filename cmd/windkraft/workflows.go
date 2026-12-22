// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

func (a *app) workflowsCommand() *cobra.Command {
	workflows := &cobra.Command{
		Use:   "workflows",
		Short: "Show workflows and choose what runs their agent steps",
		Long: "Lists and shows workflows, and sets the run choice and the fallbacks of an agent step.\n" +
			"A run choice names the provider (claude, codex, antigravity or opencode) and, optionally, the account, the model and the thinking level. A step without one takes the default of `windkraft providers default`.\n" +
			"A built-in workflow comes with the release and is read only, but what runs its steps can be set.",
		Args: cobra.NoArgs,
		RunE: helpRun,
	}
	workflows.AddCommand(a.workflowsList(), a.workflowsShow(), a.workflowsSetRun(), a.workflowsSetFallbacks(), a.workflowsClearRun())
	return workflows
}

func (a *app) workflowsList() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the workflows",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			list, err := c.ListWorkflows(cmd.Context())
			if err != nil {
				return err
			}
			if a.output == "json" {
				if list == nil {
					list = []gen.Workflow{}
				}
				return a.json(list)
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "ID\tNAME\tVERSION\tSTEPS\tBUILT IN")
			for _, wf := range list {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%s\n", wf.Id, oneLine(wf.Name), wf.Version, len(wf.Steps), builtInColumn(wf))
			}
			return w.Flush()
		},
	}
}

func (a *app) workflowsShow() *cobra.Command {
	return &cobra.Command{
		Use:   "show <id or name>",
		Short: "Show a workflow with the run choice of each agent step",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			wf, err := c.ResolveWorkflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(wf)
			}
			header := fmt.Sprintf("%s  %s  version %d", wf.Id, oneLine(wf.Name), wf.Version)
			if wf.BuiltIn {
				header += "  built in, release " + builtInColumn(wf)
			}
			_, _ = fmt.Fprintln(a.stdout, header)
			w := a.table()
			_, _ = fmt.Fprintln(w, "KEY\tNAME\tTYPE\tRUN\tFALLBACKS")
			for _, s := range wf.Steps {
				run, fallbacks := "-", "-"
				if s.Agent != nil {
					run = "default"
					if s.Agent.Run != nil {
						run = cli.FormatRunChoice(*s.Agent.Run)
					}
					if s.Agent.Fallbacks != nil && len(*s.Agent.Fallbacks) > 0 {
						parts := make([]string, len(*s.Agent.Fallbacks))
						for i, f := range *s.Agent.Fallbacks {
							parts[i] = cli.FormatRunChoice(f)
						}
						fallbacks = strings.Join(parts, " > ")
					}
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", oneLine(s.Key), oneLine(s.Name), s.Type, run, fallbacks)
			}
			return w.Flush()
		},
	}
}

// builtInColumn is the release a built-in workflow comes with, or "-" for a
// workflow of a person.
func builtInColumn(wf gen.Workflow) string {
	if !wf.BuiltIn || wf.Release == nil {
		return "-"
	}
	return oneLine(*wf.Release)
}

func (a *app) printStepChange(wf gen.Workflow, key, what string) error {
	if a.output == "json" {
		return a.json(wf)
	}
	_, _ = fmt.Fprintf(a.stdout, "%s of step %s in workflow %s, now version %d\n", what, oneLine(key), oneLine(wf.Name), wf.Version)
	return nil
}

func (a *app) workflowsSetRun() *cobra.Command {
	var provider, account, model, thinking string
	cmd := &cobra.Command{
		Use:   "set-run <workflow> <step key>",
		Short: "Choose what runs an agent step",
		Long: "Sets the run choice of an agent step: the provider and, optionally, the account, the model and the thinking level. The fallbacks of the step stay.\n" +
			"The workflow is named by ID or name. The server checks the account, the model and the thinking level.",
		Example: "  windkraft workflows set-run Default review --provider codex --thinking high",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if provider == "" {
				return usagef("give --provider: %s", strings.Join(cli.Programs, ", "))
			}
			run, err := cli.RunChoiceOf(provider, account, model, thinking)
			if err != nil {
				return usagef("--provider: %v", err)
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			wf, err := c.SetStepRun(cmd.Context(), args[0], args[1], &run)
			if err != nil {
				return err
			}
			return a.printStepChange(wf, args[1], "set the run: "+cli.FormatRunChoice(run))
		},
	}
	runFlags(cmd, &provider, &account, &model, &thinking)
	return cmd
}

// runFlags adds the flags of a run choice.
func runFlags(cmd *cobra.Command, provider, account, model, thinking *string) {
	f := cmd.Flags()
	f.StringVar(provider, "provider", "", "the agent program: "+strings.Join(cli.Programs, ", "))
	f.StringVar(account, "account", "", "the provider account; without it any account of the provider")
	f.StringVar(model, "model", "", "the model; without it the program's own default")
	f.StringVar(thinking, "thinking", "", "the thinking level, such as low, medium or high; without it the program's own default")
}

func (a *app) workflowsSetFallbacks() *cobra.Command {
	var (
		fallbacks []string
		clearAll  bool
	)
	cmd := &cobra.Command{
		Use:   "set-fallbacks <workflow> <step key>",
		Short: "Set the fallbacks of an agent step",
		Long: "Replaces the fallbacks of an agent step with the ones given, in the order given: the scheduler tries them in this order when the run choice of the step cannot take the run now. At most 3.\n" +
			"A fallback is key=value pairs divided by commas: provider (required), account, model and thinking. --clear removes all fallbacks; without --fallback and without --clear the command is refused, so a forgotten flag deletes nothing.\n" +
			"The run choice of the step stays.",
		Example: "  windkraft workflows set-fallbacks Default review --fallback provider=claude,model=opus --fallback provider=codex,thinking=high",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clearAll && len(fallbacks) > 0 {
				return usagef("--clear and --fallback exclude each other")
			}
			if !clearAll && len(fallbacks) == 0 {
				return usagef("give at least one --fallback, or --clear to remove all of them")
			}
			if len(fallbacks) > cli.MaxFallbacks {
				return usagef("a step takes at most %d fallbacks, not %d", cli.MaxFallbacks, len(fallbacks))
			}
			list := make([]gen.RunChoice, 0, len(fallbacks))
			for _, text := range fallbacks {
				f, err := cli.ParseRunChoice(text)
				if err != nil {
					return usagef("--fallback %q: %v", text, err)
				}
				list = append(list, f)
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			wf, err := c.SetStepFallbacks(cmd.Context(), args[0], args[1], list)
			if err != nil {
				return err
			}
			if len(list) == 0 {
				return a.printStepChange(wf, args[1], "removed the fallbacks")
			}
			return a.printStepChange(wf, args[1], fmt.Sprintf("set %d fallbacks", len(list)))
		},
	}
	cmd.Flags().StringArrayVar(&fallbacks, "fallback", nil, "a fallback: provider=P[,account=A][,model=M][,thinking=T], repeatable, at most 3")
	cmd.Flags().BoolVar(&clearAll, "clear", false, "remove all fallbacks")
	return cmd
}

func (a *app) workflowsClearRun() *cobra.Command {
	return &cobra.Command{
		Use:   "clear-run <workflow> <step key>",
		Short: "Let an agent step take the default",
		Long:  "Removes the run choice of an agent step, so it takes the default of `windkraft providers default`. The fallbacks of the step stay.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			wf, err := c.ClearStepRun(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			return a.printStepChange(wf, args[1], "removed the run")
		},
	}
}
