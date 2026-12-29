// SPDX-License-Identifier: Elastic-2.0

package usagestore

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// Limits are the limits of a task. A nil value is no limit.
type Limits struct {
	Tokens *int64
	// CostMicros is the estimated cost at list price in millionths of a US dollar.
	CostMicros *int64
	// Runs is the number of agent runs of the task, failed ones included.
	Runs *int32
	// RunSeconds is the time between start and end of the runs of the task.
	RunSeconds *int32
}

// Effective returns the limits that apply: each value of the task, else the
// one of the default.
func Effective(task, def Limits) Limits {
	out := def
	if task.Tokens != nil {
		out.Tokens = task.Tokens
	}
	if task.CostMicros != nil {
		out.CostMicros = task.CostMicros
	}
	if task.Runs != nil {
		out.Runs = task.Runs
	}
	if task.RunSeconds != nil {
		out.RunSeconds = task.RunSeconds
	}
	return out
}

// Used is what a task used so far.
type Used struct {
	Tokens     int64
	Runs       int64
	CostMicros int64
	RunSeconds float64
}

// LimitKind names a limit.
type LimitKind string

// The limits of a task.
const (
	LimitTokens     LimitKind = "tokens"
	LimitRuns       LimitKind = "runs"
	LimitCost       LimitKind = "cost"
	LimitRunSeconds LimitKind = "run_seconds"
)

// LimitState says whether a task reached a limit.
type LimitState struct {
	Used Used
	// Reached is true when the task used at least as much as a limit allows.
	Reached bool
	// Kind is the first limit reached: runs, cost, then run time.
	Kind LimitKind
	// Detail is a sentence for a person that names the limit and the numbers.
	Detail string
}

// TaskLimitState reads what a task used and compares it with its limits.
func (s *Store) TaskLimitState(ctx context.Context, taskID uuid.UUID, limits Limits) (LimitState, error) {
	row, err := s.q.TaskLimitSums(ctx, &taskID)
	if err != nil {
		return LimitState{}, fmt.Errorf("sum the usage of the task: %w", err)
	}
	return CheckLimits(Used{Tokens: row.Tokens, Runs: row.Runs, CostMicros: row.CostMicros, RunSeconds: row.RunSeconds}, limits), nil
}

// CheckLimits compares what a task used with its limits.
func CheckLimits(used Used, limits Limits) LimitState {
	st := LimitState{Used: used}
	switch {
	case limits.Runs != nil && used.Runs >= int64(*limits.Runs):
		st.Reached, st.Kind = true, LimitRuns
		st.Detail = fmt.Sprintf("The task used %d of %d runs.", used.Runs, *limits.Runs)
	case limits.CostMicros != nil && used.CostMicros >= *limits.CostMicros:
		st.Reached, st.Kind = true, LimitCost
		st.Detail = fmt.Sprintf("The task cost an estimated $%.2f of $%.2f.", float64(used.CostMicros)/1e6, float64(*limits.CostMicros)/1e6)
	case limits.RunSeconds != nil && used.RunSeconds >= float64(*limits.RunSeconds):
		st.Reached, st.Kind = true, LimitRunSeconds
		st.Detail = fmt.Sprintf("The task ran for %s of %s.", formatSeconds(int64(used.RunSeconds)), formatSeconds(int64(*limits.RunSeconds)))
	case limits.Tokens != nil && *limits.Tokens > 0 && used.Tokens >= *limits.Tokens:
		st.Reached, st.Kind = true, LimitTokens
		st.Detail = fmt.Sprintf("The task used %d of %d weighted tokens.", used.Tokens, *limits.Tokens)
	}
	return st
}

