// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// runReportFlags are the flags both run reports take.
func runReportFlags(cmd *cobra.Command, r *cli.RunReport) {
	f := cmd.Flags()
	f.StringVar(&r.Range, "range", cli.DefaultRunRange, "how far back: "+strings.Join(cli.RunRanges(), ", "))
	f.StringVar(&r.Project, "project", "", "only the runs of tasks of this project, by name or ID")
	f.StringVar(&r.Account, "account", "", "only the runs of this provider account")
	f.StringVar(&r.Runner, "runner", "", "only the runs of this runner, by ID or exact name")
}

func checkRunRange(r cli.RunReport) error {
	if !cli.ValidRunRange(r.Range) {
		return usagef("--range is %q: use one of %s", r.Range, strings.Join(cli.RunRanges(), ", "))
	}
	return nil
}

// bucketTime is the start of a bucket, in UTC.
func bucketTime(t time.Time) string { return t.UTC().Format("2006-01-02 15:04") }

func (a *app) runsActivity() *cobra.Command {
	var (
		report cli.RunReport
		by     string
	)
	cmd := &cobra.Command{
		Use:   "activity",
		Short: "Show how many runs were live over time, by runner, account or step",
		Long: "Prints one row for each bucket of time and group in which a run was live. AVERAGE is the number of runs live at the same time on average, PEAK the most at one moment. " +
			"Times are UTC. The buckets are 15 minutes for 24h, 1 hour for 7d, 6 hours for 30d and 1 day for 90d. Turns of the orchestrator and of earlier chats count too and have no project.\n" +
			"-o json prints the report as the API returns it.",
		Example: "  windkraft runs activity\n  windkraft runs activity --range 7d --by step\n  windkraft runs activity --runner workstation -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkRunRange(report); err != nil {
				return err
			}
			if !slices.Contains([]string{"runner", "account", "step"}, by) {
				return usagef("--by is %q: use runner, account or step", by)
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			out, err := c.RunActivity(cmd.Context(), report, by, time.Now())
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			w := a.table()
			_, _ = fmt.Fprintf(w, "START\t%s\tAVERAGE\tPEAK\n", strings.ToUpper(by))
			for _, p := range out.Points {
				name := p.Label
				if out.GroupBy == gen.RunGroupByStep {
					name = cli.WorkName(p.Key, p.Label)
				}
				if name == "" {
					name = "No account"
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%.2f\t%d\n", bucketTime(p.Start), oneLine(name), p.Average, p.Peak)
			}
			return w.Flush()
		},
	}
	runReportFlags(cmd, &report)
	cmd.Flags().StringVar(&by, "by", "runner", "split by runner, account or step")
	return cmd
}

func (a *app) runsEndings() *cobra.Command {
	var report cli.RunReport
	cmd := &cobra.Command{
		Use:   "endings",
		Short: "Show how runs ended over time, and the runs that hit their time limit",
		Long: "Prints for each bucket of time how many runs ended done, sent back to an earlier step, failed, at their time limit or otherwise (stopped, usage limit, blocked), then the totals and the newest 20 runs that hit their time limit. " +
			"Times are UTC. The buckets are those of `runs activity`.\n" +
			"-o json prints the report as the API returns it.",
		Example: "  windkraft runs endings\n  windkraft runs endings --range 30d --project shop-api",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkRunRange(report); err != nil {
				return err
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			out, err := c.RunEndings(cmd.Context(), report, time.Now())
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			w := a.table()
			row := func(name string, n gen.RunEndingCounts) {
				_, _ = fmt.Fprintf(w, "%s\t%d\t%d\t%d\t%d\t%d\n", name, n.Done, n.SentBack, n.Failed, n.Timeout, n.Other)
			}
			_, _ = fmt.Fprintln(w, "START\tDONE\tSENT BACK\tFAILED\tTIMEOUT\tOTHER")
			for _, p := range out.Points {
				row(bucketTime(p.Start), gen.RunEndingCounts{Done: p.Done, SentBack: p.SentBack, Failed: p.Failed, Timeout: p.Timeout, Other: p.Other})
			}
			row("TOTAL", out.Totals)
			if err := w.Flush(); err != nil {
				return err
			}
			if len(out.Timeouts) == 0 {
				return nil
			}
			_, _ = fmt.Fprintf(a.stdout, "\nHit their time limit: %d\n", out.Totals.Timeout)
			w = a.table()
			_, _ = fmt.Fprintln(w, "ENDED\tRUN\tTASK\tSTEP\tRUNNER\tDURATION\tTITLE")
			for _, r := range out.Timeouts {
				task, title := "-", "-"
				if r.TaskNumber != nil {
					task = fmt.Sprintf("#%d", *r.TaskNumber)
				}
				if r.TaskTitle != nil {
					title = oneLine(*r.TaskTitle)
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", bucketTime(r.EndedAt), r.RunId, task,
					oneLine(cli.WorkName(r.StepKey, r.StepName)), oneLine(r.RunnerName),
					time.Duration(r.RunSeconds*float64(time.Second)).Round(time.Second), title)
			}
			return w.Flush()
		},
	}
	runReportFlags(cmd, &report)
	return cmd
}

