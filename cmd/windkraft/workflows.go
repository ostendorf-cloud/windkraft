// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

func (a *app) workflowsCommand() *cobra.Command {
	workflows := &cobra.Command{
		Use:   "workflows",
		Short: "Show and change workflows and choose what runs their agent steps",
		Long: "Lists and shows workflows, copies, imports, exports, replaces, compares and deletes them, and sets the run choice, the fallbacks and the time limit of an agent step.\n" +
			"A run choice names the provider (claude, codex, antigravity or opencode) and, optionally, the account, the model and the thinking level. A step without one takes the default of `windkraft providers default`.\n" +
			"A built-in workflow comes with the release and is read only, but what runs its steps and their time limits can be set. To change anything else, copy it.",
		Args: cobra.NoArgs,
		RunE: helpRun,
	}
	workflows.AddCommand(a.workflowsList(), a.workflowsShow(), a.workflowsSetRun(), a.workflowsSetFallbacks(), a.workflowsClearRun(),
		a.workflowsSetTimeout(), a.workflowsSetLimits(), a.workflowsCopy(), a.workflowsExport(), a.workflowsImport(), a.workflowsReplace(), a.workflowsCompare(), a.workflowsDelete())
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
			header := fmt.Sprintf("%s  %s  version %d  revision %d", wf.Id, oneLine(wf.Name), wf.Version, wf.Revision)
			if wf.BuiltIn {
				header += "  built in, release " + builtInColumn(wf)
			}
			_, _ = fmt.Fprintln(a.stdout, header)
			if o := wf.Origin; o != nil {
				_, _ = fmt.Fprintf(a.stdout, "copied from %s, revision %d\n", oneLine(o.Name), o.Revision)
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "KEY\tNAME\tTYPE\tRUN\tFALLBACKS\tTIME LIMIT\tCHARS\tWARN\tSTOP\tTASK TOKENS")
			for _, s := range wf.Steps {
				run, fallbacks, limit := "-", "-", "-"
				if s.Agent != nil {
					run = "default"
					if s.Agent.TimeoutSeconds != nil {
						limit = (time.Duration(*s.Agent.TimeoutSeconds) * time.Second).String()
					}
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
				caps := "-\t-\t-\t-"
				if a := s.Agent; a != nil {
					show := func(n []byte) string {
						if len(n) == 0 || string(n) == "null" {
							return "inherit"
						}
						if string(n) == "0" {
							return "off"
						}
						return oneLine(string(n))
					}
					caps = strings.Join([]string{show(a.CommandOutputChars), show(a.RunWarningTokens), show(a.RunStopTokens), show(a.TaskLimitTokens)}, "\t")
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", oneLine(s.Key), oneLine(s.Name), s.Type, run, fallbacks, limit, caps)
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

func (a *app) workflowsSetTimeout() *cobra.Command {
	return &cobra.Command{
		Use:   "set-timeout <workflow> <step key> <duration>",
		Short: "Set the time limit of an agent step",
		Long: "Sets how long a run of an agent step may take, such as 45m or 2h, from 1m to 24h. It works on a built-in workflow too and reaches a running task at its next run.\n" +
			"The run choice and the fallbacks of the step stay.",
		Example: "  windkraft workflows set-timeout Default implement 45m",
		Args:    cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			limit, err := time.ParseDuration(args[2])
			if err != nil || limit <= 0 || limit%time.Second != 0 {
				return usagef("%q is no time limit: give a duration such as 45m or 2h", args[2])
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			wf, err := c.SetStepTimeout(cmd.Context(), args[0], args[1], limit)
			if err != nil {
				return err
			}
			return a.printStepChange(wf, args[1], "set the time limit: "+limit.String())
		},
	}
}

// printWorkflow says what happened to a whole workflow.
func (a *app) printWorkflow(wf gen.Workflow, what string) error {
	if a.output == "json" {
		return a.json(wf)
	}
	_, _ = fmt.Fprintf(a.stdout, "%s workflow %s (%s), version %d, revision %d\n", what, oneLine(wf.Name), wf.Id, wf.Version, wf.Revision)
	return nil
}

func (a *app) workflowsCopy() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:     "copy <workflow>",
		Short:   "Copy a workflow to change it",
		Long:    "Creates a workflow of your own with the rules, steps and run settings of another one. Without --name it is called like it with (own).",
		Example: "  windkraft workflows copy Default --name \"Our flow\"",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			wf, err := c.CopyWorkflow(cmd.Context(), args[0], name)
			if err != nil {
				return err
			}
			return a.printWorkflow(wf, "created")
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "the name of the copy")
	return cmd
}

func (a *app) workflowsExport() *cobra.Command {
	return &cobra.Command{
		Use:   "export <workflow>",
		Short: "Print a workflow as YAML",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			data, err := c.ExportWorkflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			_, err = a.stdout.Write(data)
			return err
		},
	}
}

// maxWorkflowFile is the largest YAML the server takes.
const maxWorkflowFile = 262144

// workflowFile reads the file of --file, or the input for "-".
func (a *app) workflowFile(path string) ([]byte, error) {
	if path == "" {
		return nil, usagef("give --file with a file of YAML, or - for the input")
	}
	in := a.stdin
	if path != "-" {
		f, err := os.Open(path) //nolint:gosec // The person names the file.
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		in = f
	}
	data, err := io.ReadAll(io.LimitReader(in, maxWorkflowFile+1))
	if err != nil {
		return nil, fmt.Errorf("read the workflow: %w", err)
	}
	if len(data) > maxWorkflowFile {
		return nil, usagef("the file has more than %d bytes", maxWorkflowFile)
	}
	return data, nil
}

func (a *app) workflowsImport() *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use:     "import --file <file or ->",
		Short:   "Create a workflow from YAML",
		Example: "  windkraft workflows export Default | windkraft workflows import --file -",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			data, err := a.workflowFile(file)
			if err != nil {
				return err
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			wf, err := c.ImportWorkflow(cmd.Context(), data)
			if err != nil {
				return err
			}
			return a.printWorkflow(wf, "created")
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "the YAML file, or - for the input")
	return cmd
}

