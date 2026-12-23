// SPDX-License-Identifier: Elastic-2.0

package activity_test

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// runner returns the runner of the name, which run creates.
func (w *world) runner(name string) uuid.UUID {
	w.t.Helper()
	if id, ok := w.runners[name]; ok {
		return id
	}
	id := w.insert(`INSERT INTO runners (name, enabled, token_hash) VALUES ($1::text, true, sha256(convert_to($1::text, 'UTF8'))) RETURNING id`, name)
	w.runners[name] = id
	return id
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// task adds a task that waits for no run yet.
func (w *world) newTask(state string, project uuid.UUID) uuid.UUID {
	w.t.Helper()
	return w.insert(`INSERT INTO tasks (project_id, title, state, step_key, step_status, attention_reason, created_by, created_at, state_changed_at)
		VALUES ($1, 't', $2::text, CASE WHEN $2::text = 'active' THEN 'build' END, CASE WHEN $2::text = 'active' THEN 'waiting' END,
		        CASE WHEN $2::text = 'needs_attention' THEN 'stopped' END, 'agent', $3, $3) RETURNING id`, project, state, at(0))
}

// stay adds a stay of a task in minutes of the first day; to -1 leaves it open.
func (w *world) stay(task uuid.UUID, state, status, audience, reason string, from, to int) {
	w.t.Helper()
	var end any
	if to >= 0 {
		end = at(to)
	}
	w.insert(`INSERT INTO task_stays (task_id, state, step_status, audience, reason, started_at, ended_at, created_at)
		VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6, $7, $6) RETURNING id`, task, state, status, audience, reason, at(from), end)
}

func (w *world) waiting(task uuid.UUID, reason string, from, to int) {
	w.t.Helper()
	w.stay(task, "active", "waiting", "", reason, from, to)
}

func (w *world) taskActivity(now int, p gen.GetTaskActivityParams) gen.TaskActivity {
	w.t.Helper()
	res, err := w.handlers(at(now)).GetTaskActivity(w.t.Context(), gen.GetTaskActivityRequestObject{Params: p})
	if err != nil {
		w.t.Fatalf("GetTaskActivity: %v", err)
	}
	return gen.TaskActivity(res.(gen.GetTaskActivity200JSONResponse))
}

func taskSpan(from, to int) gen.GetTaskActivityParams {
	return gen.GetTaskActivityParams{From: at(from), To: at(to)}
}

func taskPoints(points []gen.TaskActivityPoint) []string {
	out := []string{}
	for _, p := range points {
		out = append(out, fmt.Sprintf("%d %s/%s %.3g", int(p.Start.Sub(t0).Minutes()), p.Kind, p.Reason, p.Average))
	}
	return out
}

// engineReasons reads the reason constants of internal/engine, so that a new one
// fails the test until it is placed in a kind.
func engineReasons(t *testing.T) []string {
	t.Helper()
	var out []string
	files, err := filepath.Glob("../engine/*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, s := range g.Specs {
				v := s.(*ast.ValueSpec)
				if id, ok := v.Type.(*ast.Ident); !ok || id.Name != "Reason" {
					continue
				}
				value, err := strconv.Unquote(v.Values[0].(*ast.BasicLit).Value)
				if err != nil {
					t.Fatal(err)
				}
				out = append(out, value)
			}
		}
	}
	return out
}