func (a *app) activityCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "activity",
		Short: "Show what holds the work up and what the orchestrator does: tasks, waiting times, host load, quota and decisions",
		Long: "today shows the numbers of today, tasks the open tasks by state and the waiting times, resources the load of the hosts, the slots and the quota, limits what was left of each limit, reading says in words what holds the work up, and orchestrator shows what the orchestrator does and costs.\n" +
			"-o json prints each report as the API returns it.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.activityToday(), a.activityTasks(), a.activityResources(), a.activityLimits(), a.activityReading(), a.activityOrchestrator())
	return cmd
}

func rangeFlag(cmd *cobra.Command, r *cli.RunReport) {
	cmd.Flags().StringVar(&r.Range, "range", cli.DefaultRunRange, "how far back: "+strings.Join(cli.RunRanges(), ", "))
}

func (a *app) activityToday() *cobra.Command {
	var project, zone string
	cmd := &cobra.Command{
		Use:   "today",
		Short: "Show the open, running and waiting tasks, and what was closed today",
		Long: "Open tasks are all but backlog, done and canceled. Open is running plus waiting. --time-zone sets which day is today.\n" +
			"-o json prints the report as the API returns it.",
		Example: "  windkraft activity today\n  windkraft activity today --time-zone Europe/Berlin --project shop-api",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			out, err := c.ActivityToday(cmd.Context(), project, zone)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			w := a.table()
			row := func(name string, n int64) { _, _ = fmt.Fprintf(w, "%s\t%d\n", name, n) }
			_, _ = fmt.Fprintf(w, "Day\t%s (%s)\n", out.Date.Format(time.DateOnly), oneLine(out.TimeZone))
			row("Open", out.Open)
			row("Running", out.Running)
			row("Waiting", out.Waiting.Total)
			row("  for a runner", out.Waiting.Runner)
			row("  at a limit", out.Waiting.Limit)
			row("  for another task", out.Waiting.Dependency)
			row("  for a person", out.Waiting.Person)
			row("  for the orchestrator", out.Waiting.Orchestrator)
			row("  other", out.Waiting.Other)
			row("Backlog", out.Backlog)
			row("Done today", out.Closed.Done)
			row("Canceled today", out.Closed.Canceled)
			return w.Flush()
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "only the tasks of this project, by name or ID")
	cmd.Flags().StringVar(&zone, "time-zone", "UTC", "IANA time zone that sets which day is today")
	return cmd
}

// taskKinds are the columns of the open tasks by state, in the order of the web app.
var taskKinds = []struct {
	kind  gen.TaskActivityKind
	title string
}{
	{gen.TaskActivityKindRunning, "RUNNING"},
	{gen.TaskActivityKindChecking, "CHECKING"},
	{gen.TaskActivityKindRunner, "RUNNER"},
	{gen.TaskActivityKindLimit, "LIMIT"},
	{gen.TaskActivityKindDependency, "DEPENDENCY"},
	{gen.TaskActivityKindPerson, "PERSON"},
	{gen.TaskActivityKindOrchestrator, "ORCHESTRATOR"},
	{gen.TaskActivityKindOther, "OTHER"},
}

