// SPDX-License-Identifier: Elastic-2.0

package usagestore_test

import (
	"testing"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/ostendorf-cloud/windkraft/internal/usagereview"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// merge seeds a merge check of a task with its line counts.
func (w *world) merge(task, action, url string, added, removed int, finishedAt time.Time) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.t.Context(), `INSERT INTO checks (task_id, runner_id, step_key, action, state, timeout_seconds, outcome, finished_at,
		merged_pull_request_url, lines_added, lines_removed)
		VALUES ($1, $2, 'merge', $3, 'finished', 60, 'ok', $4, $5, $6, $7)`, w.tasks[task], w.runner, action, finishedAt, url, added, removed); err != nil {
		w.t.Fatalf("seed merge: %v", err)
	}
}

// opinionRun seeds a run of an opinion round of a task.
func (w *world) opinionRun(task string, endedAt time.Time, tokens int64) {
	w.t.Helper()
	round := w.insert(`INSERT INTO opinion_rounds (task_id, by_orchestrator, subject, state) VALUES ($1, true, 's', 'done') RETURNING id`, w.tasks[task])
	job := w.insert(`INSERT INTO opinion_jobs (round_id, kind, number, state) VALUES ($1, 'opinion', 1, 'succeeded') RETURNING id`, round)
	session := w.insert(`INSERT INTO sessions (opinion_job_id, step_key, step_name, runner_id, account, agent_type, model)
		VALUES ($1, 'opinion', 'Opinion', $2, 'p', 'claude', 'm') RETURNING id`, job, w.runner)
	w.insert(`INSERT INTO runs (session_id, attempt, state, ended_at, account, usage_input_tokens,usage_requests,usage_output_tokens,usage_cache_read_tokens,usage_cache_creation_tokens)
		VALUES ($1, 1, 'succeeded', $2, 'acc1', $3,1,0,0,0) RETURNING id`, session, endedAt, tokens)
}

