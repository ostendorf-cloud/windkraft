// SPDX-License-Identifier: Elastic-2.0

package usagestore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// defaultReportDays is how many days a report covers when the caller gives no range.
const defaultReportDays = 30

// Handlers implements the usage and budget operations of the contract.
type Handlers struct {
	store *Store
	now   func() time.Time
}

// NewHandlers returns the handlers on a store. A nil clock is the system clock.
func NewHandlers(store *Store, now func() time.Time) *Handlers {
	if now == nil {
		now = time.Now
	}
	return &Handlers{store: store, now: now}
}

// SetClock replaces the clock. Call it before the handlers serve.
func (h *Handlers) SetClock(now func() time.Time) { h.now = now }

func usd(micros int64) float64 { return float64(micros) / 1e6 }

func toMicros(v float64) int64 { return int64(math.Round(v * 1e6)) }

// ToSums converts sums to the form of the API. Every row, point, group and
// total of the API is built by it.
func ToSums(s Sums) gen.UsageSums {
	out := gen.UsageSums{
		Runs: s.Runs, Requests: s.Requests, CostedRequests: s.CostedRequests, EstimatedRequests: s.EstimatedRequests,
		InputTokens: s.InputTokens, OutputTokens: s.OutputTokens,
		CacheReadTokens: s.CacheReadTokens, CacheCreationTokens: s.CacheCreationTokens,
		CostUsd: usd(s.CostMicros), RunSeconds: s.RunSeconds, SplitRequests: s.SplitRequests,
	}
	if share, ok := s.CacheShare(); ok {
		out.CacheShare = &share
	}
	if s.HasSplit() {
		part := func(micros int64) gen.UsageCostPart {
			return gen.UsageCostPart{CostUsd: usd(micros), Share: shareOf(micros, s.CostMicros)}
		}
		rest := max(s.CostMicros-s.InputCostMicros-s.OutputCostMicros-s.CacheReadCostMicros-s.CacheWriteCostMicros, 0)
		out.CostByKind = &gen.UsageCostByKind{
			Input: part(s.InputCostMicros), Output: part(s.OutputCostMicros),
			CacheRead: part(s.CacheReadCostMicros), CacheWrite: part(s.CacheWriteCostMicros), NotSplit: part(rest),
		}
		saved := usd(s.CacheSavedMicros)
		out.CacheSavedUsd = &saved
	}
	return out
}

// shareOf is part of whole, or nil when the whole is nothing.
func shareOf(part, whole int64) *float64 {
	if whole <= 0 {
		return nil
	}
	v := float64(part) / float64(whole)
	return &v
}

// per is sum divided by n, or nil when there is nothing to divide by.
func per(sum float64, n int64) *float64 {
	if n <= 0 {
		return nil
	}
	v := sum / float64(n)
	return &v
}

func toGroups(groups []GroupSums) []gen.UsageGroup {
	out := make([]gen.UsageGroup, 0, len(groups))
	for _, g := range groups {
		s := ToSums(g.Sums)
		out = append(out, gen.UsageGroup{
			Runs: s.Runs, Requests: s.Requests, CostedRequests: s.CostedRequests, EstimatedRequests: s.EstimatedRequests,
			InputTokens: s.InputTokens, OutputTokens: s.OutputTokens, CacheReadTokens: s.CacheReadTokens,
			CacheCreationTokens: s.CacheCreationTokens, CostUsd: s.CostUsd, RunSeconds: s.RunSeconds,
			CacheShare: s.CacheShare, SplitRequests: s.SplitRequests, CostByKind: s.CostByKind, CacheSavedUsd: s.CacheSavedUsd,
			Key: g.Key, Label: g.Label, Family: familyPtr(g.Family), MergedPullRequests: g.Merged, MergedChanges: changesPtr(g.Changes),
		})
	}
	return out
}

func toAverages(totals Sums, merged int64) *gen.UsageAverages {
	tokens, cost := float64(totals.tokens()), usd(totals.CostMicros)
	return &gen.UsageAverages{
		TokensPerRun: per(tokens, totals.Runs), CostUsdPerRun: per(cost, totals.Runs),
		TokensPerMergedPullRequest: per(tokens, merged), CostUsdPerMergedPullRequest: per(cost, merged),
	}
}

func toFailed(n RangeNumbers, totals Sums) *gen.UsageFailedRuns {
	return &gen.UsageFailedRuns{
		Runs: n.FailedRuns, CostUsd: usd(n.FailedCostMicros), CostShare: shareOf(n.FailedCostMicros, totals.CostMicros),
	}
}

func optUSD(micros *int64) *float64 {
	if micros == nil {
		return nil
	}
	v := usd(*micros)
	return &v
}

