// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// usageOutput is the JSON output of usage: both answers as the API gives them.
type usageOutput struct {
	Summary *gen.UsageSummary `json:"summary,omitempty"`
	Usage   gen.UsageReport   `json:"usage"`
	Budgets []gen.Budget      `json:"budgets"`
}

func (a *app) usageCommand() *cobra.Command {
	var query cli.UsageQuery
	cmd := &cobra.Command{
		Use:   "usage",
		Short: "Show tokens, estimated cost and budgets",
		Long: "Sums the runs that ended in a range of UTC days and the requests of the sessions outside Windkraft of those days, which --sessions narrows, the last 30 without --from and --to: one row per day, or with --by one row per group over the whole range, the most tokens first. " +
			"The cost is an estimate at list price. Windkraft estimates it when the agent reports none. It is incomplete when requests have no cost.\n" +
			"CACHED is the share of the input that came from the cache: cache read / (input + cache read + cache write). Below the table are that share with the one of the period of the same length before, what the cache saved (an estimate, negative when writing to it cost more), the cost by kind of token, tokens and cost per run and per merged pull request, and the cost of failed or repeated runs. With --by the period before, the averages and the failed or repeated runs are left out, because they are of the whole range only.\n" +
			"Below it are the budgets of the accounts with what they spent. They are always those of today and this month for all accounts: the range and the filters do not apply to them.\n" +
			"-o json includes usage, budgets and the run summary. With --by the report still contains daily rows.",
		Example: "  windkraft usage\n  windkraft usage --from 2026-12-01 --to 2026-12-07 --by model\n  windkraft usage --by task --project shop-api -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if query.By != "" && !slices.Contains(cli.UsageGroups(), query.By) {
				return usagef("--by is one of %s, not %q", strings.Join(cli.UsageGroups(), ", "), query.By)
			}
			if query.Sessions != "" && !slices.Contains(cli.UsageSessions(), query.Sessions) {
				return usagef("--sessions is one of %s, not %q", strings.Join(cli.UsageSessions(), ", "), query.Sessions)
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
	f.StringVar(&query.Step, "step", "", "Step key for the summary")
	f.StringVar(&query.Provider, "provider", "", "Account/agent type for the summary")
	f.StringVar(&query.Workflow, "workflow", "", "Pinned workflow ID for the summary")
	f.StringVar(&query.From, "from", "", "the first day, UTC, as YYYY-MM-DD (default 29 days before --to)")
	f.StringVar(&query.To, "to", "", "the last day, UTC, as YYYY-MM-DD, inclusive (default today)")
	f.StringVar(&query.By, "by", "", "one row per "+strings.Join(cli.UsageGroups(), ", ")+" instead of per day")
	f.StringVar(&query.Project, "project", "", "only the runs of this project, by ID or name")
	f.StringVar(&query.Account, "account", "", "only the runs of this provider account")
	f.StringVar(&query.Sessions, "sessions", "", "whose usage counts: "+strings.Join(cli.UsageSessions(), ", ")+" (default all)")
	cmd.AddCommand(a.usageSeriesCommand(), a.usageExternalCommand())
	return cmd
}

func (a *app) usageSeriesCommand() *cobra.Command {
	var query cli.UsageSeriesQuery
	cmd := &cobra.Command{
		Use:   "series",
		Short: "Show tokens and estimated cost over time",
		Long: "Sums the runs that ended in a range of time and the requests of the sessions outside Windkraft, which --sessions narrows, in buckets, one row per bucket, or with --by one row per bucket and group. Without --to the range ends at the next full hour, without --from it starts 24 hours before --to. --to is exclusive.\n" +
			"Times are UTC. The buckets start at --from. A bucket without a run has no row, unless a pull request was merged in it. The range is from a minute to 31 days, with at most 1000 buckets.\n" +
			"The cost is an estimate at list price. Windkraft estimates it when the agent reports none. It is incomplete when requests have no cost. -o json prints what the API returns.",
		Example: "  windkraft usage series\n  windkraft usage series --by model\n  windkraft usage series --from 2026-12-01T00:00:00Z --to 2026-12-08T00:00:00Z --bucket 1d -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if query.By != "" && !slices.Contains(cli.UsageGroups(), query.By) {
				return usagef("--by is one of %s, not %q", strings.Join(cli.UsageGroups(), ", "), query.By)
			}
			if query.Sessions != "" && !slices.Contains(cli.UsageSessions(), query.Sessions) {
				return usagef("--sessions is one of %s, not %q", strings.Join(cli.UsageSessions(), ", "), query.Sessions)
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
	f.StringVar(&query.Step, "step", "", "Step key for the summary")
	f.StringVar(&query.Provider, "provider", "", "Account/agent type for the summary")
	f.StringVar(&query.Workflow, "workflow", "", "Pinned workflow ID for the summary")
	f.StringVar(&query.From, "from", "", "the start of the range, as RFC 3339 (default 24 hours before --to)")
	f.StringVar(&query.To, "to", "", "the end of the range, exclusive, as RFC 3339 (default the next full hour)")
	f.StringVar(&query.Bucket, "bucket", "", "the size of a bucket: "+strings.Join(cli.UsageBuckets(), ", ")+" (default 1h)")
	f.StringVar(&query.By, "by", "", "one row per bucket and "+strings.Join(cli.UsageGroups(), ", "))
	f.StringVar(&query.Project, "project", "", "only the runs of this project, by ID or name")
	f.StringVar(&query.Account, "account", "", "only the runs of this provider account")
	f.StringVar(&query.Sessions, "sessions", "", "whose usage counts: "+strings.Join(cli.UsageSessions(), ", ")+" (default all)")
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
	summary, err := c.UsageSummary(ctx, series.From, series.To, query.Project, query.Account, query.Sessions, query.SummaryFilters)
	if err != nil {
		return err
	}
	if a.output != "json" {
		a.printAttribution(summary)
	}
	if a.output == "json" {
		return a.json(struct {
			gen.UsageSeries
			Summary *gen.UsageSummary `json:"summary,omitempty"`
		}{series, summary})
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
	numbers := rangeNumbers{totals: series.Totals, averages: series.Averages, failed: series.FailedOrRepeated}
	if series.Previous != nil {
		numbers.previous = &series.Previous.Totals
	}
	a.cacheNotes(numbers)
	return nil
}

// usageHead names the columns that usageColumns writes.
const usageHead = "RUNS\tRUN TIME\tINPUT\tOUTPUT\tCACHE READ\tCACHE WRITE\tCACHED\tCOST USD"

func usageColumns(s gen.UsageSums) string {
	cached := "-"
	if s.CacheShare != nil {
		cached = shareText(*s.CacheShare)
	}
	return fmt.Sprintf("%d\t%s\t%d\t%d\t%d\t%d\t%s\t%.2f", s.Runs, seconds(s.RunSeconds),
		s.InputTokens, s.OutputTokens, s.CacheReadTokens, s.CacheCreationTokens, cached, s.CostUsd)
}

// shareText writes a share of 0 to 1 in percent.
func shareText(share float64) string { return fmt.Sprintf("%.1f%%", share*100) }

// changeText writes the change of a share in percentage points. One that rounds
// to zero has no sign.
func changeText(change float64) string {
	points := math.Round(change*1000) / 10
	if points == 0 {
		return "unchanged"
	}
	return fmt.Sprintf("%+.1f percentage points", points)
}

// savingText writes what the cache saved or cost. Less than half a cent has four
// digits, so it does not read as nothing.
func savingText(usd float64) string {
	if usd > 0 && usd < 0.005 {
		return fmt.Sprintf("$%.4f", usd)
	}
	return fmt.Sprintf("$%.2f", usd)
}

// rangeNumbers are what the answers have beside the rows: previous, averages and
// failed are nil with --by.
type rangeNumbers struct {
	totals   gen.UsageSums
	previous *gen.UsageSums
	averages *gen.UsageAverages
	failed   *gen.UsageFailedRuns
}

// cacheNotes writes the lines about the cache, the cost by kind and the
// averages below a usage table.
func (a *app) cacheNotes(n rangeNumbers) {
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(a.stdout, format+"\n", args...) }
	t := n.totals
	if t.CacheShare == nil {
		line("From the cache: unknown, no input tokens.")
	} else {
		change := ""
		// Without a share before there is no change, and no zero either.
		if n.previous != nil && n.previous.CacheShare != nil {
			before := *n.previous.CacheShare
			change = fmt.Sprintf(", period before %s (%s)", shareText(before), changeText(*t.CacheShare-before))
		}
		line("From the cache: %s of the input%s.", shareText(*t.CacheShare), change)
	}
	switch saved := t.CacheSavedUsd; {
	case saved == nil:
		line("Saved by the cache: unknown, no request has a cost by kind.")
	case *saved < 0:
		line("The cache cost %s more than it saved (an estimate).", savingText(-*saved))
	default:
		line("Saved by the cache: %s (an estimate).", savingText(*saved))
	}
	if t.CacheSavedUsd != nil && t.SplitRequests < t.Requests {
		line("%d of %d requests are not in the saving and the cost by kind.", t.Requests-t.SplitRequests, t.Requests)
	}
	if k := t.CostByKind; k != nil {
		parts := []string{}
		for _, p := range []struct {
			name string
			part gen.UsageCostPart
		}{{"input", k.Input}, {"output", k.Output}, {"cache read", k.CacheRead}, {"cache write", k.CacheWrite}, {"not split", k.NotSplit}} {
			if p.name == "not split" && p.part.CostUsd <= 0 {
				continue
			}
			share := ""
			if p.part.Share != nil {
				share = " (" + shareText(*p.part.Share) + ")"
			}
			parts = append(parts, fmt.Sprintf("%s $%.2f%s", p.name, p.part.CostUsd, share))
		}
		line("Cost by kind: %s.", strings.Join(parts, ", "))
	}
	if v := n.averages; v != nil {
		if v.TokensPerRun != nil && v.CostUsdPerRun != nil {
			line("Per run: %.0f tokens, $%.2f.", *v.TokensPerRun, *v.CostUsdPerRun)
		}
		if v.TokensPerMergedPullRequest != nil && v.CostUsdPerMergedPullRequest != nil {
			line("Period usage per merged pull request: %.0f tokens, $%.2f.", *v.TokensPerMergedPullRequest, *v.CostUsdPerMergedPullRequest)
		}
	}
	if f := n.failed; f != nil {
		share := ""
		if f.CostShare != nil {
			share = " (" + shareText(*f.CostShare) + " of the cost)"
		}
		line("Failed or repeated runs: %d, $%.2f%s.", f.Runs, f.CostUsd, share)
	}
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
		_, _ = fmt.Fprintf(a.stdout, "Windkraft estimated the cost of %d of %d requests, because the agent reported none.\n", t.EstimatedRequests, t.Requests)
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
	summary, err := c.UsageSummary(ctx, report.From.Time, report.To.AddDate(0, 0, 1), query.Project, query.Account, query.Sessions, query.SummaryFilters)
	if err != nil {
		return err
	}
	if a.output != "json" {
		a.printAttribution(summary)
	}
	if a.output == "json" {
		return a.json(usageOutput{Summary: summary, Usage: report, Budgets: budgets})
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
			line(r.Day.String(), cli.RowSums(r))
		}
	} else {
		for _, g := range report.Groups {
			name := oneLine(g.Label)
			if name == "" {
				name = "-"
			}
			line(name, cli.GroupSums(g))
		}
	}
	line("TOTAL", report.Totals)
	if err := w.Flush(); err != nil {
		return err
	}
	a.mergedPullRequests(report.MergedPullRequests)
	a.mergedChanges(report.MergedChanges, report.MergedPullRequests)
	a.costNotes(report.Totals)
	numbers := rangeNumbers{totals: report.Totals, averages: report.Averages, failed: report.FailedOrRepeated}
	if report.Previous != nil {
		numbers.previous = &report.Previous.Totals
	}
	a.cacheNotes(numbers)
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

func (a *app) printAttribution(s *gen.UsageSummary) {
	if s == nil {
		return
	}
	for _, item := range []struct {
		name  string
		usage gen.OutcomeUsage
	}{{"completed task", s.Tasks}, {"merged pull request", s.Merges}} {
		c := item.usage.Current
		value := "unknown"
		if c.Average != nil {
			value = fmt.Sprintf("%.0f tokens", *c.Average)
		}
		_, _ = fmt.Fprintf(a.stdout, "Through each %s: %s (%d of %d measured).\n", item.name, value, c.Measured, c.Eligible)
		if c.Measured > 0 {
			_, _ = fmt.Fprintf(a.stdout, "  Totals: %d fresh input, %d cache read, %d cache write, %d output.\n", c.Input, c.CacheRead, c.CacheWrite, c.Output)
		}
		if change := item.usage.ChangePercent; change != nil {
			_, _ = fmt.Fprintf(a.stdout, "  Change from previous period: %+.1f%%.\n", *change)
		}
	}
	if s.Unidentified > 0 {
		_, _ = fmt.Fprintf(a.stdout, "Merge checks without a known pull request: %d.\n", s.Unidentified)
	}
	for _, g := range s.Reading {
		if g.Commands > 0 && g.Measured == 0 {
			_, _ = fmt.Fprintf(a.stdout, "%s: output unknown in %d runs (0 of %d commands measured).\n", oneLine(g.Group), g.Runs, g.Commands)
			continue
		}
		_, _ = fmt.Fprintf(a.stdout, "%s: %d bytes in %d runs (%d partial).\n", oneLine(g.Group), g.Bytes, g.Runs, g.Partial)
		if g.Commands > 0 {
			_, _ = fmt.Fprintf(a.stdout, "  %d of %d commands measured, largest output %d bytes.\n", g.Measured, g.Commands, g.Largest)
		}
	}
	for _, i := range s.Inventory {
		if i.Name != "" {
			_, _ = fmt.Fprintf(a.stdout, "%s %s %s in %d runs.\n", oneLine(i.Kind), oneLine(i.Name), oneLine(i.Status), i.Runs)
		}
	}
	for _, l := range s.Largest {
		_, _ = fmt.Fprintf(a.stdout, "Run %s, %s: %d bytes.\n", l.RunId, oneLine(l.Group), l.Bytes)
	}
	for _, n := range s.Notices {
		_, _ = fmt.Fprintf(a.stdout, "%s to %s UTC, %s %s %s %s: %.2f across %d observations.\n", n.From.Format(time.DateOnly), n.To.Format(time.DateOnly), oneLine(n.Provider), oneLine(n.Step), oneLine(n.Cause), oneLine(n.Name), n.Current, n.Samples)
		if n.Previous != nil {
			_, _ = fmt.Fprintf(a.stdout, "  Previous week: %.2f across %d observations.\n", *n.Previous, n.PreviousSamples)
		}
	}
}