func TestEveryReasonHasItsKind(t *testing.T) {
	want := map[string]gen.TaskActivityKind{
		"no_slot": "runner", "runner_refused": "runner", "runner_not_ready": "runner", "no_runner": "runner",
		"limit_pause": "limit", "below_reserve": "limit", "budget_spent": "limit", "dependency": "dependency",
		"scheduler_paused": "other", "billing_unknown": "other", "api_without_budget": "other", "not_signed_in": "other",
		"sign_in_kind": "other", "public_project": "other", "same_family": "other",
	}
	reasons := engineReasons(t)
	if len(reasons) != len(want) {
		t.Errorf("internal/engine names %d reasons, the test places %d: %v", len(reasons), len(want), reasons)
	}
	w := newWorld(t)
	for _, reason := range append(reasons, "", "from_a_newer_version") {
		kind, known := want[reason]
		if !known {
			if reason != "" && reason != "from_a_newer_version" {
				t.Errorf("reason %q has no kind", reason)
			}
			kind = "other"
		}
		task := w.newTask("active", w.project)
		w.waiting(task, reason, 0, -1)
		got := w.taskActivity(60, taskSpan(0, 60))
		if diff := cmp.Diff([]string{fmt.Sprintf("0 %s/%s 1", kind, reason)}, taskPoints(got.Points)); diff != "" {
			t.Errorf("%q (-want +got):\n%s", reason, diff)
		}
		if _, err := w.pool.Exec(t.Context(), "DELETE FROM task_stays"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOpenTasksOverTime(t *testing.T) {
	w := newWorld(t)
	// The history starts at minute 30.
	first := w.newTask("active", w.project)
	w.waiting(first, "no_slot", 30, 90)
	w.stay(first, "active", "running", "", "", 90, 150)
	w.stay(first, "active", "checking", "", "", 150, -1)
	second := w.newTask("needs_attention", w.project)
	w.stay(second, "needs_attention", "", "person", "", 60, 120)
	w.stay(second, "active", "waiting_for_person", "", "", 120, -1)
	third := w.newTask("backlog", w.project)
	w.stay(third, "backlog", "", "", "", 60, -1)

	got := w.taskActivity(180, taskSpan(0, 240))
	want := []string{
		"0 runner/no_slot 1", // Only the recorded half of the bucket counts.
		"60 person/ 1", "60 runner/no_slot 0.5", "60 running/ 0.5",
		"120 checking/ 0.5", "120 other/no_audience 1", "120 running/ 0.5",
	}
	if diff := cmp.Diff(want, taskPoints(got.Points)); diff != "" {
		t.Errorf("points (-want +got):\n%s", diff)
	}
	if got.RecordedFrom == nil || !got.RecordedFrom.Equal(at(30)) {
		t.Errorf("recorded from %v", got.RecordedFrom)
	}

	// The kinds add up to the open tasks of each bucket, over the recorded time.
	sums := map[int]float64{}
	for _, p := range got.Points {
		sums[int(p.Start.Sub(t0).Minutes())] += p.Average
	}
	if diff := cmp.Diff(map[int]float64{0: 1, 60: 2, 120: 2}, sums); diff != "" {
		t.Errorf("sums (-want +got):\n%s", diff)
	}

	// Another project has none.
	other := w.insert(`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'q', 'https://github.com/o/q', workflow_id FROM projects LIMIT 1 RETURNING id`)
	p := taskSpan(0, 240)
	p.Project = &other
	if got := w.taskActivity(180, p); len(got.Points) != 0 {
		t.Errorf("points of another project: %v", taskPoints(got.Points))
	}
}

func waits(a gen.ActivityWaits) string {
	f := func(v *float64) string {
		if v == nil {
			return "-"
		}
		return fmt.Sprintf("%g", *v/60)
	}
	return fmt.Sprintf("n=%d median=%s slow=%s open=%d oldest=%s", a.Count, f(a.MedianSeconds), f(a.SlowestTenthSeconds), a.Open, f(a.OldestOpenSeconds))
}

func TestWaits(t *testing.T) {
	w := newWorld(t)
	none := w.taskActivity(300, taskSpan(0, 300))
	if got := waits(none.Waits.Runner); got != "n=0 median=- slow=- open=0 oldest=-" {
		t.Errorf("no wait: %s", got)
	}

	// Split by reasons, with time on a dependency that does not count: 10 + 20.
	split := w.newTask("active", w.project)
	w.waiting(split, "", 100, 110)
	w.waiting(split, "dependency", 110, 150)
	w.waiting(split, "no_slot", 150, 170)
	w.stay(split, "active", "running", "", "", 170, -1)
	got := w.taskActivity(300, taskSpan(0, 300))
	if s := waits(got.Waits.Runner); s != "n=1 median=30 slow=30 open=0 oldest=-" {
		t.Errorf("one wait: %s", s)
	}

	// A start at once, a visit that began before the range, one still open and
	// one that another reason holds.
	quick := w.newTask("active", w.project)
	w.waiting(quick, "", 120, 120)
	w.stay(quick, "active", "running", "", "", 120, -1)
	early := w.newTask("active", w.project)
	w.waiting(early, "no_slot", 0, 210)
	w.stay(early, "active", "running", "", "", 210, -1)
	open := w.newTask("active", w.project)
	w.waiting(open, "no_runner", 240, -1)
	held := w.newTask("active", w.project)
	w.waiting(held, "dependency", 200, -1)
	person := w.newTask("active", w.project)
	w.stay(person, "needs_attention", "", "orchestrator", "", 100, 130)
	w.stay(person, "active", "waiting_for_person", "person", "", 130, 190)

	got = w.taskActivity(300, taskSpan(90, 300))
	for name, c := range map[string][2]string{
		"runner":       {waits(got.Waits.Runner), "n=3 median=30 slow=210 open=1 oldest=60"},
		"person":       {waits(got.Waits.Person), "n=1 median=60 slow=60 open=0 oldest=-"},
		"orchestrator": {waits(got.Waits.Orchestrator), "n=1 median=30 slow=30 open=0 oldest=-"},
	} {
		if c[0] != c[1] {
			t.Errorf("%s: %s, want %s", name, c[0], c[1])
		}
	}
}

// After a step back of the clock, stays start at the same time and their ids do
// not tell which came last. The open one did.
func TestAnOpenWaitStaysOneWaitWhenTheClockStepsBack(t *testing.T) {
	w := newWorld(t)
	task := w.newTask("active", w.project)
	// The open stay is written first, so it has the lower id.
	w.waiting(task, "no_slot", 100, -1)
	w.waiting(task, "no_runner", 100, 100)

	got := w.taskActivity(300, taskSpan(0, 300))
	if s := waits(got.Waits.Runner); s != "n=0 median=- slow=- open=1 oldest=200" {
		t.Errorf("waits: %s", s)
	}
}

func TestStartToDoneAndDays(t *testing.T) {
	w := newWorld(t)
	done := func(state string, changed string) uuid.UUID {
		return w.insert(`INSERT INTO tasks (project_id, title, state, created_by, created_at, state_changed_at)
			VALUES ($1, 't', $2, 'agent', '2026-03-28 12:00Z', $3) RETURNING id`, w.project, state, changed)
	}
	// 23:30 in Berlin on the day the clocks change, 2026-03-29.
	late := done("done", "2026-03-29 21:30Z")
	done("canceled", "2026-03-29 22:30Z") // 00:30 of the next day in Berlin.
	w.runner("alpha")
	session := w.insert(`INSERT INTO sessions (task_id, step_key, step_name, runner_id, agent_type, model)
		VALUES ($1, 'build', 'Build', (SELECT id FROM runners WHERE name = 'alpha'), 'claude', '') RETURNING id`, late)
	w.insert(`INSERT INTO runs (session_id, attempt, state, created_at, ended_at) VALUES ($1, 1, 'succeeded', '2026-03-29 20:30Z', '2026-03-29 21:00Z') RETURNING id`, session)

	zone := "Europe/Berlin"
	p := gen.GetTaskActivityParams{From: mustTime(t, "2026-03-28T23:00:00Z"), To: mustTime(t, "2026-03-30T22:00:00Z"), TimeZone: &zone}
	res, err := w.handlers(mustTime(t, "2026-03-31T00:00:00Z")).GetTaskActivity(t.Context(), gen.GetTaskActivityRequestObject{Params: p})
	if err != nil {
		t.Fatal(err)
	}
	got := gen.TaskActivity(res.(gen.GetTaskActivity200JSONResponse))
	var days []string
	for _, d := range got.Days {
		days = append(days, fmt.Sprintf("%s %d %d %d", d.Date.Format("01-02"), d.Opened, d.Done, d.Canceled))
	}
	if diff := cmp.Diff([]string{"03-29 0 1 0", "03-30 0 0 1"}, days); diff != "" {
		t.Errorf("days (-want +got):\n%s", diff)
	}
	if got.StartToDone.Count != 1 || *got.StartToDone.MedianSeconds != 3600 {
		t.Errorf("start to done: %+v", got.StartToDone)
	}

	today, err := w.handlers(mustTime(t, "2026-03-29T21:45:00Z")).GetActivityToday(t.Context(),
		gen.GetActivityTodayRequestObject{Params: gen.GetActivityTodayParams{TimeZone: &zone}})
	if err != nil {
		t.Fatal(err)
	}
	if c := today.(gen.GetActivityToday200JSONResponse); c.Closed.Done != 1 || c.Closed.Canceled != 0 || c.Date.Format("2006-01-02") != "2026-03-29" {
		t.Errorf("today: %+v", c)
	}

	unknown := "Mars/Olympus"
	_, err = w.handlers(at(0)).GetActivityToday(t.Context(), gen.GetActivityTodayRequestObject{Params: gen.GetActivityTodayParams{TimeZone: &unknown}})
	var pe *problem.Error
	if !errors.As(err, &pe) || len(pe.Fields) != 1 || pe.Fields[0].Field != "time_zone" {
		t.Errorf("unknown zone: %v", err)
	}
}

func TestTodayAddsUp(t *testing.T) {
	w := newWorld(t)
	for _, s := range []struct{ state, status, audience, reason string }{
		{"active", "running", "", ""},
		{"active", "checking", "", ""},
		{"active", "waiting", "", "no_slot"},
		{"active", "waiting", "", "limit_pause"},
		{"active", "waiting", "", "dependency"},
		{"active", "waiting_for_person", "person", ""},
		{"needs_attention", "", "orchestrator", ""},
		{"backlog", "", "", ""},
	} {
		task := w.insert(`INSERT INTO tasks (project_id, title, state, step_key, step_status, attention_reason, attention_audience, created_by)
			VALUES ($1, 't', $2::text, CASE WHEN $2::text = 'active' THEN 'build' END, NULLIF($3, ''),
			        CASE WHEN $2::text = 'needs_attention' THEN 'stopped' END, COALESCE(NULLIF($4, ''), 'orchestrator'), 'agent') RETURNING id`,
			w.project, s.state, s.status, s.audience)
		if s.reason != "" {
			w.waiting(task, s.reason, 0, -1)
		}
	}
	res, err := w.handlers(at(60)).GetActivityToday(t.Context(), gen.GetActivityTodayRequestObject{Params: gen.GetActivityTodayParams{}})
	if err != nil {
		t.Fatal(err)
	}
	got := gen.ActivityToday(res.(gen.GetActivityToday200JSONResponse))
	// newWorld has a task in the state new.
	if got.Open != 8 || got.Running != 2 || got.Backlog != 1 || got.Open != got.Running+got.Waiting.Total {
		t.Errorf("today: %+v", got)
	}
	if diff := cmp.Diff(gen.ActivityWaitingCounts{Total: 6, Runner: 1, Limit: 1, Dependency: 1, Person: 1, Orchestrator: 1, Other: 1}, got.Waiting); diff != "" {
		t.Errorf("waiting (-want +got):\n%s", diff)
	}
}

func (w *world) sample(runner uuid.UUID, minute int, cpu, used, total any) {
	w.t.Helper()
	w.insert(`INSERT INTO runner_samples (runner_id, sampled_at, cpu_percent, memory_used_bytes, memory_total_bytes)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`, runner, at(minute), cpu, used, total)
}

func (w *world) slots(runner uuid.UUID, minute, n int, enabled bool) {
	w.t.Helper()
	w.insert(`INSERT INTO runner_slot_changes (runner_id, agent_type, slots, enabled, changed_at)
		VALUES ($1, 'claude', $2, $3, $4) RETURNING id`, runner, n, enabled, at(minute))
}

func (w *world) reading(account uuid.UUID, window string, left int, first, last int, reset any) {
	w.t.Helper()
	w.insert(`INSERT INTO provider_limit_readings (account_id, "window", left_percent, resets_at, first_observed_at, last_observed_at)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, account, window, left, reset, at(first), at(last))
}

func (w *world) account(name string) uuid.UUID {
	w.t.Helper()
	return w.insert(`INSERT INTO provider_accounts (name, family, billing) VALUES ($1, 'anthropic', 'subscription') RETURNING id`, name)
}

func TestResources(t *testing.T) {
	w := newWorld(t)
	runner := w.runner("alpha")
	task := w.newTask("active", w.project)
	w.waiting(task, "no_slot", 0, -1)
	w.sample(runner, 10, 20.0, 1, 4)
	w.sample(runner, 20, 40.0, 3, 4)
	// The bucket from 60 to 120 has no sample.
	w.sample(runner, 130, nil, nil, nil)
	w.slots(runner, 0, 2, true)
	w.slots(runner, 90, 3, true)
	w.slots(runner, 130, 3, false)
	a := w.account("a")
	w.reading(a, "five_hour", 80, 0, 10, nil)
	w.reading(a, "week", 30, 0, 10, at(60))
	w.reading(a, "five_hour", 50, 60, 70, nil)

	res, err := w.handlers(at(600)).GetResourceActivity(t.Context(), gen.GetResourceActivityRequestObject{
		Params: gen.GetResourceActivityParams{From: at(0), To: at(600)},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := gen.ResourceActivity(res.(gen.GetResourceActivity200JSONResponse))
	var load []string
	for _, p := range got.Runners[0].Points[:3] {
		load = append(load, fmt.Sprintf("%d %s %s %s", int(p.Start.Sub(t0).Minutes()), num(p.CpuPercent), num(p.MemoryPercent), num(p.Slots)))
	}
	if diff := cmp.Diff([]string{"0 30 50 2", "60 - - 3", "120 - - 0"}, load); diff != "" {
		t.Errorf("load (-want +got):\n%s", diff)
	}
	var quota []string
	for _, p := range got.Accounts[0].Points {
		quota = append(quota, fmt.Sprintf("%d %d %s", int(p.Start.Sub(t0).Minutes()), p.LeftPercent, p.Window))
	}
	// The week is the lowest until its reset. The last reading holds for 6 hours
	// after it was seen, so until minute 430.
	want := []string{"0 30 week"}
	for m := 60; m < 430; m += 60 {
		want = append(want, fmt.Sprintf("%d 50 five_hour", m))
	}
	if diff := cmp.Diff(want, quota); diff != "" {
		t.Errorf("quota (-want +got):\n%s", diff)
	}
}

func num[T any](v *T) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprint(*v)
}

// The reading end to end: every slot is taken while tasks wait, and the host
// has room.
func TestReadingFromTheDatabase(t *testing.T) {
	w := newWorld(t)
	runner := w.runner("alpha")
	w.slots(runner, 0, 1, true)
	w.run(run{from: at(0)})
	for i := range 5 {
		task := w.newTask("active", w.project)
		w.waiting(task, "no_slot", 10*i, 10*i+20)
		w.stay(task, "active", "running", "", "", 10*i+20, -1)
	}
	for m := 0; m < 480; m += 10 {
		w.sample(runner, m, 30.0, 1, 4)
	}
	read := func() []gen.ActivityFinding {
		res, err := w.handlers(at(480)).GetActivityReading(t.Context(), gen.GetActivityReadingRequestObject{
			Params: gen.GetActivityReadingParams{From: at(0), To: at(480)},
		})
		if err != nil {
			t.Fatal(err)
		}
		return res.(gen.GetActivityReading200JSONResponse).Findings
	}
	got := read()
	if len(got) != 1 || got[0].Key != gen.ActivityFindingKeyMoreSlots || *got[0].MedianSeconds != 1200 || *got[0].FullShare != 1 {
		t.Errorf("findings: %+v", got)
	}

	// With every slot at 0 the reported load still counts.
	w.slots(runner, 0, 0, true)
	got = read()
	if len(got) != 1 || got[0].Key != gen.ActivityFindingKeyMoreSlots {
		t.Errorf("findings without a slot: %+v", got)
	}
}

func (w *world) limits(now int, p gen.GetLimitActivityParams) ([]string, error) {
	w.t.Helper()
	res, err := w.handlers(at(now)).GetLimitActivity(w.t.Context(), gen.GetLimitActivityRequestObject{Params: p})
	if err != nil {
		return nil, err
	}
	minute := func(v time.Time) int { return int(v.Sub(t0).Minutes()) }
	out := []string{}
	for _, a := range res.(gen.GetLimitActivity200JSONResponse).Accounts {
		for _, window := range a.Windows {
			for _, s := range window.Spans {
				reset := "-"
				if s.ResetsAt != nil {
					reset = strconv.Itoa(minute(*s.ResetsAt))
				}
				out = append(out, fmt.Sprintf("%s %s %d-%d %d%% %s", a.Account, window.Window, minute(s.From), minute(s.To), s.LeftPercent, reset))
			}
		}
	}
	return out, nil
}

func TestLimitHistory(t *testing.T) {
	w := newWorld(t)
	a, b := w.account("a"), w.account("b")
	// A value that began before the range, and one that ends at its reset.
	w.reading(a, "week", 40, -30, 50, at(100))
	w.reading(a, "week", 100, 120, 130, at(10_000))
	// The next reading ends the one before it.
	w.reading(a, "five_hour", 80, 0, 20, nil)
	w.reading(a, "five_hour", 70, 30, 40, nil)
	// b holds for 6 hours after it was last seen, then nothing is known, and
	// the last one ends now.
	w.reading(b, "week", 60, 0, 10, nil)
	w.reading(b, "week", 50, 500, 510, nil)

	everything := gen.GetLimitActivityParams{From: at(0), To: at(1000)}
	got, err := w.limits(600, everything)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"a five_hour 0-30 80% -", "a five_hour 30-400 70% -",
		"a week 0-100 40% 100", "a week 120-490 100% 10000",
		"b week 0-370 60% -", "b week 500-600 50% -",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("spans (-want +got):\n%s", diff)
	}

	account, window := "a", "week"
	narrowed := everything
	narrowed.Account, narrowed.Window = &account, &window
	got, err = w.limits(600, narrowed)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want[2:4], got); diff != "" {
		t.Errorf("narrowed spans (-want +got):\n%s", diff)
	}

	for name, p := range map[string]gen.GetLimitActivityParams{
		"empty": {From: at(10), To: at(10)},
		"long":  {From: at(0), To: at(367 * 24 * 60)},
	} {
		var invalid *problem.Error
		if _, err := w.limits(600, p); !errors.As(err, &invalid) {
			t.Errorf("%s range: %v", name, err)
		}
	}
}