func optMicros(v *float64) *int64 {
	if v == nil {
		return nil
	}
	m := toMicros(*v)
	return &m
}

// LimitsToAPI converts limits to the contract.
func LimitsToAPI(l Limits) gen.TaskLimits {
	out := gen.TaskLimits{CostUsd: optUSD(l.CostMicros)}
	if l.Tokens != nil {
		out.Tokens = json.RawMessage(strconv.FormatInt(*l.Tokens, 10))
	}
	if l.Runs != nil {
		v := int(*l.Runs)
		out.Runs = &v
	}
	if l.RunSeconds != nil {
		v := int(*l.RunSeconds)
		out.RunSeconds = &v
	}
	return out
}

// LimitsFromAPI converts limits of the contract.
func LimitsFromAPI(l gen.TaskLimits) Limits {
	out := Limits{CostMicros: optMicros(l.CostUsd)}
	if len(l.Tokens) > 0 {
		_ = json.Unmarshal(l.Tokens, &out.Tokens)
	}
	if l.Runs != nil {
		v := int32(*l.Runs) //nolint:gosec // The contract bounds it to 100000.
		out.Runs = &v
	}
	if l.RunSeconds != nil {
		v := int32(*l.RunSeconds) //nolint:gosec // The contract bounds it to 31536000.
		out.RunSeconds = &v
	}
	return out
}

// ValidateLimits returns a field error for each limit that is set but cannot
// be stored: a cost below one millionth of a dollar. The other bounds are in the
// contract. The field is the prefix of the three fields.
func ValidateLimits(prefix string, l gen.TaskLimits) []gen.FieldError {
	var out []gen.FieldError
	var tokens *int64
	if len(l.Tokens) > 0 && (json.Unmarshal(l.Tokens, &tokens) != nil || tokens != nil && *tokens < 0) {
		out = append(out, problem.Field(prefix+".tokens", gen.OutOfRange))
	}
	if l.CostUsd != nil && toMicros(*l.CostUsd) <= 0 {
		out = append(out, problem.Field(prefix+".cost_usd", gen.OutOfRange))
	}
	if l.Runs != nil && *l.Runs <= 0 {
		out = append(out, problem.Field(prefix+".runs", gen.OutOfRange))
	}
	if l.RunSeconds != nil && *l.RunSeconds <= 0 {
		out = append(out, problem.Field(prefix+".run_seconds", gen.OutOfRange))
	}
	return out
}

// LimitsEffectiveToAPI converts the limits that apply with what a task used.
func LimitsEffectiveToAPI(l Limits, used Used) gen.TaskLimitsEffective {
	base := LimitsToAPI(l)
	var reached *string
	if st := CheckLimits(used, l); st.Reached {
		k := string(st.Kind)
		reached = &k
	}
	return gen.TaskLimitsEffective{
		Tokens: l.Tokens, UsedTokens: &used.Tokens, Reached: reached,
		CostUsd: base.CostUsd, Runs: base.Runs, RunSeconds: base.RunSeconds,
		UsedCostUsd: usd(used.CostMicros), UsedRuns: used.Runs, UsedRunSeconds: int64(used.RunSeconds),
	}
}

// filterOf reads the filters of a report. A malformed account is a field error.
func filterOf(project *openapi_types.UUID, account *string) (Filter, error) {
	var f Filter
	if project != nil {
		id := *project
		f.ProjectID = &id
	}
	if account != nil {
		if !accountPattern.MatchString(*account) || len(*account) > maxAccountLen {
			return Filter{}, problem.Invalid(problem.Field("account", gen.InvalidFormat))
		}
		f.Account = account
	}
	return f, nil
}

func familyPtr(family string) *gen.ProviderFamily {
	if family == "" {
		return nil
	}
	f := gen.ProviderFamily(family)
	return &f
}