func (a *app) activityTasks() *cobra.Command {
	var (
		report cli.RunReport
		zone   string
	)
	cmd := &cobra.Command{
		Use:   "tasks",
		Short: "Show the open tasks by state over time, and how long they waited",
		Long: "Prints for each bucket of time the average number of open tasks by state, then the median and the slowest tenth of the waits that ended in the range, the waits still open, the time from the first run to done, and the tasks opened and closed per day. " +
			"Times are UTC, the days are those of --time-zone. The buckets are those of `runs activity`. Before the history was recorded there is no row.\n" +
			"-o json prints the report as the API returns it.",
		Example: "  windkraft activity tasks\n  windkraft activity tasks --range 7d --time-zone Europe/Berlin",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkRunRange(report); err != nil {
				return err
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			out, err := c.TaskActivity(cmd.Context(), report, zone, time.Now())
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			if out.RecordedFrom == nil {
				_, _ = fmt.Fprintln(a.stdout, "No history is recorded yet.")
			} else {
				_, _ = fmt.Fprintf(a.stdout, "Recorded since %s UTC. Days in %s.\n\n", bucketTime(*out.RecordedFrom), oneLine(out.TimeZone))
			}
			w := a.table()
			head := "START"
			for _, k := range taskKinds {
				head += "\t" + k.title
			}
			_, _ = fmt.Fprintln(w, head)
			values := map[string]map[gen.TaskActivityKind]float64{}
			var starts []string
			for _, p := range out.Points {
				start := bucketTime(p.Start)
				if values[start] == nil {
					values[start] = map[gen.TaskActivityKind]float64{}
					starts = append(starts, start)
				}
				values[start][p.Kind] += p.Average
			}
			for _, start := range starts {
				line := start
				for _, k := range taskKinds {
					line += fmt.Sprintf("\t%.2f", values[start][k.kind])
				}
				_, _ = fmt.Fprintln(w, line)
			}
			if err := w.Flush(); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(a.stdout)
			w = a.table()
			_, _ = fmt.Fprintln(w, "WAIT\tMEDIAN\tSLOWEST TENTH\tNUMBER\tSTILL WAITING\tOLDEST")
			row := func(name string, x gen.ActivityWaits) {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%d\t%s\n", name, cli.Duration(x.MedianSeconds), cli.Duration(x.SlowestTenthSeconds), x.Count, x.Open, cli.Duration(x.OldestOpenSeconds))
			}
			row("Runner", out.Waits.Runner)
			row("Person", out.Waits.Person)
			row("Orchestrator", out.Waits.Orchestrator)
			d := out.StartToDone
			_, _ = fmt.Fprintf(w, "Start to done\t%s\t%s\t%d\t-\t-\n", cli.Duration(d.MedianSeconds), cli.Duration(d.SlowestTenthSeconds), d.Count)
			if err := w.Flush(); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(a.stdout)
			w = a.table()
			_, _ = fmt.Fprintln(w, "DAY\tOPENED\tDONE\tCANCELED")
			for _, day := range out.Days {
				_, _ = fmt.Fprintf(w, "%s\t%d\t%d\t%d\n", day.Date.Format(time.DateOnly), day.Opened, day.Done, day.Canceled)
			}
			return w.Flush()
		},
	}
	rangeFlag(cmd, &report)
	cmd.Flags().StringVar(&report.Project, "project", "", "only the tasks of this project, by name or ID")
	cmd.Flags().StringVar(&zone, "time-zone", "UTC", "IANA time zone of the days of opened and closed tasks")
	return cmd
}