// formatSeconds writes a duration as "1h 05m 09s" without leading zero units.
func formatSeconds(sec int64) string {
	d := time.Duration(sec) * time.Second
	h, m, s := int64(d/time.Hour), int64(d%time.Hour/time.Minute), int64(d%time.Minute/time.Second)
	switch {
	case h > 0:
		return fmt.Sprintf("%dh %02dm %02ds", h, m, s)
	case m > 0:
		return fmt.Sprintf("%dm %02ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

// StepUsage is the usage of the runs of one step of a task.
type StepUsage struct {
	StepKey  string
	StepName string
	// LiveRuns are the runs that are alive now. They add nothing to Sums yet.
	LiveRuns int64
	// BriefRuns are the ended runs with a known size of the brief, BriefBytes
	// their sum and LargestBriefBytes the largest one.
	BriefRuns, BriefBytes, LargestBriefBytes int64
	Sums
}

// TaskUsage is the usage of the runs of one task that ended.
type TaskUsage struct {
	Total Sums
	Steps []StepUsage
	// Plugins and Skills are the names of the ended runs. They are filled by
	// Store.TaskUsage only, and nil when no run has a known value.
	Plugins, Skills *RunNames
}

// RunNames are the names of the runs that have a known value.
type RunNames struct {
	Runs  int64
	Names []string
}

// TaskUsage sums the runs of a task that ended, by the step of their session
// in the order of the first run.
func (s *Store) TaskUsage(ctx context.Context, taskID uuid.UUID) (TaskUsage, error) {
	out, err := TaskUsageOf(ctx, s.q, taskID)
	if err != nil {
		return out, err
	}
	n, err := s.q.TaskRunNames(ctx, taskID)
	if err != nil {
		return out, fmt.Errorf("list the plugins and skills of the task: %w", err)
	}
	if n.PluginRuns > 0 {
		out.Plugins = &RunNames{Runs: n.PluginRuns, Names: n.PluginNames}
	}
	if n.SkillRuns > 0 {
		out.Skills = &RunNames{Runs: n.SkillRuns, Names: n.SkillNames}
	}
	return out, nil
}

// TaskUsageOf is TaskUsage on the given queries.
func TaskUsageOf(ctx context.Context, q *sqlcgen.Queries, taskID uuid.UUID) (TaskUsage, error) {
	rows, err := q.TaskUsageByStep(ctx, taskID)
	if err != nil {
		return TaskUsage{}, fmt.Errorf("sum the usage of the task by step: %w", err)
	}
	out := TaskUsage{Steps: make([]StepUsage, 0, len(rows))}
	for _, r := range rows {
		st := StepUsage{
			StepKey: r.StepKey, StepName: r.StepName, LiveRuns: r.LiveRuns,
			BriefRuns: r.BriefRuns, BriefBytes: r.BriefBytes, LargestBriefBytes: r.LargestBriefBytes,
			Sums: Sums{
				Runs: r.Runs, Requests: r.Requests, CostedRequests: r.CostedRequests, EstimatedRequests: r.EstimatedRequests,
				InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
				CacheReadTokens: r.CacheReadTokens, CacheCreationTokens: r.CacheCreationTokens,
				CostMicros: r.CostMicros, RunSeconds: r.RunSeconds,
				SplitRequests: r.SplitRequests, InputCostMicros: r.InputCostMicros, OutputCostMicros: r.OutputCostMicros,
				CacheReadCostMicros: r.CacheReadCostMicros, CacheWriteCostMicros: r.CacheWriteCostMicros,
				CacheSavedMicros: r.CacheSavedMicros,
			},
		}
		out.Steps = append(out.Steps, st)
		out.Total.add(st.Sums)
	}
	return out, nil
}

// Bucket is the size of a bucket of a series.
type Bucket string

// The sizes of a bucket.
const (
	Bucket1m  Bucket = "1m"
	Bucket5m  Bucket = "5m"
	Bucket15m Bucket = "15m"
	Bucket1h  Bucket = "1h"
	Bucket6h  Bucket = "6h"
	Bucket1d  Bucket = "1d"
)

var bucketSizes = map[Bucket]time.Duration{
	Bucket1m: time.Minute, Bucket5m: 5 * time.Minute, Bucket15m: 15 * time.Minute,
	Bucket1h: time.Hour, Bucket6h: 6 * time.Hour, Bucket1d: 24 * time.Hour,
}

// Duration returns the size of the bucket, or 0 for an unknown one.
func (b Bucket) Duration() time.Duration { return bucketSizes[b] }

// Series limits.
const (
	// MaxSeriesRange is the longest range of a series.
	MaxSeriesRange = 31 * 24 * time.Hour
	// MaxSeriesBuckets is the most buckets a series has.
	MaxSeriesBuckets = 1000
)

// SeriesPoint is the usage of one bucket, and of one key when the series is grouped.
type SeriesPoint struct {
	Start      time.Time
	Key, Label string
	// Family, Merged and Changes are as at Row.
	Family  string
	Merged  *int64
	Changes *Changes
	Sums
}

// Series is the usage of the runs that ended in a range, by bucket.
type Series struct {
	From, To time.Time
	Bucket   Bucket
	Group    Group
	Points   []SeriesPoint
	Totals   Sums
	// RunTotals are as at Report.
	RunTotals Sums
	// Merged is the number of tasks whose pull request was merged in the range.
	Merged int64
	// Changes are as at Report.
	Changes Changes
	// Groups are the sums of each key, empty without a group.
	Groups []GroupSums
}

// Series sums the usage of the runs that ended in [from, to) in buckets that
// start at from, alone or by one more dimension. A range that is empty or
// longer than MaxSeriesRange, more than MaxSeriesBuckets buckets, an unknown
// bucket and an unknown group give ErrInvalid.
func (s *Store) Series(ctx context.Context, from, to time.Time, bucket Bucket, group Group, f Filter) (Series, error) {
	size := bucket.Duration()
	if size == 0 {
		return Series{}, invalid("unknown bucket %q", bucket)
	}
	if !group.valid() {
		return Series{}, invalid("unknown group %q", group)
	}
	from, to = from.UTC(), to.UTC()
	if !from.Before(to) {
		return Series{}, invalid("from is not before to")
	}
	if to.Sub(from) > MaxSeriesRange {
		return Series{}, invalid("the range is longer than %d days", int(MaxSeriesRange/(24*time.Hour)))
	}
	if to.Sub(from)/size > MaxSeriesBuckets {
		return Series{}, invalid("the range has more than %d buckets: use a larger bucket", MaxSeriesBuckets)
	}
	rows, err := s.q.UsageSeries(ctx, sqlcgen.UsageSeriesParams{
		Bucket: pgtype.Interval{Microseconds: size.Microseconds(), Valid: true}, GroupBy: string(group), RangeStart: from, RangeEnd: to, ProjectID: f.ProjectID, Account: f.Account,
	})
	if err != nil {
		return Series{}, fmt.Errorf("sum the usage over time: %w", err)
	}
	out := Series{From: from, To: to, Bucket: bucket, Group: group, Points: make([]SeriesPoint, 0, len(rows))}
	for _, r := range rows {
		p := SeriesPoint{
			Start: r.BucketStart.UTC(), Key: r.Key, Label: r.Label, Family: familyOf(group, r.Key, r.AccountFamily),
			Sums: Sums{
				Runs: r.Runs, Requests: r.Requests, CostedRequests: r.CostedRequests, EstimatedRequests: r.EstimatedRequests,
				InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
				CacheReadTokens: r.CacheReadTokens, CacheCreationTokens: r.CacheCreationTokens,
				CostMicros: r.CostMicros, RunSeconds: r.RunSeconds,
				SplitRequests: r.SplitRequests, InputCostMicros: r.InputCostMicros, OutputCostMicros: r.OutputCostMicros,
				CacheReadCostMicros: r.CacheReadCostMicros, CacheWriteCostMicros: r.CacheWriteCostMicros,
				CacheSavedMicros: r.CacheSavedMicros,
			},
		}
		out.RunTotals.add(p.Sums)
		if f.runs() {
			out.Points = append(out.Points, p)
			out.Totals.add(p.Sums)
		}
	}
	external, err := s.externalSeriesPoints(ctx, from, to, size, group, f)
	if err != nil {
		return Series{}, err
	}
	for _, p := range external {
		out.Totals.add(p.Sums)
	}
	out.Points = merge(out.Points, external, func(p SeriesPoint) (time.Time, string) { return p.Start, p.Key },
		func(into *SeriesPoint, from SeriesPoint) { into.add(from.Sums) })
	// Before the merges are counted: a merge in between then has its point.
	changes, err := s.changes(ctx, size, from, from, to, group, f)
	if err != nil {
		return Series{}, err
	}
	merged, err := s.q.MergedByBucket(ctx, sqlcgen.MergedByBucketParams{
		Bucket: pgtype.Interval{Microseconds: size.Microseconds(), Valid: true}, GroupBy: string(group),
		RangeStart: from, RangeEnd: to, ProjectID: f.ProjectID, Account: f.Account,
	})
	if err != nil {
		return Series{}, fmt.Errorf("count the merged pull requests: %w", err)
	}
	if mergedKey(group) {
		type slot struct {
			start time.Time
			key   string
		}
		at := map[slot]int{}
		for i := range out.Points {
			zero := int64(0)
			out.Points[i].Merged = &zero
			at[slot{out.Points[i].Start, out.Points[i].Key}] = i
		}
		for _, m := range merged {
			start := m.BucketStart.UTC()
			n := m.Merged
			if i, ok := at[slot{start, m.Key}]; ok {
				out.Points[i].Merged = &n
				continue
			}
			out.Points = append(out.Points, SeriesPoint{Start: start, Key: m.Key, Label: m.Label, Merged: &n})
		}
		slices.SortStableFunc(out.Points, func(a, b SeriesPoint) int { return a.Start.Compare(b.Start) })
		for i := range out.Points {
			c := changes.rows[changeSlot{out.Points[i].Start, out.Points[i].Key}]
			out.Points[i].Changes = &c
		}
	}
	out.Changes = changes.total
	out.Merged, err = s.mergedTotal(ctx, from, to, f)
	if err != nil {
		return Series{}, err
	}
	if group != GroupNone {
		rows := make([]GroupSums, len(out.Points))
		for i, p := range out.Points {
			rows[i] = GroupSums{Key: p.Key, Label: p.Label, Family: p.Family, Merged: p.Merged, Changes: p.Changes, Sums: p.Sums}
		}
		out.Groups = groupsOf(rows)
	}
	return out, nil
}

// Overrides returns only values set on the task itself.
func Overrides(t sqlcgen.Task) Limits {
	return Limits{Tokens: t.LimitTokens, CostMicros: t.LimitCostMicros, Runs: t.LimitRuns, RunSeconds: t.LimitRunSeconds}
}

// Defaults returns the installation settings before resolving the upcoming step.
func Defaults(s sqlcgen.Setting) Limits {
	return Limits{Tokens: s.TaskLimitTokens, CostMicros: s.TaskLimitCostMicros, Runs: s.TaskLimitRuns, RunSeconds: s.TaskLimitRunSeconds}
}

// Consumption sums all attempts in the transaction of the caller.
func Consumption(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Task) (Used, error) {
	sums, err := q.TaskLimitSums(ctx, &row.ID)
	if err != nil {
		return Used{}, fmt.Errorf("sum the usage of the task: %w", err)
	}
	return Used{Tokens: sums.Tokens, Runs: sums.Runs, CostMicros: sums.CostMicros, RunSeconds: sums.RunSeconds}, nil
}

// EffectiveLimits resolves the same task allowance for display and retry.
func EffectiveLimits(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Task) (Limits, Used, error) {
	s, err := q.GetSettings(ctx)
	if err != nil {
		return Limits{}, Used{}, fmt.Errorf("read settings: %w", err)
	}
	limits := Effective(Overrides(row), Defaults(s))
	limits.Tokens, err = workflow.TaskAllowance(ctx, q, row, s)
	if err != nil {
		return Limits{}, Used{}, err
	}
	used, err := Consumption(ctx, q, row)
	return limits, used, err
}
