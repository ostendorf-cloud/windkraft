// SPDX-License-Identifier: Elastic-2.0

// Package usagereview builds what a usage review reads and serves its
// operations. The engine runs the reviews.
package usagereview

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/activity"
	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// The bounds of the input.
const (
	// MaxInputBytes is the largest input a run reads.
	MaxInputBytes = 60000
	maxAccounts   = 10
	maxSteps      = 15
	maxProjects   = 10
	maxTasks      = 10
	maxSignals    = 30
	maxChecks     = 10
	maxTop        = 3
	maxPluginSets = 5
	maxSetPlugins = 10
	maxSkills     = 15
	// maxName is the longest name or title of a row.
	maxName = 80
)

// Input computes the input of a review from the usage report and the
// statistics, so that it cannot differ from the pages that show them.
type Input struct {
	q        *sqlcgen.Queries
	usage    *usagestore.Store
	activity *activity.Store
	now      func() time.Time
}

// NewInput returns the input on a pool. retention is how long the history of
// the tasks is kept: a wait before it is not known.
func NewInput(pool *pgxpool.Pool, retention time.Duration) *Input {
	return &Input{q: sqlcgen.New(pool), usage: usagestore.New(pool), activity: activity.New(pool, retention), now: time.Now}
}

var _ engine.UsageInput = (*Input)(nil)

// group is the usage of one key over the whole range.
type group struct {
	key, label string
	sums       usagestore.Sums
	merged     int64
	changes    usagestore.Changes
}

func total(s usagestore.Sums) int64 {
	return s.InputTokens + s.OutputTokens + s.CacheReadTokens + s.CacheCreationTokens
}

// groups adds up the days of a report by key and sorts them by tokens. Rows
// without a key are left out.
func groups(r usagestore.Report) []group {
	byKey := map[string]*group{}
	for _, row := range r.Rows {
		if row.Key == "" {
			continue
		}
		g := byKey[row.Key]
		if g == nil {
			g = &group{key: row.Key}
			byKey[row.Key] = g
		}
		// Days are ordered, so the newest label counts.
		if row.Label != "" {
			g.label = row.Label
		}
		g.sums.Runs += row.Runs
		g.sums.InputTokens += row.InputTokens
		g.sums.OutputTokens += row.OutputTokens
		g.sums.CacheReadTokens += row.CacheReadTokens
		g.sums.CacheCreationTokens += row.CacheCreationTokens
		g.sums.CostMicros += row.CostMicros
		if row.Merged != nil {
			g.merged += *row.Merged
		}
		if c := row.Changes; c != nil {
			g.changes.Tasks += c.Tasks
			g.changes.LinesAdded += c.LinesAdded
			g.changes.LinesRemoved += c.LinesRemoved
			g.changes.Tokens += c.Tokens
		}
	}
	out := make([]group, 0, len(byKey))
	for _, g := range byKey {
		// A row that only has merges used nothing in the range.
		if g.sums.Runs > 0 {
			out = append(out, *g)
		}
	}
	slices.SortFunc(out, func(a, b group) int {
		return cmp.Or(cmp.Compare(total(b.sums), total(a.sums)), cmp.Compare(a.key, b.key))
	})
	return out
}

func ptr[T any](v T) *T { return &v }

// cut shortens a name to maxName characters.
func cut(s string) string {
	if r := []rune(s); len(r) > maxName {
		return string(r[:maxName])
	}
	return s
}

func usd(micros int64) float64 { return float64(micros) / 1e6 }

// row is a row with the runs, tokens and cost of a group.
func row(id, name string, s usagestore.Sums) gen.UsageReviewRow {
	out := gen.UsageReviewRow{
		Id: id, Runs: ptr(s.Runs), InputTokens: ptr(s.InputTokens), OutputTokens: ptr(s.OutputTokens),
		CacheReadTokens: ptr(s.CacheReadTokens), CacheCreationTokens: ptr(s.CacheCreationTokens),
		TotalTokens: ptr(total(s)), CostUsd: ptr(usd(s.CostMicros)),
	}
	if name != "" {
		out.Name = ptr(cut(name))
	}
	return out
}