func (a *app) activityResources() *cobra.Command {
	var report cli.RunReport
	cmd := &cobra.Command{
		Use:   "resources",
		Short: "Show the CPU, memory and slots of the runners and the quota left over time",
		Long: "Prints for each bucket of time the average CPU and memory of each runner and its slots at the end of the bucket, then the least quota left of each account and the limit it comes from. " +
			"A value that is not known shows as -. Times are UTC. The buckets are those of `runs activity`.\n" +
			"-o json prints the report as the API returns it.",
		Example: "  windkraft activity resources\n  windkraft activity resources --range 7d --runner workstation",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkRunRange(report); err != nil {
				return err
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			out, err := c.ResourceActivity(cmd.Context(), report, time.Now())
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			percent := func(v *float64) string {
				if v == nil {
					return "-"
				}
				return fmt.Sprintf("%.0f%%", *v)
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "START\tRUNNER\tCPU\tMEMORY\tSLOTS")
			for _, r := range out.Runners {
				for _, p := range r.Points {
					slots := "-"
					if p.Slots != nil {
						slots = strconv.Itoa(*p.Slots)
					}
					_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", bucketTime(p.Start), oneLine(r.Name), percent(p.CpuPercent), percent(p.MemoryPercent), slots)
				}
			}
			if err := w.Flush(); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(a.stdout)
			w = a.table()
			_, _ = fmt.Fprintln(w, "START\tACCOUNT\tQUOTA LEFT\tLIMIT")
			for _, acc := range out.Accounts {
				for _, p := range acc.Points {
					_, _ = fmt.Fprintf(w, "%s\t%s\t%d%%\t%s\n", bucketTime(p.Start), oneLine(acc.Account), p.LeftPercent, oneLine(p.Window))
				}
			}
			return w.Flush()
		},
	}
	rangeFlag(cmd, &report)
	cmd.Flags().StringVar(&report.Runner, "runner", "", "only the CPU, memory and slots of this runner, by ID or exact name")
	cmd.Flags().StringVar(&report.Account, "account", "", "only the quota of this provider account")
	return cmd
}

func (a *app) activityLimits() *cobra.Command {
	var (
		report cli.RunReport
		window string
	)
	cmd := &cobra.Command{
		Use:   "limits",
		Short: "Show what was left of each limit of the accounts over time",
		Long: "Prints one row for each stretch in which a limit of an account had one value: from when to when, the share left and when the limit starts again. " +
			"A time without a row is a time without a known value. A reading holds for up to 6 hours. Times are UTC and an unknown reset is -.\n" +
			"-o json prints the report as the API returns it.",
		Example: "  windkraft activity limits --window week --range 7d\n  windkraft activity limits --account claude-a -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkRunRange(report); err != nil {
				return err
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			out, err := c.LimitActivity(cmd.Context(), report, window, time.Now())
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "ACCOUNT\tWINDOW\tFROM\tTO\tLEFT\tRESETS")
			for _, acc := range out.Accounts {
				for _, limit := range acc.Windows {
					for _, s := range limit.Spans {
						reset := "-"
						if s.ResetsAt != nil {
							reset = bucketTime(*s.ResetsAt)
						}
						_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d%%\t%s\n", oneLine(acc.Account), oneLine(limit.Window), bucketTime(s.From), bucketTime(s.To), s.LeftPercent, reset)
					}
				}
			}
			return w.Flush()
		},
	}
	rangeFlag(cmd, &report)
	cmd.Flags().StringVar(&report.Account, "account", "", "only the limits of this provider account")
	cmd.Flags().StringVar(&window, "window", "", "only this limit: five_hour, week or model:<name>")
	return cmd
}

func (a *app) activityReading() *cobra.Command {
	var report cli.RunReport
	cmd := &cobra.Command{
		Use:   "reading",
		Short: "Say in words what holds the work up",
		Long: "Prints the findings of fixed rules over the whole installation, the one with the most held time first.\n" +
			"-o json prints the report as the API returns it: keys and numbers.",
		Example: "  windkraft activity reading\n  windkraft activity reading --range 7d",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkRunRange(report); err != nil {
				return err
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			out, err := c.ActivityReading(cmd.Context(), report.Range, time.Now())
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			for _, s := range cli.FindingSentences(out.Findings) {
				_, _ = fmt.Fprintf(a.stdout, "- %s\n", oneLine(s))
			}
			return nil
		},
	}
	rangeFlag(cmd, &report)
	return cmd
}

