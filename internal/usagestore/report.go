// SPDX-License-Identifier: Elastic-2.0

package usagestore

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/provider"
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
	// GroupTask splits by task, GroupStep by the step key of the session and
	// GroupProvider by account and agent type of the run.
	GroupTask     Group = "task"
	GroupStep     Group = "step"
	GroupProvider Group = "provider"
	// GroupAgentType splits by the agent program of the session.
	GroupAgentType Group = "agent_type"
)

func (g Group) valid() bool {
	switch g {
	case GroupNone, GroupProject, GroupAccount, GroupModel, GroupTask, GroupStep, GroupProvider, GroupAgentType:
		return true
	}
	return false
}

// Sums are the sums of the runs of one row. The cost is a list price estimate
// and incomplete when CostedRequests is less than Requests. EstimatedRequests
// of the costed requests have a cost that windkraft estimated.
type Sums struct {
	Runs                int64
	Requests            int64
	CostedRequests      int64
	EstimatedRequests   int64
	InputTokens         int64
	OutputTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	CostMicros          int64
	// SplitRequests are the requests whose cost is split by kind of token. The
	// five amounts after it are those of these requests.
	SplitRequests        int64
	InputCostMicros      int64
	OutputCostMicros     int64
	CacheReadCostMicros  int64
	CacheWriteCostMicros int64
	CacheSavedMicros     int64
	// RunSeconds is the time between start and end of the runs that started.
	RunSeconds float64
}

func (s *Sums) add(o Sums) {
	s.Runs += o.Runs
	s.Requests += o.Requests
	s.CostedRequests += o.CostedRequests
	s.EstimatedRequests += o.EstimatedRequests
	s.InputTokens += o.InputTokens
	s.OutputTokens += o.OutputTokens
	s.CacheReadTokens += o.CacheReadTokens
	s.CacheCreationTokens += o.CacheCreationTokens
	s.CostMicros += o.CostMicros
	s.SplitRequests += o.SplitRequests
	s.InputCostMicros += o.InputCostMicros
	s.OutputCostMicros += o.OutputCostMicros
	s.CacheReadCostMicros += o.CacheReadCostMicros
	s.CacheWriteCostMicros += o.CacheWriteCostMicros
	s.CacheSavedMicros += o.CacheSavedMicros
	s.RunSeconds += o.RunSeconds
}

// CacheShare is the share of the input that came from the cache, 0 to 1. ok is
// false without a token of input.
func (s Sums) CacheShare() (share float64, ok bool) {
	return CacheShare(s.InputTokens, s.CacheReadTokens, s.CacheCreationTokens)
}

// CacheShare is the tokens read from the cache / (input + read + written).
// Output is not in it. ok is false without such tokens.
func CacheShare(input, cacheRead, cacheWrite int64) (share float64, ok bool) {
	all := float64(input) + float64(cacheRead) + float64(cacheWrite)
	if all <= 0 {
		return 0, false
	}
	return float64(cacheRead) / all, true
}

// HasSplit reports whether the cost of a request of the sums is split.
func (s Sums) HasSplit() bool { return s.SplitRequests > 0 }

// GroupSums are the sums of one key over the whole range of a report.
type GroupSums struct {
	Key, Label, Family string
	// Merged and Changes are as at Row, added up over the range.
	Merged  *int64
	Changes *Changes
	Sums
}

// tokens are all tokens of the sums, of every kind.
func (s Sums) tokens() int64 {
	return s.InputTokens + s.OutputTokens + s.CacheReadTokens + s.CacheCreationTokens
}

// groupsOf adds the sums of each key up over rows in the order of time, most
// tokens first, then by key. The newest label of a key counts.
func groupsOf(rows []GroupSums) []GroupSums {
	out := []GroupSums{}
	at := map[string]int{}
	for _, r := range rows {
		i, ok := at[r.Key]
		if !ok {
			i = len(out)
			at[r.Key] = i
			out = append(out, GroupSums{Key: r.Key})
		}
		g := &out[i]
		g.Label = r.Label
		g.Family = cmp.Or(r.Family, g.Family)
		if r.Merged != nil {
			n := *r.Merged
			if g.Merged != nil {
				n += *g.Merged
			}
			g.Merged = &n
		}
		if r.Changes != nil {
			if g.Changes == nil {
				g.Changes = new(Changes)
			}
			g.Changes.add(*r.Changes)
		}
		g.add(r.Sums)
	}
	slices.SortFunc(out, func(a, b GroupSums) int {
		return cmp.Or(cmp.Compare(b.tokens(), a.tokens()), cmp.Compare(a.Key, b.Key))
	})
	return out
}