func perMerge(r *gen.UsageReviewRow, merged int64) {
	r.MergedPullRequests = ptr(merged)
	if merged > 0 {
		r.TokensPerMergedPullRequest = ptr(*r.TotalTokens / merged)
	}
}

// perLine adds the yield per changed line of the merged tasks of a row.
func perLine(r *gen.UsageReviewRow, c usagestore.Changes) {
	r.MergedTasksWithLines = ptr(c.Tasks)
	if c.Tasks == 0 {
		return
	}
	r.LinesAdded, r.LinesRemoved, r.TokensOfMergedTasks = ptr(c.LinesAdded), ptr(c.LinesRemoved), ptr(c.Tokens)
	if lines := c.LinesAdded + c.LinesRemoved; lines > 0 {
		r.TokensPerChangedLine = ptr(c.Tokens / lines)
	}
}

// Numbers computes the input of the range [from, to).
func (in *Input) Numbers(ctx context.Context, from, to time.Time) (gen.UsageReviewNumbers, error) {
	out := gen.UsageReviewNumbers{
		From: from.UTC(), To: to.UTC(),
		Accounts: []gen.UsageReviewRow{}, Steps: []gen.UsageReviewRow{}, Projects: []gen.UsageReviewRow{},
		Tasks: []gen.UsageReviewRow{}, Signals: []gen.UsageReviewRow{}, Counts: []gen.UsageReviewRow{},
	}
	summary, err := in.usage.Summary(ctx, gen.GetUsageSummaryParams{From: from, To: to}, to)
	if err != nil {
		return out, err
	}
	summary.Inventory = summary.Inventory[:min(len(summary.Inventory), 30)]
	out.Summary = &summary
	reports := map[usagestore.Group]usagestore.Report{}
	for _, g := range []usagestore.Group{usagestore.GroupNone, usagestore.GroupAccount, usagestore.GroupStep, usagestore.GroupProject, usagestore.GroupTask} {
		r, err := in.usage.Report(ctx, from, to, g, usagestore.Filter{})
		if err != nil {
			return out, fmt.Errorf("report the usage: %w", err)
		}
		reports[g] = r
	}
	all := reports[usagestore.GroupNone]
	noUsage, err := in.q.CountRunsWithoutUsage(ctx, sqlcgen.CountRunsWithoutUsageParams{RangeStart: from, RangeEnd: to})
	if err != nil {
		return out, fmt.Errorf("count the runs without usage: %w", err)
	}
	out.Totals = row("totals", "", all.Totals)
	out.Totals.RunsWithoutUsage = ptr(noUsage)
	out.Totals.Requests, out.Totals.CostedRequests = ptr(all.Totals.Requests), ptr(all.Totals.CostedRequests)
	out.Totals.RunSeconds = ptr(all.Totals.RunSeconds)
	perMerge(&out.Totals, all.Merged)
	perLine(&out.Totals, all.Changes)

	tasks := groups(reports[usagestore.GroupTask])
	tasks = tasks[:min(len(tasks), maxTasks)]
	var ids []uuid.UUID
	for _, g := range tasks {
		id, err := uuid.Parse(g.key)
		if err != nil {
			return out, fmt.Errorf("read the id of a task: %w", err)
		}
		ids = append(ids, id)
	}
	review, err := in.activity.Review(ctx, from, to, ids)
	if err != nil {
		return out, fmt.Errorf("read the statistics: %w", err)
	}

	for _, g := range first(groups(reports[usagestore.GroupAccount]), maxAccounts) {
		out.Accounts = append(out.Accounts, row("account:"+g.key, g.key, g.sums))
	}
	steps := groups(reports[usagestore.GroupStep])
	stepNames := map[string]string{}
	for _, g := range steps {
		stepNames[g.key] = g.label
	}
	sizes, err := in.q.BriefSizeByStep(ctx, sqlcgen.BriefSizeByStepParams{RangeStart: from, RangeEnd: to})
	if err != nil {
		return out, fmt.Errorf("sum the sizes of the briefs: %w", err)
	}
	briefs := map[string]sqlcgen.BriefSizeByStepRow{}
	for _, b := range sizes {
		briefs[b.StepKey] = b
	}
	for _, g := range first(steps, maxSteps) {
		r := row("step:"+g.key, g.label, g.sums)
		if n := review.StepTasks[g.key]; n > 0 {
			r.Tasks, r.TokensPerTask = ptr(n), ptr(total(g.sums)/n)
		}
		if b, ok := briefs[g.key]; ok {
			r.BriefRuns, r.AverageBriefBytes, r.LargestBriefBytes = ptr(b.Runs), ptr(b.Bytes/b.Runs), ptr(b.Largest)
		}
		out.Steps = append(out.Steps, r)
	}
	for _, g := range first(groups(reports[usagestore.GroupProject]), maxProjects) {
		r := row("project:"+g.key, g.label, g.sums)
		perMerge(&r, g.merged)
		perLine(&r, g.changes)
		out.Projects = append(out.Projects, r)
	}
	for i, g := range tasks {
		t, ok := review.Tasks[ids[i]]
		if !ok {
			continue
		}
		r := row("task:"+strconv.FormatInt(t.Number, 10), t.Title, g.sums)
		r.TaskId, r.TaskNumber, r.State, r.Rounds = ptr(t.ID), ptr(t.Number), ptr(gen.TaskState(t.State)), ptr(t.Rounds)
		out.Tasks = append(out.Tasks, r)
	}
	out.Signals, out.MissingSignals = signals(review, total(all.Totals), stepNames)
	out.Counts = counts(review)
	waits, err := in.activity.DoneWaits(ctx, from, to, in.now())
	if err != nil {
		return out, fmt.Errorf("read the waits for a person: %w", err)
	}
	out.PersonWait = ptr(personWait(waits))
	if out.Plugins, err = in.pluginSets(ctx, from, to); err != nil {
		return out, err
	}
	if out.Skills, err = in.skills(ctx, from, to); err != nil {
		return out, err
	}
	if err := bound(&out); err != nil {
		return out, err
	}
	return out, nil
}