// GetUsage reports the usage of the runs by day.
func (h *Handlers) GetUsage(ctx context.Context, req gen.GetUsageRequestObject) (gen.GetUsageResponseObject, error) {
	first, last := h.daysOf(req.Params.From, req.Params.To)
	var group Group
	if req.Params.GroupBy != nil {
		group = Group(*req.Params.GroupBy)
	}
	f, err := filterOf(req.Params.Project, req.Params.Account)
	if err != nil {
		return nil, err
	}
	f.Sessions = sessionsOf(req.Params.Sessions)
	// The last day is inclusive, the range of the store is half open.
	rep, err := h.store.Report(ctx, first, last.AddDate(0, 0, 1), group, f)
	if errors.Is(err, ErrInvalid) {
		return nil, problem.Invalid(problem.FieldWithDetail("from", gen.OutOfRange, err.Error()))
	}
	if err != nil {
		return nil, fmt.Errorf("report the usage: %w", err)
	}
	out := gen.UsageReport{
		From: openapi_types.Date{Time: first}, To: openapi_types.Date{Time: last},
		Approximate: true, Rows: make([]gen.UsageReportRow, 0, len(rep.Rows)), Totals: ToSums(rep.Totals),
		MergedPullRequests: rep.Merged, MergedChanges: toChanges(rep.Changes), Groups: toGroups(rep.Groups),
	}
	if group == GroupNone {
		n, err := h.store.RangeNumbers(ctx, rep.From, rep.To, f)
		if err != nil {
			return nil, err
		}
		out.Previous = &gen.UsagePreviousDays{
			From: openapi_types.Date{Time: n.PreviousFrom}, To: openapi_types.Date{Time: n.PreviousTo.AddDate(0, 0, -1)},
			Totals: ToSums(n.Previous),
		}
		out.Averages, out.FailedOrRepeated = toAverages(rep.RunTotals, rep.Merged), toFailed(n, rep.RunTotals)
	}
	if group != GroupNone {
		g := gen.UsageGroupBy(group)
		out.GroupBy = &g
	}
	for _, r := range rep.Rows {
		sums := ToSums(r.Sums)
		row := gen.UsageReportRow{
			Day: openapi_types.Date{Time: r.Day}, Runs: sums.Runs, Requests: sums.Requests,
			CostedRequests: sums.CostedRequests, EstimatedRequests: sums.EstimatedRequests, InputTokens: sums.InputTokens, OutputTokens: sums.OutputTokens,
			CacheReadTokens: sums.CacheReadTokens, CacheCreationTokens: sums.CacheCreationTokens,
			CostUsd: sums.CostUsd, RunSeconds: sums.RunSeconds, CacheShare: sums.CacheShare,
			SplitRequests: sums.SplitRequests, CostByKind: sums.CostByKind, CacheSavedUsd: sums.CacheSavedUsd,
			Family: familyPtr(r.Family), MergedPullRequests: r.Merged, MergedChanges: changesPtr(r.Changes),
		}
		if group != GroupNone {
			key, label := r.Key, r.Label
			row.Key, row.Label = &key, &label
		}
		out.Rows = append(out.Rows, row)
	}
	return gen.GetUsage200JSONResponse(out), nil
}

func toChanges(c Changes) gen.UsageMergedChanges {
	return gen.UsageMergedChanges{Tasks: c.Tasks, LinesAdded: c.LinesAdded, LinesRemoved: c.LinesRemoved, Tokens: c.Tokens}
}

func changesPtr(c *Changes) *gen.UsageMergedChanges {
	if c == nil {
		return nil
	}
	out := toChanges(*c)
	return &out
}

// GetUsageSeries reports the usage of the runs over time.
func (h *Handlers) GetUsageSeries(ctx context.Context, req gen.GetUsageSeriesRequestObject) (gen.GetUsageSeriesResponseObject, error) {
	bucket := Bucket1h
	if req.Params.Bucket != nil {
		bucket = Bucket(*req.Params.Bucket)
	}
	var group Group
	if req.Params.GroupBy != nil {
		group = Group(*req.Params.GroupBy)
	}
	f, err := filterOf(req.Params.Project, req.Params.Account)
	if err != nil {
		return nil, err
	}
	f.Sessions = sessionsOf(req.Params.Sessions)
	ser, err := h.store.Series(ctx, req.Params.From, req.Params.To, bucket, group, f)
	if errors.Is(err, ErrInvalid) {
		return nil, problem.Invalid(problem.FieldWithDetail("from", gen.OutOfRange, err.Error()))
	}
	if err != nil {
		return nil, fmt.Errorf("report the usage over time: %w", err)
	}
	out := gen.UsageSeries{
		From: ser.From, To: ser.To, Bucket: gen.UsageSeriesBucket(bucket),
		Points: make([]gen.UsageSeriesPoint, 0, len(ser.Points)), Totals: ToSums(ser.Totals),
		MergedPullRequests: ser.Merged, MergedChanges: toChanges(ser.Changes), Groups: toGroups(ser.Groups),
	}
	if group == GroupNone {
		n, err := h.store.RangeNumbers(ctx, ser.From, ser.To, f)
		if err != nil {
			return nil, err
		}
		out.Previous = &gen.UsagePreviousRange{From: n.PreviousFrom, To: n.PreviousTo, Totals: ToSums(n.Previous)}
		out.Averages, out.FailedOrRepeated = toAverages(ser.RunTotals, ser.Merged), toFailed(n, ser.RunTotals)
	}
	if group != GroupNone {
		g := gen.UsageGroupBy(group)
		out.GroupBy = &g
	}
	for _, p := range ser.Points {
		sums := ToSums(p.Sums)
		pt := gen.UsageSeriesPoint{
			Start: p.Start, Runs: sums.Runs, Requests: sums.Requests, CostedRequests: sums.CostedRequests, EstimatedRequests: sums.EstimatedRequests,
			InputTokens: sums.InputTokens, OutputTokens: sums.OutputTokens, CacheReadTokens: sums.CacheReadTokens,
			CacheCreationTokens: sums.CacheCreationTokens, CostUsd: sums.CostUsd, RunSeconds: sums.RunSeconds,
			CacheShare: sums.CacheShare, SplitRequests: sums.SplitRequests, CostByKind: sums.CostByKind, CacheSavedUsd: sums.CacheSavedUsd,
			Family: familyPtr(p.Family), MergedPullRequests: p.Merged, MergedChanges: changesPtr(p.Changes),
		}
		if group != GroupNone {
			key, label := p.Key, p.Label
			pt.Key, pt.Label = &key, &label
		}
		out.Points = append(out.Points, pt)
	}
	return gen.GetUsageSeries200JSONResponse(out), nil
}