// Row is the usage of one UTC day, and of one key when the report is grouped.
type Row struct {
	// Day is midnight UTC.
	Day time.Time
	// Key is the project id, the account, the model, the task id, the step key
	// or the provider, empty without a group.
	Key string
	// Label is the name of the project, "#number title" of a task, the name of
	// a step, otherwise the same as Key.
	Label string
	// Family is the model family of the row, empty when it has none: see
	// familyOf.
	Family string
	// Merged counts the tasks whose pull request was merged. It is set without
	// a group and for the group project, nil for the other groups.
	Merged *int64
	// Changes are the changed lines of the merged tasks, set as Merged.
	Changes *Changes
	Sums
}

// Changes are the merged tasks whose changed lines are known, their lines and
// the tokens of all their runs. Tasks 0 means there is nothing to divide.
type Changes struct {
	Tasks        int64
	LinesAdded   int64
	LinesRemoved int64
	Tokens       int64
}

func (c *Changes) add(o Changes) {
	c.Tasks += o.Tasks
	c.LinesAdded += o.LinesAdded
	c.LinesRemoved += o.LinesRemoved
	c.Tokens += o.Tokens
}

// Filter narrows the runs of a report. A nil field does not narrow.
type Filter struct {
	ProjectID *uuid.UUID
	Account   *string
	// Sessions says whose usage counts. Its zero value is the runs alone.
	Sessions Sessions
}

// familyOf gives the family of a row of a group. The groups account and
// provider carry the family of the account, which the query reads.
func familyOf(group Group, key, accountFamily string) string {
	switch group {
	case GroupModel:
		family, _ := provider.FamilyOfModel(key)
		return family
	case GroupAccount, GroupProvider:
		return accountFamily
	case GroupAgentType:
		if key == "opencode" {
			return ""
		}
		if family := provider.DefaultFamily(key); family != provider.Other {
			return family
		}
		return ""
	case GroupNone, GroupProject, GroupTask, GroupStep:
		return ""
	}
	return ""
}

// mergedKey reports whether a group counts merged pull requests per row.
func mergedKey(g Group) bool { return g == GroupNone || g == GroupProject }

// Report is the usage of the runs that ended in a range.
type Report struct {
	From, To time.Time
	Group    Group
	Rows     []Row
	Totals   Sums
	// RunTotals are the sums of the runs alone, whatever Totals holds. The
	// averages divide them, so they stay comparable.
	RunTotals Sums
	// Merged is the number of tasks whose pull request was merged in the range.
	Merged int64
	// Changes are the changes of the merged tasks of the range, after the
	// filters. A task counts once, so the rows add up to them.
	Changes Changes
	// Groups are the sums of each key, empty without a group.
	Groups []GroupSums
}