func first[T any](s []T, n int) []T { return s[:min(len(s), n)] }

// runRow is a row of runs that are counted by what they started with or used.
func runRow(id string, runs, tokens int64) gen.UsageReviewRow {
	return gen.UsageReviewRow{Id: id, Runs: ptr(runs), TotalTokens: ptr(tokens), TokensPerRun: ptr(tokens / runs)}
}

// pluginSets are the plugin sets with the most tokens, then the runs with no
// plugin and those where the plugins are unknown.
func (in *Input) pluginSets(ctx context.Context, from, to time.Time) (*[]gen.UsageReviewRow, error) {
	rows, err := in.q.PluginSetUsage(ctx, sqlcgen.PluginSetUsageParams{RangeStart: from, RangeEnd: to, MaxSets: maxPluginSets})
	if err != nil {
		return nil, fmt.Errorf("sum the usage by plugin set: %w", err)
	}
	out, rest := []gen.UsageReviewRow{}, []gen.UsageReviewRow{}
	for _, r := range rows {
		if r.Kind != "set" {
			rest = append(rest, runRow("plugins:"+r.Kind, r.Runs, r.Tokens))
			continue
		}
		set := runRow("plugins:"+strconv.Itoa(len(out)+1), r.Runs, r.Tokens)
		set.Plugins = ptr(first(r.Ids, maxSetPlugins))
		if n := len(r.Ids) - maxSetPlugins; n > 0 {
			set.FurtherPlugins = ptr(int64(n))
		}
		out = append(out, set)
	}
	out = append(out, rest...)
	return &out, nil
}

// skills are the skills of the runs with the most tokens, then the runs that
// used none and those where it is unknown.
func (in *Input) skills(ctx context.Context, from, to time.Time) (*[]gen.UsageReviewRow, error) {
	rows, err := in.q.SkillUsage(ctx, sqlcgen.SkillUsageParams{RangeStart: from, RangeEnd: to, MaxSkills: maxSkills})
	if err != nil {
		return nil, fmt.Errorf("sum the usage by skill: %w", err)
	}
	out, rest := []gen.UsageReviewRow{}, []gen.UsageReviewRow{}
	for _, r := range rows {
		if r.Kind != "skill" {
			rest = append(rest, runRow("skills:"+r.Kind, r.Runs, r.Tokens))
			continue
		}
		skill := runRow("skill:"+r.Name, r.Runs, r.Tokens)
		skill.Name = ptr(r.Name)
		out = append(out, skill)
	}
	out = append(out, rest...)
	return &out, nil
}