// orchestratorTurnNames are the source and the stage as the columns name them.
var orchestratorTurnNames = map[string]string{
	string(gen.TurnBuiltIn): "built-in", string(gen.TurnExternal): "outside session",
}

func (a *app) activityOrchestrator() *cobra.Command {
	var report cli.RunReport
	cmd := &cobra.Command{
		Use:   "orchestrator",
		Short: "Show the turns, cost and decisions of the orchestrator and how long you took to answer",
		Long: "Prints the turns of the orchestrator by source and stage with their tokens and cost, its decisions per action of the authority with the authority now, and the median and the slowest tenth of the time a person took to answer. " +
			"Turns and decisions go by the time the turn or the action was created, answers by the time of the answer. A value that is not recorded shows as -.\n" +
			"-o json prints the report as the API returns it.",
		Example: "  windkraft activity orchestrator\n  windkraft activity orchestrator --range 30d",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkRunRange(report); err != nil {
				return err
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			out, err := c.OrchestratorActivity(cmd.Context(), report.Range, time.Now())
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			return a.printOrchestratorActivity(out)
		},
	}
	rangeFlag(cmd, &report)
	return cmd
}

func (a *app) printOrchestratorActivity(out gen.OrchestratorActivity) error {
	count := func(v *int64) string {
		if v == nil {
			return "-"
		}
		return strconv.FormatInt(*v, 10)
	}
	w := a.table()
	_, _ = fmt.Fprintln(w, "SOURCE\tSTAGE\tTURNS\tRUNS\tWITH USAGE\tINPUT\tOUTPUT\tCACHE READ\tCACHE WRITE\tCOST")
	for _, t := range out.Turns {
		cost := "-"
		if t.CostUsd != nil {
			cost = fmt.Sprintf("$%.2f", *t.CostUsd)
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%d\t%s\t%s\t%s\t%s\t%s\n", orchestratorTurnNames[string(t.Source)], oneLine(string(t.Stage)),
			t.Turns, t.Runs, t.RunsWithUsage, count(t.InputTokens), count(t.OutputTokens), count(t.CacheReadTokens), count(t.CacheCreationTokens), cost)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(a.stdout)
	w = a.table()
	_, _ = fmt.Fprintln(w, "ACTION\tAUTHORITY\tALONE\tACCEPTED\tPASSED ON\tDECLINED\tTAKEN BACK")
	var total gen.OrchestratorActivityDecisions
	row := func(action, authority string, d gen.OrchestratorActivityDecisions) {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%d\t%d\t%d\n", action, authority, d.Alone, d.Accepted, d.PassedOn, d.Declined, d.TakenBack)
	}
	for _, d := range out.Decisions {
		row(oneLine(string(d.Key)), oneLine(string(d.Mode)), d)
		total.Alone += d.Alone
		total.Accepted += d.Accepted
		total.PassedOn += d.PassedOn
		total.Declined += d.Declined
		total.TakenBack += d.TakenBack
	}
	row("TOTAL", "-", total)
	if err := w.Flush(); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(a.stdout)
	duration := func(v *float64) string {
		if v == nil {
			return "-"
		}
		return cli.Duration(v)
	}
	w = a.table()
	_, _ = fmt.Fprintln(w, "ANSWER\tMEDIAN\tSLOWEST TENTH\tNUMBER")
	for _, r := range []struct {
		name string
		d    gen.ActivityDurations
	}{
		{"All", out.Answers.Total},
		{"Proposals", out.Answers.Proposals},
		{"Questions", out.Answers.Questions},
		{"Tasks passed on", out.Answers.PassedOn},
	} {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%d\n", r.name, duration(r.d.MedianSeconds), duration(r.d.SlowestTenthSeconds), r.d.Count)
	}
	return w.Flush()
}