func TestReportMergedChanges(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	store := usagestore.New(w.pool)
	// Every run of u uses 30 tokens of cache next to its input and output.
	run := func(project, task, account string, endedAt time.Time, tokens int64) {
		w.run(runSpec{project: project, task: task, account: account, model: "m", endedAt: endedAt, usage: u(1, tokens-30, 0, 1)})
	}
	d1, d2 := at(2026, 12, 1, 10, 0), at(2026, 12, 2, 10, 0)
	// One: a run before the range, one of an opinion round, one on another
	// account. Its pull request was seen by two checks and counts once.
	run("p", "one", "acc1", at(2026, 11, 1, 10, 0), 1000)
	run("p", "one", "acc2", d1, 200)
	w.opinionRun("one", d1, 50)
	w.merge("one", "wait_for_merge", "u1", 10, 1, d1)
	w.merge("one", "merge_pull_request", "u1", 10, 1, d1.Add(time.Hour))
	// Two: two pull requests on two days. It counts once, on the second day.
	run("q", "two", "acc1", d1, 500)
	w.merge("two", "merge_pull_request", "u2", 100, 20, d1)
	w.merge("two", "merge_pull_request", "u3", 7, 3, d2)
	// Three merged without line counts, four reported no tokens, five never merged.
	run("p", "three", "acc1", d1, 9000)
	w.check("three", "merge_pull_request", "ok", d1)
	w.run(runSpec{project: "p", task: "four", account: "acc1", model: "m", endedAt: d1})
	w.merge("four", "merge_pull_request", "u4", 999, 999, d1)
	run("p", "five", "acc1", d1, 7000)

	one := usagestore.Changes{Tasks: 1, LinesAdded: 10, LinesRemoved: 1, Tokens: 1250}
	two := usagestore.Changes{Tasks: 1, LinesAdded: 107, LinesRemoved: 23, Tokens: 500}
	total := usagestore.Changes{Tasks: 2, LinesAdded: 117, LinesRemoved: 24, Tokens: 1750}
	from, to := day(12, 1), day(12, 4)

	for _, group := range []usagestore.Group{usagestore.GroupNone, usagestore.GroupProject} {
		rep, err := store.Report(t.Context(), from, to, group, usagestore.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(total, rep.Changes); diff != "" {
			t.Errorf("total by %q (-want +got):\n%s", group, diff)
		}
		if rep.Merged != 4 {
			t.Errorf("merged = %d, want 4", rep.Merged)
		}
		got := map[string]usagestore.Changes{}
		for _, r := range rep.Rows {
			if r.Changes == nil {
				t.Fatalf("row %+v has no changes", r)
			}
			if r.Changes.Tasks > 0 {
				got[r.Day.Format(time.DateOnly)+" "+r.Label] = *r.Changes
			}
		}
		want := map[string]usagestore.Changes{"2026-12-01 ": one, "2026-12-02 ": two}
		if group == usagestore.GroupProject {
			want = map[string]usagestore.Changes{"2026-12-01 p": one, "2026-12-02 q": two}
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("rows by %q (-want +got):\n%s", group, diff)
		}

		ser, err := store.Series(t.Context(), from, to, usagestore.Bucket1d, group, usagestore.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		sum := usagestore.Changes{}
		for _, p := range ser.Points {
			sum.Tasks += p.Changes.Tasks
			sum.LinesAdded += p.Changes.LinesAdded
			sum.LinesRemoved += p.Changes.LinesRemoved
			sum.Tokens += p.Changes.Tokens
		}
		if sum != total || ser.Changes != total {
			t.Errorf("series by %q: points %+v, total %+v", group, sum, ser.Changes)
		}
	}

	rep, err := store.Report(t.Context(), from, to, usagestore.GroupModel, usagestore.Filter{})
	if err != nil || rep.Changes != total {
		t.Errorf("by model = %+v, %v", rep.Changes, err)
	}
	for _, r := range rep.Rows {
		if r.Changes != nil {
			t.Errorf("row by model has changes: %+v", r)
		}
	}
	// The account chooses the tasks. All their tokens count.
	acc2 := "acc2"
	rep, err = store.Report(t.Context(), from, to, usagestore.GroupNone, usagestore.Filter{Account: &acc2})
	if err != nil || rep.Changes != one {
		t.Errorf("account filter = %+v, %v, want %+v", rep.Changes, err, one)
	}
	q := w.projects["q"]
	rep, err = store.Report(t.Context(), from, to, usagestore.GroupNone, usagestore.Filter{ProjectID: &q})
	if err != nil || rep.Changes != two {
		t.Errorf("project filter = %+v, %v, want %+v", rep.Changes, err, two)
	}
}

// The sums of a project over the range add up the merges and the changed lines
// of its days. The other groups have neither.
func TestGroupsAddUpTheMerges(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	store := usagestore.New(w.pool)
	d1, d2 := at(2026, 12, 1, 10, 0), at(2026, 12, 2, 10, 0)
	for _, m := range []struct {
		task, url      string
		day            time.Time
		added, removed int
		tokens         int64
	}{
		{"one", "u1", d1, 10, 1, 100},
		{"two", "u2", d2, 200, 30, 2000},
	} {
		w.run(runSpec{project: "p", task: m.task, account: "acc1", model: "m", endedAt: m.day, usage: u(1, m.tokens-30, 0, 1)})
		w.merge(m.task, "merge_pull_request", m.url, m.added, m.removed, m.day)
	}

	type sums struct {
		Key     string
		Merged  int64
		Changes usagestore.Changes
	}
	want := []sums{{
		Key: w.projects["p"].String(), Merged: 2,
		Changes: usagestore.Changes{Tasks: 2, LinesAdded: 210, LinesRemoved: 31, Tokens: 2100},
	}}
	from, to := day(12, 1), day(12, 3)
	for _, group := range []usagestore.Group{usagestore.GroupProject, usagestore.GroupModel} {
		rep, err := store.Report(t.Context(), from, to, group, usagestore.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		ser, err := store.Series(t.Context(), from, to, usagestore.Bucket1d, group, usagestore.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		for name, groups := range map[string][]usagestore.GroupSums{"report": rep.Groups, "series": ser.Groups} {
			if group == usagestore.GroupModel {
				if len(groups) != 1 || groups[0].Merged != nil || groups[0].Changes != nil {
					t.Errorf("%s by model = %+v, want one group without merges", name, groups)
				}
				continue
			}
			got := []sums{}
			for _, g := range groups {
				if g.Merged == nil || g.Changes == nil {
					t.Fatalf("%s group without merges: %+v", name, g)
				}
				got = append(got, sums{g.Key, *g.Merged, *g.Changes})
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("%s by project (-want +got):\n%s", name, diff)
			}
		}
	}
}

func TestSummaryThroughMerge(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	store := usagestore.New(w.pool)
	from := day(12, 1)
	run := func(task, state string, when time.Time, n int64) {
		w.run(runSpec{task: task, project: "p", state: state, account: "acc1", model: "m", endedAt: when, usage: u(1, n-30, 0, 1)})
	}
	run("one", "failed", from.Add(-time.Hour), 100)
	run("one", "succeeded", from, 200)
	w.opinionRun("one", from, 50)
	run("other", "succeeded", from, 500)
	run("one", "succeeded", from.Add(time.Hour), 800)
	w.merge("one", "merge_pull_request", "first", 1, 2, from)
	w.merge("one", "wait_for_merge", "first", 1, 2, from.Add(2*time.Hour))
	p := gen.GetUsageSummaryParams{From: from, To: from.Add(24 * time.Hour)}
	got, err := store.Summary(t.Context(), p, p.To)
	if err != nil {
		t.Fatal(err)
	}
	c := got.Merges.Current
	if c.Eligible != 1 || c.Measured != 1 || c.Average == nil || *c.Average != 350 || got.Runs != 4 {
		t.Fatalf("summary %+v", got)
	}
	date := openapi_types.Date{Time: from}
	h := usagestore.NewHandlers(store, func() time.Time { return p.To })
	response, err := h.GetUsage(t.Context(), gen.GetUsageRequestObject{Params: gen.GetUsageParams{From: &date, To: &date}})
	rep, ok := response.(gen.GetUsage200JSONResponse)
	if err != nil || !ok || rep.Averages == nil || rep.Averages.TokensPerMergedPullRequest == nil || *rep.Averages.TokensPerMergedPullRequest != 1550 {
		t.Fatalf("period %+v %v", response, err)
	}
}

func TestSummaryCoverageAndCutoffs(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	store := usagestore.New(w.pool)
	from := day(12, 1)
	to := day(12, 2)
	ctx := t.Context()
	run := func(task, account string, at time.Time, n int64) {
		w.run(runSpec{project: "p", task: task, account: account, model: "m", stepKey: "review", endedAt: at, usage: &usageSpec{requests: 1, in: n}})
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := w.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	run("one", "acc1", from.Add(-24*time.Hour), 100)
	w.merge("one", "merge_pull_request", "first", 0, 0, from.Add(-24*time.Hour))
	run("one", "acc1", from, 200)
	w.check("one", "wait_for_merge", "ok", from)
	exec("UPDATE checks SET merge_url_without_lines='second' WHERE task_id=$1 AND finished_at=$2", w.tasks["one"], from)
	w.merge("one", "wait_for_merge", "second", 0, 0, from.Add(time.Hour))
	w.merge("one", "wait_for_merge", "third", 0, 0, to)
	run("mixed", "acc1", from, 50)
	run("mixed", "acc2", from, 80)
	run("zero", "acc1", from, 0)
	w.run(runSpec{project: "p", task: "unknown", account: "acc1", model: "m", stepKey: "review", endedAt: from})
	w.check("unknown", "wait_for_merge", "ok", from)
	exec("UPDATE tasks SET state='done',state_changed_at=$1 WHERE id<>$2", from, w.tasks["one"])
	revision := w.insert("INSERT INTO workflow_revisions (workflow_id, number, document) VALUES ($1,1,'{}') RETURNING id", w.workflow)
	exec("UPDATE tasks SET workflow_revision_id=$1 WHERE id=$2", revision, w.tasks["one"])
	p := gen.GetUsageSummaryParams{From: from, To: to}
	summary := func() gen.UsageSummary {
		t.Helper()
		got, err := store.Summary(ctx, p, to)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := summary()
	if c := got.Tasks.Current; c.Eligible != 3 || c.Measured != 1 || c.Average == nil || *c.Average != 0 || got.Unidentified != 1 {
		t.Errorf("coverage %+v", got)
	}
	if m := got.Merges; m.Current.Eligible != 1 || m.Current.Input != 200 || m.Previous.Input != 100 || m.ChangePercent == nil || *m.ChangePercent != 100 {
		t.Errorf("merges %+v", m)
	}
	project, step, provider, account := w.projects["p"], "review", "acc1/claude", "acc1"
	p.Workflow, p.Project, p.Provider, p.Account, p.Step = &w.workflow, &project, &provider, &account, &step
	if got := summary(); got.Runs != 1 || got.Tasks.Current.Eligible != 0 || got.Merges.Current.Input != 200 || got.Unidentified != 0 {
		t.Errorf("filtered %+v", got)
	}
	step = "build"
	if got := summary(); got.Merges.Current.Eligible != 0 || got.Runs != 0 {
		t.Errorf("unmatched %+v", got)
	}
}

func TestSummaryRanksOnceAndRejectsPaths(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	store := usagestore.New(w.pool)
	from := day(12, 1)
	w.run(runSpec{project: "p", account: "acc1", model: "m", endedAt: from})
	var id uuid.UUID
	if err := w.pool.QueryRow(t.Context(), "SELECT id FROM runs").Scan(&id); err != nil {
		t.Fatal(err)
	}
	reading := wire.Reading{Commands: map[string]wire.CommandStats{"files": {Count: 2, Measured: 2, Bytes: 200, Largest: 120}, "git": {Count: 1, Measured: 1, Bytes: 0}}}
	reading.Expected = []string{"/private/path"}
	invalid, err := store.RecordContext(t.Context(), id, wire.RunContext{Reading: &reading})
	if err != nil || len(invalid) != 1 || invalid[0] != "reading_stats" {
		t.Fatalf("invalid %v %v", invalid, err)
	}
	reading.Expected = nil
	for _, c := range []wire.RunContext{{Reading: &reading}, {Reading: &reading}, {}} {
		if invalid, err := store.RecordContext(t.Context(), id, c); err != nil || len(invalid) != 0 {
			t.Fatalf("record %v %v", invalid, err)
		}
	}
	s, err := store.Summary(t.Context(), gen.GetUsageSummaryParams{From: from, To: day(12, 2)}, day(12, 2))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Largest) != 2 || s.Largest[0].RunId != id || s.Largest[0].Bytes != 120 || s.Largest[1].Bytes != 0 || s.Reading[0].Bytes != 200 || s.Reading[0].Commands != 3 {
		t.Errorf("reading %+v", s)
	}
}

func TestSummarySeparateProviders(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	store := usagestore.New(w.pool)
	from := day(12, 1)
	p := gen.GetUsageSummaryParams{From: from, To: from.Add(24 * time.Hour)}
	add := func(name, agent string, when time.Time, n int64) {
		t.Helper()
		w.run(runSpec{task: name, project: "p", agentType: agent, account: "acc1", model: "m", endedAt: when, usage: &usageSpec{requests: 1, in: n}})
		if _, err := w.pool.Exec(t.Context(), "UPDATE tasks SET state='done',state_changed_at=$1 WHERE id=$2", when, w.tasks[name]); err != nil {
			t.Fatal(err)
		}
	}
	read := func() gen.OutcomeUsage {
		t.Helper()
		got, err := store.Summary(t.Context(), p, p.To)
		if err != nil {
			t.Fatal(err)
		}
		return got.Tasks
	}
	add("old", "claude", from.Add(-time.Hour), 100)
	add("first", "codex", from, 900)
	if g := read(); g.ChangePercent != nil || g.Current.Input != 900 || g.Previous.Input != 100 {
		t.Fatalf("provider switch %+v", g)
	}
	add("second", "claude", from, 100)
	if g := read().Current; g.Eligible != 2 || g.Measured != 0 || g.Average != nil || g.Input != 0 {
		t.Fatalf("mixed %+v", g)
	}
	for key, n := range map[string]int64{"acc1/claude": 100, "acc1/codex": 900} {
		p.Provider = &key
		if g := read(); g.Current.Eligible != 1 || g.Current.Measured != 1 || g.Current.Input != n || (g.ChangePercent != nil) != (n == 100) {
			t.Fatalf("%s %+v", key, g)
		}
	}
}

func TestReviewAndSummaryNoticeHistory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	end := day(12, 22)
	from := end.AddDate(0, 0, -7)
	p := gen.GetUsageSummaryParams{From: from, To: end}
	for _, step := range []string{"z", "f", "e", "d", "c", "b", "a"} {
		for i := range 10 {
			if step == "a" && i == 9 {
				continue
			}
			for at, n := range map[time.Time]int64{from.Add(-time.Hour): 10000, from: 30000} {
				w.run(runSpec{project: "p", account: "acc1", model: "m", stepKey: step, endedAt: at, usage: &usageSpec{requests: 1, in: n}})
			}
		}
	}
	store := usagestore.New(w.pool)
	input := usagereview.NewInput(w.pool, 90*24*time.Hour)
	for _, want := range [][]string{{"b", "c", "d", "e", "f"}, {}} {
		page, err := store.Summary(t.Context(), p, end)
		if err != nil {
			t.Fatal(err)
		}
		numbers, err := input.Numbers(t.Context(), p.From, p.To)
		if err != nil || numbers.Summary == nil {
			t.Fatalf("review %v", err)
		}
		if diff := cmp.Diff(page.Notices, numbers.Summary.Notices); diff != "" {
			t.Fatal(diff)
		}
		got := []string{}
		for _, notice := range page.Notices {
			got = append(got, notice.Step)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatal(diff)
		}
		end = end.AddDate(0, 0, 14)
		p.From, p.To = end.AddDate(0, 0, -7), end
	}
}
