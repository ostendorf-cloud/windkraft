// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// percent writes a share, or a dash when there are too few cases for one.
func shareOf(share *float64) string {
	if share == nil {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", *share*100)
}

// decimal writes a median, or a dash when there are too few cases for one.
func decimal(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%g", *v)
}

// groupName is the name of a group of the statistics.
func groupName(by gen.StatisticsGroupBy, g gen.StatisticsGroup) string {
	if g.Label != "" {
		return oneLine(g.Label)
	}
	if by == gen.StatisticsGroupByModel {
		return "Default model"
	}
	return "Unknown"
}

func seconds(s float64) string {
	return time.Duration(s * float64(time.Second)).Round(time.Second).String()
}

func (a *app) runsStatistics() *cobra.Command {
	var (
		report cli.RunReport
		by     string
		list   cli.StatisticsList
	)
	cmd := &cobra.Command{
		Use:   "statistics",
		Short: "Show how often work goes back and why, what fails and what the repeats cost",
		Long: "Counts tasks and the runs of tasks, not turns of the orchestrator or of earlier chats. A return is a result of an agent or check step that sends the task to an earlier step. " +
			"A dash stands for a percentage, median or slowest tenth that rests on fewer than 10 cases.\n" +
			"--tasks lists the tasks behind one number: " + strings.Join(cli.StatisticsMetrics(), ", ") + ". --key narrows it to one group of --by, --reason and --check to one reason or check.\n" +
			"-o json prints what the API returns.",
		Example: "  windkraft runs statistics\n  windkraft runs statistics --range 30d --by model\n  windkraft runs statistics --tasks returned --reason conflict",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkRunRange(report); err != nil {
				return err
			}
			if !slices.Contains(cli.StatisticsGroups(), by) {
				return usagef("--by is %q: use one of %s", by, strings.Join(cli.StatisticsGroups(), ", "))
			}
			if list.Metric == "" && (list.Key != "" || list.Reason != "" || list.Check != "") {
				return usagef("--key, --reason and --check narrow a list: name the number with --tasks")
			}
			if list.Metric != "" && !slices.Contains(cli.StatisticsMetrics(), list.Metric) {
				return usagef("--tasks is %q: use one of %s", list.Metric, strings.Join(cli.StatisticsMetrics(), ", "))
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			if list.Metric != "" {
				out, err := c.StatisticsTasks(cmd.Context(), report, by, list, time.Now())
				if err != nil {
					return err
				}
				if a.output == "json" {
					return a.json(out)
				}
				return a.statisticsTasks(out)
			}
			out, err := c.RunStatistics(cmd.Context(), report, by, time.Now())
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			return a.statistics(out)
		},
	}
	runReportFlags(cmd, &report)
	f := cmd.Flags()
	f.StringVar(&by, "by", "step", "split by "+strings.Join(cli.StatisticsGroups(), ", "))
	f.StringVar(&list.Metric, "tasks", "", "list the tasks behind this number")
	f.StringVar(&list.Key, "key", "", "with --tasks: only this group, by the key of the JSON output")
	f.StringVar(&list.Reason, "reason", "", "with --tasks: only this reason")
	f.StringVar(&list.Check, "check", "", "with --tasks check_failed or check_repeated: only this check")
	return cmd
}

func (a *app) statisticsTasks(out gen.StatisticsTaskList) error {
	w := a.table()
	_, _ = fmt.Fprintln(w, "TASK\tCOUNT\tSTATE\tPROJECT\tNEWEST\tTITLE")
	for _, t := range out.Items {
		_, _ = fmt.Fprintf(w, "#%d\t%d\t%s\t%s\t%s\t%s\n", t.Number, t.Count, t.State, oneLine(t.ProjectName), bucketTime(t.LastAt), oneLine(t.Title))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(a.stdout, "Total %d in %d tasks, %d listed\n", out.Total, out.Tasks, len(out.Items))
	return nil
}

func (a *app) statistics(out gen.RunStatistics) error {
	type row struct {
		name string
		n    gen.StatisticsNumbers
	}
	rows := make([]row, 0, len(out.Groups)+1)
	for _, g := range out.Groups {
		rows = append(rows, row{groupName(out.GroupBy, g), gen.StatisticsNumbers{
			AutomaticReturns: g.AutomaticReturns, Returns: g.Returns, FirstPass: g.FirstPass, Rounds: g.Rounds, Runs: g.Runs, RunsWithUsage: g.RunsWithUsage,
			FailedRuns: g.FailedRuns, FailedShare: g.FailedShare, Repeated: g.Repeated,
		}})
	}
	rows = append(rows, row{"TOTAL", out.Totals})
	head := strings.ToUpper(string(out.GroupBy))

	if n := out.Totals.AutomaticReturns; n != nil {
		_, _ = fmt.Fprintf(a.stdout, "Automatic returns before review: %d\n", *n)
	}
	_, _ = fmt.Fprintln(a.stdout, "Returns")
	w := a.table()
	_, _ = fmt.Fprintf(w, "%s\tALL RETURNS\tFINDING\tRED CHECK\tCONFLICT\tOTHER\tNOT RECORDED\n", head)
	for _, r := range rows {
		n := r.n.Returns
		_, _ = fmt.Fprintf(w, "%s\t%d\t%d\t%d\t%d\t%d\t%d\n", r.name, n.Total, n.Finding, n.RedCheck, n.Conflict, n.Other, n.NotRecorded)
	}
	if err := w.Flush(); err != nil {
		return err
	}

	_, _ = fmt.Fprintln(a.stdout, "\nFirst pass and rounds")
	w = a.table()
	_, _ = fmt.Fprintf(w, "%s\tFIRST RESULTS\tPASSED\tSHARE\tDONE TASKS\tONE ROUND\tSHARE\tMEDIAN\tSLOWEST TENTH\n", head)
	for _, r := range rows {
		f := r.n.FirstPass
		_, _ = fmt.Fprintf(w, "%s\t%d\t%d\t%s", r.name, f.Cases, f.Passed, shareOf(f.Share))
		if t := r.n.Rounds; t != nil {
			_, _ = fmt.Fprintf(w, "\t%d\t%d\t%s\t%s\t%s\n", t.Tasks, t.FirstPass, shareOf(t.FirstPassShare), decimal(t.Median), decimal(t.SlowestTenth))
		} else {
			_, _ = fmt.Fprint(w, "\t\t\t\t\t\n")
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}

	_, _ = fmt.Fprintln(a.stdout, "\nRuns")
	w = a.table()
	_, _ = fmt.Fprintf(w, "%s\tRUNS\tFAILED\tSHARE\n", head)
	for _, r := range rows {
		_, _ = fmt.Fprintf(w, "%s\t%d\t%d\t%s\n", r.name, r.n.Runs, r.n.FailedRuns, shareOf(r.n.FailedShare))
	}
	if err := w.Flush(); err != nil {
		return err
	}

	_, _ = fmt.Fprintln(a.stdout, "\nCost of repeats")
	w = a.table()
	_, _ = fmt.Fprintf(w, "%s\tREPEATS\tRUNS\tRUN TIME\tSHARE\tCOST USD\tSHARE\tWITH USAGE\n", head)
	for _, r := range rows {
		for _, part := range []struct {
			name string
			c    gen.RepeatCost
		}{
			{"all repeats", r.n.Repeated.Total},
			{"after failure", r.n.Repeated.AfterFailure},
			{"another round", r.n.Repeated.AnotherRound},
		} {
			c := part.c
			_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\t%.2f\t%s\t%d of %d\n", r.name, part.name, c.Runs,
				seconds(c.RunSeconds), shareOf(c.RunSecondsShare), c.CostUsd, shareOf(c.CostShare), c.RunsWithUsage, c.Runs)
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}

	if len(out.Failures.ByReason) > 0 {
		_, _ = fmt.Fprintln(a.stdout, "\nFailures")
		w = a.table()
		_, _ = fmt.Fprintln(w, "REASON OR RUNNER\tRUNS")
		for _, f := range out.Failures.ByReason {
			_, _ = fmt.Fprintf(w, "%s\t%d\n", f.Reason, f.Runs)
		}
		for _, f := range out.Failures.ByRunner {
			_, _ = fmt.Fprintf(w, "%s\t%d\n", oneLine(f.Name), f.Runs)
		}
		if err := w.Flush(); err != nil {
			return err
		}
	}
	if len(out.Checks) > 0 {
		_, _ = fmt.Fprintln(a.stdout, "\nChecks")
		w = a.table()
		_, _ = fmt.Fprintln(w, "CHECK\tFAILED\tPASSED ON THE REPEAT")
		for _, c := range out.Checks {
			_, _ = fmt.Fprintf(w, "%s\t%d\t%d\n", oneLine(c.Name), c.Failed, c.PassedOnRepeat)
		}
		if err := w.Flush(); err != nil {
			return err
		}
	}
	_, _ = fmt.Fprintln(a.stdout, "\nFindings of agents")
	f := out.Findings
	if f == nil {
		_, _ = fmt.Fprintln(a.stdout, "Not shown with --account or --runner: a filed task has neither.")
		return nil
	}
	_, _ = fmt.Fprintf(a.stdout, "Filed %d, open %d, done %d, rejected %d (%s of the ended ones): duplicate %d, not wanted %d, not recorded %d\n",
		f.Filed, f.Open, f.Done, f.Rejected.Total, shareOf(f.RejectedShare), f.Rejected.Duplicate, f.Rejected.NotWanted, f.Rejected.NotRecorded)
	return nil
}

func (a *app) tasksRounds() *cobra.Command {
	return &cobra.Command{
		Use:     "rounds <id|number>",
		Short:   "Show how often a task was sent back, and why",
		Long:    "A task starts in round 1. Each return to an earlier step begins another one. -o json prints what the API returns.",
		Example: "  windkraft tasks rounds 42",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			task, err := c.FindTask(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			out, err := c.TaskRounds(cmd.Context(), task.Id)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			_, _ = fmt.Fprintf(a.stdout, "Task #%d: %d rounds\n", task.Number, out.Rounds)
			if len(out.Returns) == 0 {
				return nil
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "ROUND\tSENT BACK\tFROM\tTO\tREASON\tRED CHECKS")
			for i, r := range out.Returns {
				_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\n", i+2, bucketTime(r.At), oneLine(r.StepName), oneLine(r.TargetStepName),
					r.Reason, oneLine(strings.Join(r.RedChecks, ", ")))
			}
			return w.Flush()
		},
	}
}

func (a *app) tasksUsage() *cobra.Command {
	return &cobra.Command{
		Use:   "usage <id|number>",
		Short: "Show the tokens and the estimated cost of a task by step",
		Long: "Sums the ended runs of a task, one row per step. A running run adds nothing to the numbers yet: the column RUNNING counts the runs of a step that are live. " +
			"The cost is an estimate at list price. Windkraft estimates it when the agent reports none. It is incomplete when requests have no cost. -o json prints what the API returns.",
		Example: "  windkraft tasks usage 42",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			task, err := c.FindTask(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			out, err := c.TaskUsage(cmd.Context(), task.Id)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			_, _ = fmt.Fprintf(a.stdout, "Usage of task #%d\n", task.Number)
			if l := out.LimitsEffective; l != nil && l.UsedTokens != nil && l.Tokens != nil {
				_, _ = fmt.Fprintf(a.stdout, "Weighted tokens: %d / %d (0 means off)\n", *l.UsedTokens, *l.Tokens)
			}
			w := a.table()
			_, _ = fmt.Fprintf(w, "STEP\t%s\tRUNNING\n", usageHead)
			var live int64
			for _, s := range out.Steps {
				name := s.StepName
				if name == "" {
					name = s.StepKey
				}
				live += s.LiveRuns
				_, _ = fmt.Fprintf(w, "%s\t%s\t%d\n", oneLine(name), usageColumns(s.Sums), s.LiveRuns)
			}
			_, _ = fmt.Fprintf(w, "TOTAL\t%s\t%d\n", usageColumns(out.Total), live)
			if err := w.Flush(); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(a.stdout)
			a.costNotes(out.Total)
			return nil
		},
	}
}