func (a *app) workflowsReplace() *cobra.Command {
	var (
		file    string
		version int
	)
	cmd := &cobra.Command{
		Use:   "replace <workflow> --file <file or ->",
		Short: "Save YAML as the new text of a workflow",
		Long: "Saves the name, rules and steps of the YAML file in a workflow of your own. A changed text is a new revision: tasks that already ran keep theirs.\n" +
			"Without --version it takes the version it reads just before. With it, the server refuses when the workflow changed since that version.",
		Example: "  windkraft workflows export \"Our flow\" > flow.yaml\n  windkraft workflows replace \"Our flow\" --file flow.yaml",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if version < 0 {
				return usagef("--version is a number above zero")
			}
			data, err := a.workflowFile(file)
			if err != nil {
				return err
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			wf, err := c.ReplaceWorkflowYAML(cmd.Context(), args[0], data, version)
			if err != nil {
				return err
			}
			return a.printWorkflow(wf, "saved")
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "the YAML file, or - for the input")
	cmd.Flags().IntVar(&version, "version", 0, "the version you read")
	return cmd
}

// diffContext is how many equal lines a comparison shows around a change.
const diffContext = 3

func (a *app) workflowsCompare() *cobra.Command {
	return &cobra.Command{
		Use:   "compare <workflow>",
		Short: "Show how a copy differs from its built-in workflow",
		Long:  "Shows how a copy differs from the current text of the built-in workflow it came from: - is only in the built-in one, + only in the copy. Name and run settings are left out.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			got, err := c.CompareWorkflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(got)
			}
			if len(got.Sections) == 0 {
				_, _ = fmt.Fprintf(a.stdout, "no difference from %s\n", oneLine(got.Origin.Name))
				return nil
			}
			for _, s := range got.Sections {
				writeSection(a.stdout, s)
			}
			return nil
		},
	}
}

func writeSection(w io.Writer, s gen.WorkflowDiffSection) {
	title := "rules"
	switch s.Kind {
	case gen.WorkflowDiffRules:
	case gen.WorkflowDiffOrder:
		title = "order of the steps"
	case gen.WorkflowDiffStep:
		title = "step"
		if s.Key != nil {
			title += " " + oneLine(*s.Key)
		}
	}
	_, _ = fmt.Fprintf(w, "== %s\n", title)
	show := make([]bool, len(s.Lines))
	for i, l := range s.Lines {
		if l.Kind != gen.WorkflowDiffSame {
			for j := max(i-diffContext, 0); j <= min(i+diffContext, len(s.Lines)-1); j++ {
				show[j] = true
			}
		}
	}
	skipped := false
	for i, l := range s.Lines {
		if !show[i] {
			skipped = true
			continue
		}
		if skipped {
			_, _ = fmt.Fprintln(w, "  …")
			skipped = false
		}
		sign := " "
		switch l.Kind {
		case gen.WorkflowDiffAdded:
			sign = "+"
		case gen.WorkflowDiffRemoved:
			sign = "-"
		case gen.WorkflowDiffSame:
		}
		_, _ = fmt.Fprintf(w, "%s %s\n", sign, safeBlock(l.Text))
	}
	if skipped {
		_, _ = fmt.Fprintln(w, "  …")
	}
}

func (a *app) workflowsDelete() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <workflow>",
		Short: "Delete a workflow that nothing uses",
		Long:  "Deletes a workflow of your own that no project names and no open task is pinned to. An error names what still uses it. Finished tasks still show their steps.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			wf, err := c.DeleteWorkflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(map[string]any{"deleted": wf.Id})
			}
			_, _ = fmt.Fprintf(a.stdout, "deleted workflow %s\n", oneLine(wf.Name))
			return nil
		},
	}
}

func limitFlags(cmd *cobra.Command, v *cli.TokenChange) {
	f := cmd.Flags()
	f.StringVar(&v.Command, "command-output-chars", "", "command output characters (4000 to 128000, off or reset)")
	f.StringVar(&v.Warning, "run-warning-tokens", "", "weighted tokens for a warning (number, off or reset)")
	f.StringVar(&v.Stop, "run-stop-tokens", "", "weighted tokens for a stop (number, off or reset)")
	f.StringVar(&v.Task, "task-limit-tokens", "", "weighted tokens per task (number, off or reset)")
}

func (a *app) workflowsSetLimits() *cobra.Command {
	var v cli.TokenChange
	cmd := &cobra.Command{
		Use: "set-limits <workflow> <step key>", Short: "Set command output and weighted token limits for an agent step",
		Example: "  windkraft workflows set-limits Default implement --run-warning-tokens 1200000",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			wf, err := c.SetStepLimits(cmd.Context(), args[0], args[1], v)
			if err != nil {
				return err
			}
			return a.printStepChange(wf, args[1], "updated limits")
		},
	}
	limitFlags(cmd, &v)
	return cmd
}
