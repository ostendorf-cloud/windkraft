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
			"The cost is an estimate at list price. It is incomplete when requests report no price.\n" +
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
	return cmd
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
	_, _ = fmt.Fprintf(w, "%s\tRUNS\tRUN TIME\tINPUT\tOUTPUT\tCACHE READ\tCACHE WRITE\tCOST USD\n", head)
	line := func(name string, s gen.UsageSums) {
		_, _ = fmt.Fprintf(w, "%s\t%d\t%s\t%d\t%d\t%d\t%d\t%.2f\n", name, s.Runs, seconds(s.RunSeconds),
			s.InputTokens, s.OutputTokens, s.CacheReadTokens, s.CacheCreationTokens, s.CostUsd)
	}
	if query.By == "" {
		for _, r := range report.Rows {
			line(r.Day.String(), gen.UsageSums{
				Runs: r.Runs, RunSeconds: r.RunSeconds, InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
				CacheReadTokens: r.CacheReadTokens, CacheCreationTokens: r.CacheCreationTokens, CostUsd: r.CostUsd,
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
	_, _ = fmt.Fprintf(a.stdout, "\nMerged pull requests: %d\n", report.MergedPullRequests)
	_, _ = fmt.Fprintln(a.stdout, "The cost is an estimate at list price.")
	if t := report.Totals; t.CostedRequests < t.Requests {
		_, _ = fmt.Fprintf(a.stdout, "The cost is incomplete: %d of %d requests report no price.\n", t.Requests-t.CostedRequests, t.Requests)
	}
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
