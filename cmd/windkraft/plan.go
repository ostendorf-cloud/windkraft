// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// maxPlanFile is the most bytes a plan file may have.
const maxPlanFile = 4 << 20

func (a *app) initiativesCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "initiatives", Short: "Work with initiatives", Args: cobra.NoArgs, RunE: helpRun}
	cmd.AddCommand(a.initiativesPlan())
	return cmd
}

func (a *app) initiativesPlan() *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use:   "plan <id|number>",
		Short: "Create the tasks of an approved initiative from a plan file",
		Long: "Sends the plan of an approved initiative and prints, for each task, whether it was created or reused.\n" +
			"The plan file is JSON: {\"tasks\": [{\"key\", \"project_id\", \"title\", \"description\", \"priority\", \"conditions\"}]}.\n" +
			"A task with the same key as an open task of the project is reused, so the same plan can be sent again.\n" +
			"--file - reads the plan from the standard input.",
		Example: "  windkraft initiatives plan 7 --file plan.json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if file == "" {
				return usagef("--file is required")
			}
			text, err := a.readText(file, "plan", maxPlanFile)
			if err != nil {
				return err
			}
			var plan gen.InitiativePlan
			dec := json.NewDecoder(bytes.NewReader([]byte(text)))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&plan); err != nil {
				return usagef("the plan file is not a valid plan: %v", err)
			}
			if len(plan.Tasks) == 0 {
				return usagef("the plan file has no tasks")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			id, err := c.FindInitiative(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			res, err := c.PlanInitiative(cmd.Context(), id, plan)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(res)
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "KEY\tTASK\tRESULT\tWAITS FOR")
			for _, t := range res.Tasks {
				result := "created"
				if t.Reused {
					result = "reused"
				}
				_, _ = fmt.Fprintf(w, "%s\t#%d\t%s\t%s\n", oneLine(t.Key), t.Task.Number, result, waitsFor(t.Task.OpenConditions))
			}
			return w.Flush()
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "JSON file with the plan, or - for the standard input (required)")
	return cmd
}

func waitsFor(n int) string {
	switch n {
	case 0:
		return "nothing"
	case 1:
		return "1 condition"
	default:
		return fmt.Sprintf("%d conditions", n)
	}
}

func (a *app) tasksConditions() *cobra.Command {
	cmd := &cobra.Command{Use: "conditions", Short: "Work with the start conditions of a task", Args: cobra.NoArgs, RunE: helpRun}
	cmd.AddCommand(&cobra.Command{
		Use:   "remove <task id|number> <condition id>",
		Short: "Remove a start condition of a task",
		Long: "Removes one start condition. The task no longer waits for it.\n" +
			"The command asks no question, because it runs unattended: name the right condition. Show the task with --output json to see the IDs.",
		Example: "  windkraft tasks conditions remove 42 0192f0c2-6a0d-7c1e-9d3b-1f2a3b4c5d6e",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			condition, err := uuid.Parse(strings.TrimSpace(args[1]))
			if err != nil {
				return usagef("%q is not a condition ID", args[1])
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			task, err := c.FindTask(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := c.DeleteCondition(cmd.Context(), task.Id, condition); err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(map[string]any{"task_id": task.Id, "condition_id": condition, "removed": true})
			}
			_, _ = fmt.Fprintf(a.stdout, "Removed the condition from task #%d\n", task.Number)
			return nil
		},
	})
	return cmd
}