// top are the keys with the most tokens.
func top[K comparable](m map[K]int64, order func(a, b K) int) []K {
	keys := slices.Collect(maps.Keys(m))
	slices.SortFunc(keys, func(a, b K) int { return cmp.Or(cmp.Compare(m[b], m[a]), order(a, b)) })
	return first(keys, maxTop)
}

// signals are the signals with the most tokens and the number of the ones left
// out.
func signals(review activity.Review, all int64, stepNames map[string]string) ([]gen.UsageReviewRow, int) {
	ids := slices.Collect(maps.Keys(review.Signals))
	slices.SortFunc(ids, func(a, b string) int {
		return cmp.Or(cmp.Compare(review.Signals[b].Tokens.Total(), review.Signals[a].Tokens.Total()), cmp.Compare(a, b))
	})
	out := []gen.UsageReviewRow{}
	for _, id := range first(ids, maxSignals) {
		s := review.Signals[id]
		r := gen.UsageReviewRow{
			Id: id, Runs: ptr(s.Runs), InputTokens: ptr(s.Tokens.Input), OutputTokens: ptr(s.Tokens.Output),
			CacheReadTokens: ptr(s.Tokens.CacheRead), CacheCreationTokens: ptr(s.Tokens.CacheCreation),
			TotalTokens: ptr(s.Tokens.Total()), CostUsd: ptr(usd(s.CostMicros)),
		}
		if name := stepOfSignal(id, stepNames); name != "" {
			r.Name = ptr(cut(name))
		}
		if all > 0 {
			r.Share = ptr(float64(s.Tokens.Total()) / float64(all))
		}
		accounts := []gen.UsageReviewShare{}
		for _, a := range top(s.Accounts, cmp.Compare[string]) {
			accounts = append(accounts, gen.UsageReviewShare{Name: ptr(cut(a)), Tokens: s.Accounts[a]})
		}
		r.TopAccounts = &accounts
		tasks := []gen.UsageReviewShare{}
		byNumber := func(a, b uuid.UUID) int { return cmp.Compare(review.Tasks[a].Number, review.Tasks[b].Number) }
		for _, id := range top(s.Tasks, byNumber) {
			t := review.Tasks[id]
			tasks = append(tasks, gen.UsageReviewShare{Name: ptr(cut(t.Title)), TaskId: ptr(id), TaskNumber: ptr(t.Number), Tokens: s.Tasks[id]})
		}
		r.TopTasks = &tasks
		out = append(out, r)
	}
	return out, len(ids) - len(out)
}

// stepOfSignal is the name of the step a signal is about, empty for the other
// signals.
func stepOfSignal(id string, names map[string]string) string {
	for _, prefix := range []string{"after_failure:", "another_round:", "blocked:"} {
		if len(id) > len(prefix) && id[:len(prefix)] == prefix {
			return names[id[len(prefix):]]
		}
	}
	return ""
}

