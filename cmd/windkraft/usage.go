// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// usageOutput is the JSON output of usage: both answers as the API gives them.
type usageOutput struct {
	Usage   gen.UsageReport `json:"usage"`
	Budgets []gen.Budget    `json:"budgets"`
}

func (a *app) usageCommand() *cobra.Command {
	var query cli.UsageQuery
	cmd := &cobra.Command{
		Use:   "usage",
		Short: "Show tokens, estimated cost and budgets",
		Long: "Sums the runs that ended in a range of UTC days, the last 30 without --from and --to: one row per day, or with --by one row per group over the whole range, the most tokens first. " +
			"The cost is an estimate at list price. windkraft estimates it when the agent reports none. It is incomplete when requests have no cost.\n" +
			"Below it are the budgets of the accounts with what they spent. They are always those of today and this month for all accounts: the range and the filters do not apply to them.\n" +
			"-o json prints {\"usage\": …, \"budgets\": […]} as the API answers both, with the rows by day also with --by.",
		Example: "  windkraft usage\n  windkraft usage --from 2026-12-01 --to 2026-12-07 --by model\n  windkraft usage --by task --project shop-api -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if query.By != "" && !slices.Contains(cli.UsageGroups(), query.By) {
				return usagef("--by is one of %s, not %q", strings.Join(cli.UsageGroups(), ", "), query.By)
			}
			for _, f := range []struct{ name, day string }{{"from", query.From}, {"to", query.To}} {
				if _, err := time.Parse(time.DateOnly, f.day); f.day != "" && err != nil {
					return usagef("--%s is a day as YYYY-MM-DD, not %q", f.name, f.day)
				}
			}
			return a.usage(cmd.Context(), query)
		},
	}
	f := cmd.Flags()
	f.StringVar(&query.From, "from", "", "the first day, UTC, as YYYY-MM-DD (default 29 days before --to)")
	f.StringVar(&query.To, "to", "", "the last day, UTC, as YYYY-MM-DD, inclusive (default today)")
	f.StringVar(&query.By, "by", "", "one row per "+strings.Join(cli.UsageGroups(), ", ")+" instead of per day")
	f.StringVar(&query.Project, "project", "", "only the runs of this project, by ID or name")
	f.StringVar(&query.Account, "account", "", "only the runs of this provider account")
	cmd.AddCommand(a.usageSeriesCommand())
	return cmd
}

func (a *app) usageSeriesCommand() *cobra.Command {
	var query cli.UsageSeriesQuery
	cmd := &cobra.Command{
		Use:   "series",
		Short: "Show tokens and estimated cost over time",
		Long: "Sums the runs that ended in a range of time in buckets, one row per bucket, or with --by one row per bucket and group. Without --to the range ends at the next full hour, without --from it starts 24 hours before --to. --to is exclusive.\n" +
			"Times are UTC. The buckets start at --from. A bucket without a run has no row, unless a pull request was merged in it. The range is from a minute to 31 days, with at most 1000 buckets.\n" +
			"The cost is an estimate at list price. windkraft estimates it when the agent reports none. It is incomplete when requests have no cost. -o json prints what the API returns.",
		Example: "  windkraft usage series\n  windkraft usage series --by model\n  windkraft usage series --from 2026-12-01T00:00:00Z --to 2026-12-08T00:00:00Z --bucket 1d -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if query.By != "" && !slices.Contains(cli.UsageGroups(), query.By) {
				return usagef("--by is one of %s, not %q", strings.Join(cli.UsageGroups(), ", "), query.By)
			}
			if query.Bucket != "" && !slices.Contains(cli.UsageBuckets(), query.Bucket) {
				return usagef("--bucket is one of %s, not %q", strings.Join(cli.UsageBuckets(), ", "), query.Bucket)
			}
			for _, f := range []struct{ name, value string }{{"from", query.From}, {"to", query.To}} {
				if _, err := time.Parse(time.RFC3339, f.value); f.value != "" && err != nil {
					return usagef("--%s is a time as RFC 3339, for example 2026-12-01T00:00:00Z, not %q", f.name, f.value)
				}
			}
			return a.usageSeries(cmd.Context(), query)
		},
	}
	f := cmd.Flags()
	f.StringVar(&query.From, "from", "", "the start of the range, as RFC 3339 (default 24 hours before --to)")
	f.StringVar(&query.To, "to", "", "the end of the range, exclusive, as RFC 3339 (default the next full hour)")
	f.StringVar(&query.Bucket, "bucket", "", "the size of a bucket: "+strings.Join(cli.UsageBuckets(), ", ")+" (default 1h)")
	f.StringVar(&query.By, "by", "", "one row per bucket and "+strings.Join(cli.UsageGroups(), ", "))
	f.StringVar(&query.Project, "project", "", "only the runs of this project, by ID or name")
	f.StringVar(&query.Account, "account", "", "only the runs of this provider account")
	return cmd
}

func (a *app) usageSeries(ctx context.Context, query cli.UsageSeriesQuery) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	series, err := c.UsageSeries(ctx, query, time.Now())
	if err != nil {
		return err
	}
	if a.output == "json" {
		return a.json(series)
	}
	_, _ = fmt.Fprintf(a.stdout, "Usage from %s to %s in buckets of %s (UTC)\n", bucketTime(series.From), bucketTime(series.To), series.Bucket)
	w := a.table()
	// The column of the group is there only with --by.
	row := func(start, group, numbers string) {
		if query.By != "" {
			start += "\t" + group
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\n", start, numbers)
	}
	row("START", strings.ToUpper(query.By), usageHead)
	for _, p := range series.Points {
		name := "-"
		if p.Label != nil && *p.Label != "" {
			name = oneLine(*p.Label)
		}
		row(bucketTime(p.Start), name, usageColumns(cli.PointSums(p)))
	}
	row("TOTAL", "", usageColumns(series.Totals))
	if err := w.Flush(); err != nil {
		return err
	}
	a.mergedPullRequests(series.MergedPullRequests)
	a.mergedChanges(series.MergedChanges, series.MergedPullRequests)
	a.costNotes(series.Totals)
	return nil
}

