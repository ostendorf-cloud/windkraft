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
			"Times are UTC. The buckets are 15 minutes for 24h, 1 hour for 7d, 6 hours for 30d and 1 day for 90d. Turns of a chat and sortings of messages count too and have no project.\n" +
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