// counts are the numbers without tokens.
func counts(review activity.Review) []gen.UsageReviewRow {
	out := []gen.UsageReviewRow{}
	for _, reason := range slices.Sorted(maps.Keys(review.Returns)) {
		out = append(out, gen.UsageReviewRow{Id: "returns:" + reason, Count: ptr(review.Returns[reason])})
	}
	// Two checks whose names are cut to the same one are one row.
	checks := map[string]activity.CheckTotals{}
	for name, n := range review.Checks {
		sum := checks[cut(name)]
		sum.Failed += n.Failed
		sum.PassedOnRepeat += n.PassedOnRepeat
		checks[cut(name)] = sum
	}
	names := slices.Collect(maps.Keys(checks))
	slices.SortFunc(names, func(a, b string) int {
		x, y := checks[a], checks[b]
		return cmp.Or(cmp.Compare(y.Failed+y.PassedOnRepeat, x.Failed+x.PassedOnRepeat), cmp.Compare(a, b))
	})
	for _, name := range first(names, maxChecks) {
		out = append(out, gen.UsageReviewRow{Id: "check:" + name, Name: ptr(name), Count: ptr(checks[name].Failed), PassedOnRepeat: ptr(checks[name].PassedOnRepeat)})
	}
	f := review.Filed
	return append(out, gen.UsageReviewRow{
		Id: "filed_by_agents", Count: ptr(f.Filed), Done: ptr(f.Done), Backlog: ptr(review.FiledBacklog),
		Rejected: &gen.UsageReviewRejected{Duplicate: f.Rejected.Duplicate, NotWanted: f.Rejected.NotWanted, NotRecorded: f.Rejected.NotRecorded},
	})
}

// personWait sums the waits of the done tasks and lists the longest ones. A
// task with an unknown wait is counted and is in no sum.
func personWait(waits []activity.DoneWait) gen.UsageReviewPersonWait {
	out := gen.UsageReviewPersonWait{DoneTasks: int64(len(waits)), Tasks: []gen.UsageReviewTaskWait{}}
	var known []activity.DoneWait
	sum := 0.0
	for _, w := range waits {
		if !w.Known {
			out.UnknownTasks++
			continue
		}
		sum += w.Seconds
		if w.Seconds > 0 {
			known = append(known, w)
		}
	}
	if out.DoneTasks == 0 || out.UnknownTasks < out.DoneTasks {
		out.Seconds = &sum
	}
	slices.SortFunc(known, func(a, b activity.DoneWait) int {
		return cmp.Or(cmp.Compare(b.Seconds, a.Seconds), cmp.Compare(a.Number, b.Number))
	})
	for _, w := range first(known, maxTasks) {
		out.Tasks = append(out.Tasks, gen.UsageReviewTaskWait{TaskId: w.ID, TaskNumber: w.Number, Name: cut(w.Title), Seconds: w.Seconds})
	}
	return out
}

// bound drops the signals with the fewest tokens until the input fits. When no
// signal is left, the skills and then the plugin sets with the fewest tokens go.
// The rows for none and unknown stay.
func bound(n *gen.UsageReviewNumbers) error {
	for {
		raw, err := engine.EncodeUsageNumbers(*n)
		if err != nil {
			return err
		}
		switch {
		case len(raw) <= MaxInputBytes:
			return nil
		case n.Summary != nil && len(n.Summary.Inventory) > 0:
			n.Summary.Inventory = n.Summary.Inventory[:len(n.Summary.Inventory)-1]
		case len(n.Signals) > 0:
			n.Signals = n.Signals[:len(n.Signals)-1]
			n.MissingSignals++
		case dropLast(n.Skills, "skill:"):
		case dropLast(n.Plugins, "plugins:"):
		case n.Summary != nil && len(n.Summary.Largest) > 0:
			n.Summary.Largest = n.Summary.Largest[:len(n.Summary.Largest)-1]
		case len(n.Tasks) > 0:
			n.Tasks = n.Tasks[:len(n.Tasks)-1]
		case len(n.Projects) > 0:
			n.Projects = n.Projects[:len(n.Projects)-1]
		case len(n.Steps) > 0:
			n.Steps = n.Steps[:len(n.Steps)-1]
		case len(n.Accounts) > 0:
			n.Accounts = n.Accounts[:len(n.Accounts)-1]
		default:
			return fmt.Errorf("usage review exceeds %d bytes", MaxInputBytes)
		}
	}
}

// dropLast removes the last row that names a skill or a plugin set, and tells
// whether there was one.
func dropLast(rows *[]gen.UsageReviewRow, prefix string) bool {
	if rows == nil {
		return false
	}
	for i := len(*rows) - 1; i >= 0; i-- {
		id := (*rows)[i].Id
		if strings.HasPrefix(id, prefix) && id != prefix+"none" && id != prefix+"unknown" {
			*rows = slices.Delete(*rows, i, i+1)
			return true
		}
	}
	return false
}