// Report sums the usage of the runs that ended in [from, to) by UTC day, alone
// or with one more dimension. It reads the sums at the runs, so it works after
// the requests expired. The filter narrows the runs. A day with a merged pull
// request and no run is a row with zero sums when the group is none or project.
// The dimension model is the model the session started
// with. A range that is empty or longer than MaxReportDays and an unknown group
// give ErrInvalid.
func (s *Store) Report(ctx context.Context, from, to time.Time, group Group, f Filter) (Report, error) {
	if !group.valid() {
		return Report{}, invalid("unknown group %q", group)
	}
	from, to = from.UTC(), to.UTC()
	if !from.Before(to) {
		return Report{}, invalid("from is not before to")
	}
	if to.Sub(from) > MaxReportDays*24*time.Hour {
		return Report{}, invalid("the range is longer than %d days", MaxReportDays)
	}
	rows, err := s.q.UsageReport(ctx, sqlcgen.UsageReportParams{
		GroupBy: string(group), RangeStart: from, RangeEnd: to, ProjectID: f.ProjectID, Account: f.Account,
	})
	if err != nil {
		return Report{}, fmt.Errorf("sum the usage: %w", err)
	}
	out := Report{From: from, To: to, Group: group, Rows: make([]Row, 0, len(rows))}
	for _, r := range rows {
		row := Row{
			Day: r.Day.Time.UTC(), Key: r.Key, Label: r.Label, Family: familyOf(group, r.Key, r.AccountFamily),
			Sums: sumsOfReportRow(r),
		}
		out.RunTotals.add(row.Sums)
		if f.runs() {
			out.Rows = append(out.Rows, row)
			out.Totals.add(row.Sums)
		}
	}
	external, err := s.externalReportRows(ctx, from, to, group, f)
	if err != nil {
		return Report{}, err
	}
	for _, r := range external {
		out.Totals.add(r.Sums)
	}
	out.Rows = merge(out.Rows, external, func(r Row) (time.Time, string) { return r.Day, r.Key },
		func(into *Row, from Row) { into.add(from.Sums) })
	// Before the merges are counted: a merge in between then has its row.
	changes, err := s.changes(ctx, 24*time.Hour, DayStart(from), from, to, group, f)
	if err != nil {
		return Report{}, err
	}
	merged, err := s.q.MergedByDay(ctx, sqlcgen.MergedByDayParams{
		GroupBy: string(group), RangeStart: from, RangeEnd: to, ProjectID: f.ProjectID, Account: f.Account,
	})
	if err != nil {
		return Report{}, fmt.Errorf("count the merged pull requests: %w", err)
	}
	if mergedKey(group) {
		type slot struct {
			day time.Time
			key string
		}
		at := map[slot]int{}
		for i := range out.Rows {
			zero := int64(0)
			out.Rows[i].Merged = &zero
			at[slot{out.Rows[i].Day, out.Rows[i].Key}] = i
		}
		for _, m := range merged {
			day := m.Day.Time.UTC()
			n := m.Merged
			if i, ok := at[slot{day, m.Key}]; ok {
				out.Rows[i].Merged = &n
				continue
			}
			out.Rows = append(out.Rows, Row{Day: day, Key: m.Key, Label: m.Label, Merged: &n})
		}
		sortRows(out.Rows)
		for i := range out.Rows {
			c := changes.rows[changeSlot{out.Rows[i].Day, out.Rows[i].Key}]
			out.Rows[i].Changes = &c
		}
	}
	out.Changes = changes.total
	out.Merged, err = s.mergedTotal(ctx, from, to, f)
	if err != nil {
		return Report{}, err
	}
	if group != GroupNone {
		rows := make([]GroupSums, len(out.Rows))
		for i, r := range out.Rows {
			rows[i] = GroupSums{Key: r.Key, Label: r.Label, Family: r.Family, Merged: r.Merged, Changes: r.Changes, Sums: r.Sums}
		}
		out.Groups = groupsOf(rows)
	}
	return out, nil
}

type changeSlot struct {
	start time.Time
	key   string
}

type changes struct {
	rows  map[changeSlot]Changes
	total Changes
}

// changes reads the changed lines of the merged tasks by bucket, and by project
// for the group project.
func (s *Store) changes(ctx context.Context, bucket time.Duration, origin, from, to time.Time, group Group, f Filter) (changes, error) {
	rows, err := s.q.MergedChanges(ctx, sqlcgen.MergedChangesParams{
		Bucket: pgtype.Interval{Microseconds: bucket.Microseconds(), Valid: true}, Origin: origin, GroupBy: string(group),
		RangeStart: from, RangeEnd: to, ProjectID: f.ProjectID, Account: f.Account,
	})
	if err != nil {
		return changes{}, fmt.Errorf("sum the changed lines: %w", err)
	}
	out := changes{rows: make(map[changeSlot]Changes, len(rows))}
	for _, r := range rows {
		c := Changes{Tasks: r.Tasks, LinesAdded: r.LinesAdded, LinesRemoved: r.LinesRemoved, Tokens: r.Tokens}
		out.rows[changeSlot{r.BucketStart.UTC(), r.Key}] = c
		out.total.add(c)
	}
	return out, nil
}

// sortRows orders rows by day. The sort is stable, so the rows of a day keep the
// order of the query and a row that only has merges follows them.
func sortRows(rows []Row) {
	slices.SortStableFunc(rows, func(a, b Row) int { return a.Day.Compare(b.Day) })
}

func (s *Store) mergedTotal(ctx context.Context, from, to time.Time, f Filter) (int64, error) {
	n, err := s.q.MergedTotal(ctx, sqlcgen.MergedTotalParams{RangeStart: from, RangeEnd: to, ProjectID: f.ProjectID, Account: f.Account})
	if err != nil {
		return 0, fmt.Errorf("count the merged pull requests: %w", err)
	}
	return n, nil
}

// RangeNumbers are the numbers that only a whole range without a group has.
type RangeNumbers struct {
	// PreviousFrom and PreviousTo are the range of the same length directly
	// before the range, and Previous its sums with the same filters.
	PreviousFrom, PreviousTo time.Time
	Previous                 Sums
	// FailedRuns are the runs that did not succeed or are a later run of the
	// same step of a task, each once, and FailedCostMicros their cost.
	FailedRuns, FailedCostMicros int64
}

