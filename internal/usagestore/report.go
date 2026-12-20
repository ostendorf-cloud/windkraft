// SPDX-License-Identifier: Elastic-2.0

package usagestore

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// invalidError is an ErrInvalid with a message for the caller.
type invalidError struct{ msg string }

func (e *invalidError) Error() string { return e.msg }
func (e *invalidError) Unwrap() error { return ErrInvalid }

func invalid(format string, args ...any) error {
	return &invalidError{msg: fmt.Sprintf(format, args...)}
}

// MaxReportDays is the longest range a report covers.
const MaxReportDays = 366

// Group is the dimension a report splits each day by.
type Group string

// The dimensions of a report. GroupNone gives one row per day.
const (
	GroupNone    Group = ""
	GroupProject Group = "project"
	GroupAccount Group = "account"
	GroupModel   Group = "model"
)

// Sums are the sums of the runs of one row. The cost is a list price estimate
// and incomplete when CostedRequests is less than Requests.
type Sums struct {
	Runs                int64
	Requests            int64
	CostedRequests      int64
	InputTokens         int64
	OutputTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	CostMicros          int64
}

func (s *Sums) add(o Sums) {
	s.Runs += o.Runs
	s.Requests += o.Requests
	s.CostedRequests += o.CostedRequests
	s.InputTokens += o.InputTokens
	s.OutputTokens += o.OutputTokens
	s.CacheReadTokens += o.CacheReadTokens
	s.CacheCreationTokens += o.CacheCreationTokens
	s.CostMicros += o.CostMicros
}

// Row is the usage of one UTC day, and of one key when the report is grouped.
type Row struct {
	// Day is midnight UTC.
	Day time.Time
	// Key is the project id, the account or the model, empty without a group.
	Key string
	// Label is the name of the project, otherwise the same as Key.
	Label string
	Sums
}

// Report is the usage of the runs that ended in a range.
type Report struct {
	From, To time.Time
	Group    Group
	Rows     []Row
	Totals   Sums
}

// Report sums the usage of the runs that ended in [from, to) by UTC day, alone
// or with one more dimension. It reads the sums at the runs, so it works after
// the requests expired. The dimension model is the model the session started
// with. A range that is empty or longer than MaxReportDays and an unknown group
// give ErrInvalid.
func (s *Store) Report(ctx context.Context, from, to time.Time, group Group) (Report, error) {
	switch group {
	case GroupNone, GroupProject, GroupAccount, GroupModel:
	default:
		return Report{}, invalid("unknown group %q", group)
	}
	from, to = from.UTC(), to.UTC()
	if !from.Before(to) {
		return Report{}, invalid("from is not before to")
	}
	if to.Sub(from) > MaxReportDays*24*time.Hour {
		return Report{}, invalid("the range is longer than %d days", MaxReportDays)
	}
	rows, err := s.q.UsageReport(ctx, sqlcgen.UsageReportParams{GroupBy: string(group), RangeStart: from, RangeEnd: to})
	if err != nil {
		return Report{}, fmt.Errorf("sum the usage: %w", err)
	}
	out := Report{From: from, To: to, Group: group, Rows: make([]Row, 0, len(rows))}
	for _, r := range rows {
		row := Row{
			Day: r.Day.Time.UTC(), Key: r.Key, Label: r.Label,
			Sums: Sums{
				Runs: r.Runs, Requests: r.Requests, CostedRequests: r.CostedRequests,
				InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
				CacheReadTokens: r.CacheReadTokens, CacheCreationTokens: r.CacheCreationTokens,
				CostMicros: r.CostMicros,
			},
		}
		out.Rows = append(out.Rows, row)
		out.Totals.add(row.Sums)
	}
	return out, nil
}

// accountPattern is the form of an account name, the same as the check at runners.
var accountPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// maxAccountLen is the longest account name.
const maxAccountLen = 60

// Budget is the monthly budget of an account in millionths of a US dollar.
type Budget struct {
	Account       string
	MonthlyMicros int64
	// SpentMicros is the estimated cost of the runs that ended in the current
	// UTC month. Budgets sets it, ReplaceBudgets ignores it.
	SpentMicros int64
}

// Exceeded says the account spent its whole budget.
func (b Budget) Exceeded() bool { return b.SpentMicros >= b.MonthlyMicros }

// MonthStart returns the first instant of the UTC month of a time.
func MonthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// NextMonthStart returns the first instant of the UTC month after the one of a time.
func NextMonthStart(t time.Time) time.Time { return MonthStart(t).AddDate(0, 1, 0) }

// Budgets returns the budgets with what each account spent in the UTC month of
// now, sorted by account.
func (s *Store) Budgets(ctx context.Context, now time.Time) ([]Budget, error) {
	rows, err := s.q.ListAccountBudgets(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the budgets: %w", err)
	}
	spent, err := s.spent(ctx, now)
	if err != nil {
		return nil, err
	}
	out := make([]Budget, 0, len(rows))
	for _, r := range rows {
		out = append(out, Budget{Account: r.Account, MonthlyMicros: r.MonthlyCostMicros, SpentMicros: spent[r.Account]})
	}
	return out, nil
}

func (s *Store) spent(ctx context.Context, now time.Time) (map[string]int64, error) {
	rows, err := s.q.AccountCostSince(ctx, MonthStart(now))
	if err != nil {
		return nil, fmt.Errorf("sum the cost of the month: %w", err)
	}
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[r.Account] = r.CostMicros
	}
	return out, nil
}

// ReplaceBudgets replaces the budgets by a list. An invalid account, a value
// that is not positive or an account twice gives ErrInvalid and changes nothing.
func (s *Store) ReplaceBudgets(ctx context.Context, budgets []Budget) error {
	seen := make(map[string]bool, len(budgets))
	type entry struct {
		Account string `json:"account"`
		Micros  int64  `json:"monthly_cost_micros"`
	}
	entries := make([]entry, 0, len(budgets))
	for _, b := range budgets {
		if !accountPattern.MatchString(b.Account) || len(b.Account) > maxAccountLen {
			return invalid("the account %q is not valid", b.Account)
		}
		if b.MonthlyMicros <= 0 {
			return invalid("the budget of %q is not positive", b.Account)
		}
		if seen[b.Account] {
			return invalid("the account %q is twice in the list", b.Account)
		}
		seen[b.Account] = true
		entries = append(entries, entry{b.Account, b.MonthlyMicros})
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return fmt.Errorf("encode the budgets: %w", err)
	}
	return db.InTx(ctx, s.pool, func(q *sqlcgen.Queries) error {
		if err := q.DeleteAccountBudgets(ctx); err != nil {
			return fmt.Errorf("delete the budgets: %w", err)
		}
		if _, err := q.InsertAccountBudgets(ctx, data); err != nil {
			return fmt.Errorf("store the budgets: %w", err)
		}
		return nil
	})
}

// OverBudget returns the accounts that spent their whole budget in the UTC
// month of now. Accounts without a budget are not in the map.
func (s *Store) OverBudget(ctx context.Context, now time.Time) (map[string]bool, error) {
	budgets, err := s.Budgets(ctx, now)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, b := range budgets {
		if b.Exceeded() {
			out[b.Account] = true
		}
	}
	return out, nil
}