func toRunNames(n *RunNames) *gen.TaskRunNames {
	if n == nil {
		return nil
	}
	return &gen.TaskRunNames{Runs: n.Runs, Names: append([]string{}, n.Names...)}
}

// GetTaskUsage reports the usage of one task by step.
func (h *Handlers) GetTaskUsage(ctx context.Context, req gen.GetTaskUsageRequestObject) (gen.GetTaskUsageResponseObject, error) {
	q := sqlcgen.New(h.store.pool)
	row, err := q.GetTask(ctx, req.TaskId)
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("get the task: %w", err)
	}
	u, err := h.store.TaskUsage(ctx, req.TaskId)
	if err != nil {
		return nil, err
	}
	limits, used, err := EffectiveLimits(ctx, q, row)
	if err != nil {
		return nil, err
	}
	state := LimitsEffectiveToAPI(limits, used)
	out := gen.TaskUsage{LimitsEffective: &state, Total: ToSums(u.Total), Steps: make([]gen.StepUsage, 0, len(u.Steps))}
	for _, st := range u.Steps {
		step := gen.StepUsage{StepKey: st.StepKey, StepName: st.StepName, LiveRuns: st.LiveRuns, Sums: ToSums(st.Sums)}
		if st.BriefRuns > 0 {
			step.Brief = &gen.StepBrief{Runs: st.BriefRuns, AverageBytes: st.BriefBytes / st.BriefRuns, LargestBytes: st.LargestBriefBytes}
		}
		out.Steps = append(out.Steps, step)
	}
	out.Plugins, out.Skills = toRunNames(u.Plugins), toRunNames(u.Skills)
	return gen.GetTaskUsage200JSONResponse(out), nil
}

func (h *Handlers) budgets(ctx context.Context) ([]gen.Budget, error) {
	now := h.now()
	bs, err := h.store.Budgets(ctx, now)
	if err != nil {
		return nil, err
	}
	out := make([]gen.Budget, 0, len(bs))
	for _, b := range bs {
		out = append(out, gen.Budget{
			Account: b.Account, MonthlyUsd: optUSD(b.MonthlyMicros), DailyUsd: optUSD(b.DailyMicros),
			SpentUsd: usd(b.SpentMicros), SpentTodayUsd: usd(b.SpentTodayMicros),
			PeriodStart: MonthStart(now), DayStart: DayStart(now), Exceeded: b.Exceeded(now),
		})
	}
	return out, nil
}

// ListBudgets returns the budgets with their spend in the current month.
func (h *Handlers) ListBudgets(ctx context.Context, _ gen.ListBudgetsRequestObject) (gen.ListBudgetsResponseObject, error) {
	out, err := h.budgets(ctx)
	if err != nil {
		return nil, err
	}
	return gen.ListBudgets200JSONResponse(out), nil
}

// ReplaceBudgets replaces the budgets.
func (h *Handlers) ReplaceBudgets(ctx context.Context, req gen.ReplaceBudgetsRequestObject) (gen.ReplaceBudgetsResponseObject, error) {
	var list []Budget
	for _, b := range *req.Body {
		list = append(list, Budget{Account: b.Account, MonthlyMicros: optMicros(b.MonthlyUsd), DailyMicros: optMicros(b.DailyUsd)})
	}
	if err := h.store.ReplaceBudgets(ctx, list); err != nil {
		if errors.Is(err, ErrInvalid) {
			return nil, problem.Invalid(problem.FieldWithDetail("body", gen.InvalidFormat, err.Error()))
		}
		return nil, err
	}
	out, err := h.budgets(ctx)
	if err != nil {
		return nil, err
	}
	return gen.ReplaceBudgets200JSONResponse(out), nil
}