// RangeNumbers reads the period before [from, to) and the failed or repeated
// runs of the range.
func (s *Store) RangeNumbers(ctx context.Context, from, to time.Time, f Filter) (RangeNumbers, error) {
	from, to = from.UTC(), to.UTC()
	out := RangeNumbers{PreviousFrom: from.Add(-to.Sub(from)), PreviousTo: from}
	if f.runs() {
		rows, err := s.q.UsageReport(ctx, sqlcgen.UsageReportParams{
			RangeStart: out.PreviousFrom, RangeEnd: out.PreviousTo, ProjectID: f.ProjectID, Account: f.Account,
		})
		if err != nil {
			return RangeNumbers{}, fmt.Errorf("sum the usage of the period before: %w", err)
		}
		for _, r := range rows {
			out.Previous.add(sumsOfReportRow(r))
		}
	}
	external, err := s.externalReportRows(ctx, out.PreviousFrom, out.PreviousTo, GroupNone, f)
	if err != nil {
		return RangeNumbers{}, err
	}
	for _, r := range external {
		out.Previous.add(r.Sums)
	}
	failed, err := s.q.FailedOrRepeatedRuns(ctx, sqlcgen.FailedOrRepeatedRunsParams{
		RangeStart: from, RangeEnd: to, ProjectID: f.ProjectID, Account: f.Account,
	})
	if err != nil {
		return RangeNumbers{}, fmt.Errorf("sum the failed or repeated runs: %w", err)
	}
	out.FailedRuns, out.FailedCostMicros = failed.Runs, failed.CostMicros
	return out, nil
}

func sumsOfReportRow(r sqlcgen.UsageReportRow) Sums {
	return Sums{
		Runs: r.Runs, Requests: r.Requests, CostedRequests: r.CostedRequests, EstimatedRequests: r.EstimatedRequests,
		InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
		CacheReadTokens: r.CacheReadTokens, CacheCreationTokens: r.CacheCreationTokens,
		CostMicros: r.CostMicros, RunSeconds: r.RunSeconds,
		SplitRequests: r.SplitRequests, InputCostMicros: r.InputCostMicros, OutputCostMicros: r.OutputCostMicros,
		CacheReadCostMicros: r.CacheReadCostMicros, CacheWriteCostMicros: r.CacheWriteCostMicros,
		CacheSavedMicros: r.CacheSavedMicros,
	}
}

// accountPattern is the form of an account name, the same as the check at provider accounts.
var accountPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// maxAccountLen is the longest account name.
const maxAccountLen = 60

// Budget is the daily and the monthly budget of an account in millionths of a
// US dollar. At least one of them is set.
type Budget struct {
	Account       string
	MonthlyMicros *int64
	DailyMicros   *int64
	// SpentMicros is the estimated cost of the runs that ended in the current
	// UTC month, SpentTodayMicros of those that ended in the current UTC day.
	// Budgets sets them, ReplaceBudgets ignores them.
	SpentMicros      int64
	SpentTodayMicros int64
}

// Stop says whether the account spent a budget at a time. It returns the time
// the stop ends, which is the next UTC midnight or the start of the next UTC
// month, and which budget it is. When both are spent, the month decides, as it
// ends later. The budget is the amount that was spent.
func (b Budget) Stop(now time.Time) (Stop, bool) {
	if b.MonthlyMicros != nil && b.SpentMicros >= *b.MonthlyMicros {
		return Stop{Account: b.Account, Period: PeriodMonth, SpentMicros: b.SpentMicros, BudgetMicros: *b.MonthlyMicros, Until: NextMonthStart(now)}, true
	}
	if b.DailyMicros != nil && b.SpentTodayMicros >= *b.DailyMicros {
		return Stop{Account: b.Account, Period: PeriodDay, SpentMicros: b.SpentTodayMicros, BudgetMicros: *b.DailyMicros, Until: NextDayStart(now)}, true
	}
	return Stop{}, false
}

// Exceeded says the account spent its daily or its monthly budget at a time.
func (b Budget) Exceeded(now time.Time) bool {
	_, stopped := b.Stop(now)
	return stopped
}

// Period is the span a budget covers.
type Period string

// The periods of a budget.
const (
	PeriodDay   Period = "day"
	PeriodMonth Period = "month"
)

// Stop is an account that starts no run until a time because it spent a budget.
type Stop struct {
	Account      string
	Period       Period
	SpentMicros  int64
	BudgetMicros int64
	Until        time.Time
}

// MonthStart returns the first instant of the UTC month of a time.
func MonthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// NextMonthStart returns the first instant of the UTC month after the one of a time.
func NextMonthStart(t time.Time) time.Time { return MonthStart(t).AddDate(0, 1, 0) }