// usageHead names the columns that usageColumns writes.
const usageHead = "RUNS\tRUN TIME\tINPUT\tOUTPUT\tCACHE READ\tCACHE WRITE\tCOST USD"

func usageColumns(s gen.UsageSums) string {
	return fmt.Sprintf("%d\t%s\t%d\t%d\t%d\t%d\t%.2f", s.Runs, seconds(s.RunSeconds),
		s.InputTokens, s.OutputTokens, s.CacheReadTokens, s.CacheCreationTokens, s.CostUsd)
}

func (a *app) mergedPullRequests(n int64) {
	_, _ = fmt.Fprintf(a.stdout, "\nMerged pull requests: %d\n", n)
}

// mergedChanges prints the changed lines of the merged tasks and their tokens per line.
func (a *app) mergedChanges(c gen.UsageMergedChanges, merged int64) {
	if c.Tasks == 0 {
		if merged > 0 {
			_, _ = fmt.Fprintln(a.stdout, "No merge in the range has line counts.")
		}
		return
	}
	_, _ = fmt.Fprintf(a.stdout, "Merged tasks with line counts: %d, %d lines added, %d removed, %d tokens\n", c.Tasks, c.LinesAdded, c.LinesRemoved, c.Tokens)
	if lines := c.LinesAdded + c.LinesRemoved; lines > 0 {
		_, _ = fmt.Fprintf(a.stdout, "Tokens per changed line: %d (generated files included, work without a merge is not in it)\n", c.Tokens/lines)
	}
}

// costNotes says how far the cost below a usage table can be trusted.
func (a *app) costNotes(t gen.UsageSums) {
	_, _ = fmt.Fprintln(a.stdout, "The cost is an estimate at list price.")
	if t.CostedRequests < t.Requests {
		_, _ = fmt.Fprintf(a.stdout, "The cost is incomplete: %d of %d requests have no cost.\n", t.Requests-t.CostedRequests, t.Requests)
	}
	if t.EstimatedRequests > 0 {
		_, _ = fmt.Fprintf(a.stdout, "windkraft estimated the cost of %d of %d requests, because the agent reported none.\n", t.EstimatedRequests, t.Requests)
	}
}

func (a *app) usage(ctx context.Context, query cli.UsageQuery) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	report, err := c.Usage(ctx, query)
	if err != nil {
		return err
	}
	budgets, err := c.Budgets(ctx)
	if err != nil {
		return err
	}
	if a.output == "json" {
		return a.json(usageOutput{Usage: report, Budgets: budgets})
	}

	_, _ = fmt.Fprintf(a.stdout, "Usage from %s to %s (UTC days)\n", report.From, report.To)
	head := "DAY"
	if query.By != "" {
		head = strings.ToUpper(query.By)
	}
	w := a.table()
	_, _ = fmt.Fprintf(w, "%s\t%s\n", head, usageHead)
	line := func(name string, s gen.UsageSums) {
		_, _ = fmt.Fprintf(w, "%s\t%s\n", name, usageColumns(s))
	}
	if query.By == "" {
		for _, r := range report.Rows {
			line(r.Day.String(), gen.UsageSums{
				Runs: r.Runs, RunSeconds: r.RunSeconds, InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
				CacheReadTokens: r.CacheReadTokens, CacheCreationTokens: r.CacheCreationTokens, CostUsd: r.CostUsd,
				Requests: r.Requests, CostedRequests: r.CostedRequests, EstimatedRequests: r.EstimatedRequests,
			})
		}
	} else {
		for _, g := range cli.UsageByGroup(report) {
			name := oneLine(g.Label)
			if name == "" {
				name = "-"
			}
			line(name, g.Sums)
		}
	}
	line("TOTAL", report.Totals)
	if err := w.Flush(); err != nil {
		return err
	}
	a.mergedPullRequests(report.MergedPullRequests)
	a.mergedChanges(report.MergedChanges, report.MergedPullRequests)
	a.costNotes(report.Totals)
	return a.budgets(budgets)
}

func (a *app) budgets(budgets []gen.Budget) error {
	_, _ = fmt.Fprintln(a.stdout, "\nBudgets")
	if len(budgets) == 0 {
		_, _ = fmt.Fprintln(a.stdout, "No budgets.")
		return nil
	}
	amount := func(v *float64) string {
		if v == nil {
			return "-"
		}
		return fmt.Sprintf("%.2f", *v)
	}
	w := a.table()
	_, _ = fmt.Fprintln(w, "ACCOUNT\tTODAY USD\tDAILY USD\tMONTH USD\tMONTHLY USD\tSTOPPED")
	for _, b := range budgets {
		stopped := "no"
		if b.Exceeded {
			stopped = "yes"
		}
		_, _ = fmt.Fprintf(w, "%s\t%.2f\t%s\t%.2f\t%s\t%s\n", oneLine(b.Account), b.SpentTodayUsd, amount(b.DailyUsd), b.SpentUsd, amount(b.MonthlyUsd), stopped)
	}
	return w.Flush()
}