// DayStart returns midnight UTC of the day of a time.
func DayStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// NextDayStart returns the next midnight UTC after a time.
func NextDayStart(t time.Time) time.Time { return DayStart(t).AddDate(0, 0, 1) }

// Budgets returns the budgets with what each account spent in the UTC day and
// month of now, sorted by account.
func (s *Store) Budgets(ctx context.Context, now time.Time) ([]Budget, error) {
	return BudgetsIn(ctx, s.q, now)
}

// BudgetsIn is Budgets with the queries of the caller. A transaction must pass its
// own: a second connection inside it can wait for ever on a full pool.
func BudgetsIn(ctx context.Context, q *sqlcgen.Queries, now time.Time) ([]Budget, error) {
	rows, err := q.ListAccountBudgets(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the budgets: %w", err)
	}
	month, err := spent(ctx, q, MonthStart(now))
	if err != nil {
		return nil, err
	}
	day, err := spent(ctx, q, DayStart(now))
	if err != nil {
		return nil, err
	}
	out := make([]Budget, 0, len(rows))
	for _, r := range rows {
		out = append(out, Budget{
			Account: r.Account, MonthlyMicros: r.MonthlyCostMicros, DailyMicros: r.DailyCostMicros,
			SpentMicros: month[r.Account], SpentTodayMicros: day[r.Account],
		})
	}
	return out, nil
}

func spent(ctx context.Context, q *sqlcgen.Queries, since time.Time) (map[string]int64, error) {
	rows, err := q.AccountCostSince(ctx, since)
	if err != nil {
		return nil, fmt.Errorf("sum the cost since %s: %w", since.Format(time.RFC3339), err)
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
	data, err := encodeBudgets(budgets)
	if err != nil {
		return err
	}
	return db.InTx(ctx, s.pool, func(q *sqlcgen.Queries) error {
		return writeBudgets(ctx, q, data)
	})
}

// encodeBudgets checks the list and writes it as the query takes it.
func encodeBudgets(budgets []Budget) ([]byte, error) {
	seen := make(map[string]bool, len(budgets))
	type entry struct {
		Account string `json:"account"`
		Monthly *int64 `json:"monthly_cost_micros"`
		Daily   *int64 `json:"daily_cost_micros"`
	}
	entries := make([]entry, 0, len(budgets))
	for _, b := range budgets {
		if !accountPattern.MatchString(b.Account) || len(b.Account) > maxAccountLen {
			return nil, invalid("the account %q is not valid", b.Account)
		}
		if b.MonthlyMicros == nil && b.DailyMicros == nil {
			return nil, invalid("the account %q has neither a daily nor a monthly budget", b.Account)
		}
		if (b.MonthlyMicros != nil && *b.MonthlyMicros <= 0) || (b.DailyMicros != nil && *b.DailyMicros <= 0) {
			return nil, invalid("the budget of %q is not positive", b.Account)
		}
		if seen[b.Account] {
			return nil, invalid("the account %q is twice in the list", b.Account)
		}
		seen[b.Account] = true
		entries = append(entries, entry{b.Account, b.MonthlyMicros, b.DailyMicros})
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return nil, fmt.Errorf("encode the budgets: %w", err)
	}
	return data, nil
}

// ReplaceBudgetsIn is ReplaceBudgets inside the transaction of the caller.
func ReplaceBudgetsIn(ctx context.Context, q *sqlcgen.Queries, budgets []Budget) error {
	data, err := encodeBudgets(budgets)
	if err != nil {
		return err
	}
	return writeBudgets(ctx, q, data)
}

func writeBudgets(ctx context.Context, q *sqlcgen.Queries, data []byte) error {
	// A rename of an account waits, or waits for this list.
	if err := q.LockProviderAccounts(ctx); err != nil {
		return fmt.Errorf("lock provider accounts: %w", err)
	}
	if err := q.DeleteAccountBudgets(ctx); err != nil {
		return fmt.Errorf("delete the budgets: %w", err)
	}
	if _, err := q.InsertAccountBudgets(ctx, data); err != nil {
		return fmt.Errorf("store the budgets: %w", err)
	}
	return nil
}

// OverBudget returns the accounts that spent their daily budget in the UTC day
// of now or their monthly budget in the UTC month of now, with the stop each
// one is in. Accounts without a budget or under it are not in the map.
func (s *Store) OverBudget(ctx context.Context, now time.Time) (map[string]Stop, error) {
	budgets, err := s.Budgets(ctx, now)
	if err != nil {
		return nil, err
	}
	out := map[string]Stop{}
	for _, b := range budgets {
		if stop, stopped := b.Stop(now); stopped {
			out[b.Account] = stop
		}
	}
	return out, nil
}
