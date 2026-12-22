// SPDX-License-Identifier: Elastic-2.0

package usagestore_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// world seeds projects, runners and runs for the report tests.
type world struct {
	t        *testing.T
	pool     *pgxpool.Pool
	workflow uuid.UUID
	projects map[string]uuid.UUID
	tasks    map[string]uuid.UUID
	runner   uuid.UUID
	attempt  int
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, pool: newPool(t), projects: map[string]uuid.UUID{}, tasks: map[string]uuid.UUID{}}
	w.workflow = w.insert(`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{}]}') RETURNING id`)
	return w
}

func (w *world) insert(sql string, args ...any) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.pool.QueryRow(w.t.Context(), sql, args...).Scan(&id); err != nil {
		w.t.Fatalf("seed %q: %v", sql, err)
	}
	return id
}

// runSpec describes a run to seed.
type runSpec struct {
	project, account, model string
	state                   string
	// startedAt is zero for a run that never started.
	startedAt, endedAt time.Time
	// task is another task of the project, stepKey and stepName name the step of the
	// session and agentType the agent. A run with a stepKey ends its session.
	task, stepKey, stepName, agentType string
	// usage is nil for a run that reported none.
	usage *usageSpec
}

type usageSpec struct {
	requests, costed, in, out, cacheRead, cacheWrite int64
	cost                                             int64
}

func (w *world) run(s runSpec) {
	w.t.Helper()
	if s.state == "" {
		s.state = "succeeded"
	}
	if s.agentType == "" {
		s.agentType = "claude"
	}
	if s.task == "" {
		s.task = s.project
	}
	if _, ok := w.projects[s.project]; !ok {
		w.projects[s.project] = w.insert(`INSERT INTO projects (name, repository_url, workflow_id) VALUES ($1, $2, $3) RETURNING id`,
			s.project, "https://github.com/o/"+s.project, w.workflow)
	}
	if _, ok := w.tasks[s.task]; !ok {
		w.tasks[s.task] = w.insert(`INSERT INTO tasks (project_id, title, state, created_by) VALUES ($1, $2, 'new', 'agent') RETURNING id`, w.projects[s.project], "Task "+s.task)
	}
	if w.runner == uuid.Nil {
		w.runner = w.insert(`INSERT INTO runners (name, enabled, token_hash) VALUES ('box', true, sha256('box'::bytea)) RETURNING id`)
	}
	w.attempt++
	stepKey, stepName := s.stepKey, s.stepName
	if stepKey == "" {
		stepKey = fmt.Sprintf("step%d", w.attempt)
	}
	if stepName == "" {
		stepName = "Implement"
	}
	session := w.insert(`INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model, ended)
		VALUES ($1, $2, $3, $4, 'p', $5, $6, $7) RETURNING id`,
		w.tasks[s.task], stepKey, stepName, w.runner, s.agentType, s.model, s.stepKey != "")
	var ended *time.Time
	if s.state != "starting" && s.state != "running" {
		ended = &s.endedAt
	}
	var started *time.Time
	if !s.startedAt.IsZero() {
		started = &s.startedAt
	}
	// The account that did the work is the one of the run.
	run := w.insert(`INSERT INTO runs (session_id, attempt, state, started_at, ended_at, account) VALUES ($1, 1, $2, $3, $4, NULLIF($5, '')) RETURNING id`, session, s.state, started, ended, s.account)
	if u := s.usage; u != nil {
		if _, err := w.pool.Exec(w.t.Context(), `UPDATE runs SET usage_requests = $2, usage_costed_requests = $3, usage_input_tokens = $4,
			usage_output_tokens = $5, usage_cache_read_tokens = $6, usage_cache_creation_tokens = $7, usage_cost_micros = $8 WHERE id = $1`,
			run, u.requests, u.costed, u.in, u.out, u.cacheRead, u.cacheWrite, u.cost); err != nil {
			w.t.Fatalf("seed usage: %v", err)
		}
	}
}

func day(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, time.UTC) }

func at(y int, m time.Month, d, h, minute int) time.Time {
	return time.Date(y, m, d, h, minute, 0, 0, time.UTC)
}

func u(requests, in, out, cost int64) *usageSpec {
	return &usageSpec{requests: requests, costed: requests, in: in, out: out, cacheRead: 10, cacheWrite: 20, cost: cost}
}

func seedReport(w *world) {
	w.run(runSpec{project: "alpha", account: "acc1", model: "m1", endedAt: at(2026, 12, 1, 10, 0), usage: u(2, 100, 50, 1_000_000)})
	w.run(runSpec{project: "alpha", account: "acc2", model: "m2", endedAt: at(2026, 12, 1, 23, 59), usage: u(1, 10, 5, 500_000)})
	w.run(runSpec{project: "beta", account: "acc1", model: "m1", endedAt: at(2026, 12, 2, 0, 0), usage: u(3, 30, 15, 250_000)})
	// Partial cost: one of two requests carries a cost.
	w.run(runSpec{project: "beta", account: "acc1", model: "m1", endedAt: at(2026, 12, 2, 8, 0), usage: &usageSpec{requests: 2, costed: 1, in: 4, out: 2, cost: 100_000}})
	// A run without usage counts as a run. Live runs and a run outside the range add nothing.
	w.run(runSpec{project: "alpha", account: "acc1", model: "m1", endedAt: at(2026, 12, 2, 9, 0)})
	w.run(runSpec{project: "alpha", account: "acc1", model: "m1", state: "running"})
	w.run(runSpec{project: "alpha", account: "acc1", model: "m1", endedAt: at(2026, 11, 30, 23, 59), usage: u(9, 9, 9, 9)})
}

func TestReportGroups(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	seedReport(w)
	store := usagestore.New(w.pool)
	from, to := day(12, 1), day(12, 3)

	type got struct {
		Day         string
		Key, Label  string
		Runs, Reqs  int64
		Costed      int64
		In, CostMic int64
	}
	rows := func(g usagestore.Group) []got {
		t.Helper()
		rep, err := store.Report(t.Context(), from, to, g, usagestore.Filter{})
		if err != nil {
			t.Fatalf("Report(%q): %v", g, err)
		}
		var out []got
		for _, r := range rep.Rows {
			out = append(out, got{r.Day.Format(time.DateOnly), r.Key, r.Label, r.Runs, r.Requests, r.CostedRequests, r.InputTokens, r.CostMicros})
		}
		return out
	}

	t.Run("by day", func(t *testing.T) {
		want := []got{
			{"2026-12-01", "", "", 2, 3, 3, 110, 1_500_000},
			{"2026-12-02", "", "", 3, 5, 4, 34, 350_000},
		}
		if d := cmp.Diff(want, rows(usagestore.GroupNone)); d != "" {
			t.Errorf("rows (-want +got):\n%s", d)
		}
	})
	t.Run("by project", func(t *testing.T) {
		g := rows(usagestore.GroupProject)
		if len(g) != 3 {
			t.Fatalf("rows = %+v, want 3", g)
		}
		if g[0].Day != "2026-12-01" || g[0].Label != "alpha" || g[0].Key != w.projects["alpha"].String() || g[0].Runs != 2 || g[0].CostMic != 1_500_000 {
			t.Errorf("first row = %+v", g[0])
		}
		// The run of alpha without usage counts as a run with no tokens.
		if g[1].Label != "alpha" || g[1].Runs != 1 || g[1].Reqs != 0 || g[1].CostMic != 0 {
			t.Errorf("alpha row of day 2 = %+v", g[1])
		}
		if g[2].Day != "2026-12-02" || g[2].Label != "beta" || g[2].Key != w.projects["beta"].String() || g[2].Runs != 2 || g[2].Reqs != 5 || g[2].Costed != 4 {
			t.Errorf("beta row = %+v", g[2])
		}
	})
	t.Run("by account", func(t *testing.T) {
		g := rows(usagestore.GroupAccount)
		want := []got{
			{"2026-12-01", "acc1", "acc1", 1, 2, 2, 100, 1_000_000},
			{"2026-12-01", "acc2", "acc2", 1, 1, 1, 10, 500_000},
			{"2026-12-02", "acc1", "acc1", 3, 5, 4, 34, 350_000},
		}
		if d := cmp.Diff(want, g); d != "" {
			t.Errorf("rows (-want +got):\n%s", d)
		}
	})
	t.Run("by model", func(t *testing.T) {
		g := rows(usagestore.GroupModel)
		if len(g) != 3 || g[0].Key != "m1" || g[1].Key != "m2" || g[2].Key != "m1" || g[2].Day != "2026-12-02" {
			t.Errorf("rows = %+v", g)
		}
	})
	t.Run("totals", func(t *testing.T) {
		rep, err := store.Report(t.Context(), from, to, usagestore.GroupNone, usagestore.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		want := usagestore.Sums{Runs: 5, Requests: 8, CostedRequests: 7, InputTokens: 144, OutputTokens: 72, CacheReadTokens: 30, CacheCreationTokens: 60, CostMicros: 1_850_000}
		if d := cmp.Diff(want, rep.Totals); d != "" {
			t.Errorf("totals (-want +got):\n%s", d)
		}
	})
}

func TestReportUTCDayBoundary(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	// The last minute of the day and the first of the next one fall on two days,
	// whatever the time zone of the database session.
	w.run(runSpec{project: "p", account: "a", model: "m", endedAt: at(2026, 12, 1, 23, 59), usage: u(1, 1, 1, 1)})
	w.run(runSpec{project: "p", account: "a", model: "m", endedAt: at(2026, 12, 2, 0, 0), usage: u(1, 1, 1, 1)})
	// The upper bound is exclusive.
	w.run(runSpec{project: "p", account: "a", model: "m", endedAt: at(2026, 12, 3, 0, 0), usage: u(1, 1, 1, 1)})
	if _, err := w.pool.Exec(t.Context(), `SET timezone = 'America/Los_Angeles'`); err != nil {
		t.Fatal(err)
	}
	rep, err := usagestore.New(w.pool).Report(t.Context(), day(12, 1), day(12, 3), usagestore.GroupNone, usagestore.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Rows) != 2 || rep.Rows[0].Day != day(12, 1) || rep.Rows[1].Day != day(12, 2) {
		t.Errorf("rows = %+v, want 2026-12-01 and 2026-12-02", rep.Rows)
	}
}

func TestReportLimits(t *testing.T) {
	t.Parallel()
	store := usagestore.New(newPool(t))
	from := day(1, 1)
	for name, c := range map[string]struct {
		from, to time.Time
		group    usagestore.Group
	}{
		"empty":         {from, from, ""},
		"reversed":      {from.AddDate(0, 0, 1), from, ""},
		"too long":      {from, from.AddDate(0, 0, usagestore.MaxReportDays+1), ""},
		"unknown group": {from, from.AddDate(0, 0, 1), "runner"},
	} {
		if _, err := store.Report(t.Context(), c.from, c.to, c.group, usagestore.Filter{}); !errors.Is(err, usagestore.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := store.Report(t.Context(), from, from.AddDate(0, 0, usagestore.MaxReportDays), "", usagestore.Filter{}); err != nil {
		t.Errorf("the longest range: %v", err)
	}
}

func TestBudgets(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	store := usagestore.New(w.pool)
	now := at(2026, 12, 20, 12, 0)

	w.run(runSpec{project: "p", account: "api", model: "m", endedAt: at(2026, 12, 1, 0, 0), usage: u(1, 1, 1, 3_000_000)})
	w.run(runSpec{project: "p", account: "api", model: "m", endedAt: at(2026, 12, 19, 0, 0), usage: u(1, 1, 1, 2_000_000)})
	// Today: 1.5 dollars of the api account.
	w.run(runSpec{project: "p", account: "api", model: "m", endedAt: at(2026, 12, 20, 0, 0), usage: u(1, 1, 1, 1_500_000)})
	// The month before, a run without cost and a run of another account do not count.
	w.run(runSpec{project: "p", account: "api", model: "m", endedAt: at(2026, 11, 30, 23, 59), usage: u(1, 1, 1, 7_000_000)})
	w.run(runSpec{project: "p", account: "api", model: "m", endedAt: at(2026, 12, 5, 0, 0)})
	w.run(runSpec{project: "p", account: "sub", model: "m", endedAt: at(2026, 12, 5, 0, 0), usage: u(1, 1, 1, 9_000_000)})

	if err := store.ReplaceBudgets(t.Context(), []usagestore.Budget{
		{Account: "sub", MonthlyMicros: ptr(20_000_000)},
		{Account: "api", MonthlyMicros: ptr(8_000_000), DailyMicros: ptr(1_500_000)},
	}); err != nil {
		t.Fatalf("ReplaceBudgets: %v", err)
	}
	got, err := store.Budgets(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	want := []usagestore.Budget{
		{Account: "api", MonthlyMicros: ptr(8_000_000), DailyMicros: ptr(1_500_000), SpentMicros: 6_500_000, SpentTodayMicros: 1_500_000},
		{Account: "sub", MonthlyMicros: ptr(20_000_000), SpentMicros: 9_000_000},
	}
	if d := cmp.Diff(want, got); d != "" {
		t.Errorf("budgets (-want +got):\n%s", d)
	}

	// The daily budget of api is spent: the stop lasts to the next midnight.
	over, err := store.OverBudget(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	wantStop := usagestore.Stop{Account: "api", Period: usagestore.PeriodDay, SpentMicros: 1_500_000, BudgetMicros: 1_500_000, Until: day(12, 21)}
	if d := cmp.Diff(map[string]usagestore.Stop{"api": wantStop}, over); d != "" {
		t.Errorf("OverBudget (-want +got):\n%s", d)
	}
	// The next day the daily budget is free again, and the month is not spent.
	over, err = store.OverBudget(t.Context(), at(2026, 12, 21, 0, 0))
	if err != nil || len(over) != 0 {
		t.Errorf("OverBudget the next day = %v, %v, want none", over, err)
	}
	// A spent month beats a spent day: the stop lasts to the next month.
	if err := store.ReplaceBudgets(t.Context(), []usagestore.Budget{{Account: "api", MonthlyMicros: ptr(5_000_000), DailyMicros: ptr(1_500_000)}}); err != nil {
		t.Fatal(err)
	}
	over, err = store.OverBudget(t.Context(), now)
	wantStop = usagestore.Stop{Account: "api", Period: usagestore.PeriodMonth, SpentMicros: 6_500_000, BudgetMicros: 5_000_000, Until: day(1, 1).AddDate(1, 0, 0)}
	if err != nil || cmp.Diff(map[string]usagestore.Stop{"api": wantStop}, over) != "" {
		t.Errorf("OverBudget with a spent month = %v, %v, want %+v", over, err, wantStop)
	}
	// A new month starts at zero.
	over, err = store.OverBudget(t.Context(), at(2027, 1, 1, 0, 0))
	if err != nil || len(over) != 0 {
		t.Errorf("OverBudget in January = %v, %v, want none", over, err)
	}

	// Replacing drops the accounts that are not in the new list. A budget with
	// only a daily value is stored.
	if err := store.ReplaceBudgets(t.Context(), []usagestore.Budget{{Account: "api", DailyMicros: ptr(6_000_000)}}); err != nil {
		t.Fatal(err)
	}
	if got, _ = store.Budgets(t.Context(), now); len(got) != 1 || got[0].Account != "api" || got[0].MonthlyMicros != nil || *got[0].DailyMicros != 6_000_000 {
		t.Errorf("budgets after the second replace = %+v", got)
	}
	if err := store.ReplaceBudgets(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if got, _ = store.Budgets(t.Context(), now); len(got) != 0 {
		t.Errorf("budgets after an empty list = %+v", got)
	}
}

func TestReplaceBudgetsRejects(t *testing.T) {
	t.Parallel()
	store := usagestore.New(newPool(t))
	one := ptr(1)
	keep := []usagestore.Budget{{Account: "keep", MonthlyMicros: one}}
	if err := store.ReplaceBudgets(t.Context(), keep); err != nil {
		t.Fatal(err)
	}
	for name, list := range map[string][]usagestore.Budget{
		"duplicate":     {{Account: "a", MonthlyMicros: one}, {Account: "a", DailyMicros: one}},
		"zero":          {{Account: "a", MonthlyMicros: ptr(0)}},
		"zero day":      {{Account: "a", DailyMicros: ptr(0)}},
		"negative":      {{Account: "a", MonthlyMicros: ptr(-1)}},
		"no budget":     {{Account: "a"}},
		"upper case":    {{Account: "A", MonthlyMicros: one}},
		"empty account": {{Account: "", MonthlyMicros: one}},
		"too long":      {{Account: string(make([]byte, 61)), MonthlyMicros: one}},
	} {
		if err := store.ReplaceBudgets(t.Context(), list); !errors.Is(err, usagestore.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	// A refused list changes nothing.
	got, err := store.Budgets(t.Context(), time.Now())
	if err != nil || len(got) != 1 || got[0].Account != "keep" {
		t.Errorf("budgets = %+v, %v, want the first list", got, err)
	}
}

func TestReportNewGroups(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	store := usagestore.New(w.pool)
	start := at(2026, 12, 1, 10, 0)
	// Two tasks of one project: task one has two runs on the step "plan" (ended
	// sessions) and one on "build", task two one run on another account and agent.
	w.run(runSpec{project: "p", task: "one", account: "acc1", model: "m1", stepKey: "plan", stepName: "Plan", startedAt: start, endedAt: start.Add(90 * time.Second), usage: u(1, 10, 5, 100_000)})
	w.run(runSpec{project: "p", task: "one", account: "acc1", model: "m1", stepKey: "plan", stepName: "Plan", startedAt: start, endedAt: start.Add(30 * time.Second), usage: u(1, 10, 5, 200_000)})
	w.run(runSpec{project: "p", task: "one", account: "acc1", model: "m1", stepKey: "build", stepName: "Build", startedAt: start, endedAt: start.Add(60 * time.Second), usage: u(1, 10, 5, 300_000)})
	w.run(runSpec{project: "p", task: "two", account: "acc2", agentType: "codex", model: "m2", stepKey: "plan", stepName: "Plan", startedAt: start, endedAt: start.Add(10 * time.Second), usage: u(1, 10, 5, 400_000)})
	// A run that never started adds no run time.
	w.run(runSpec{project: "p", task: "two", account: "acc2", agentType: "codex", model: "m2", stepKey: "plan", stepName: "Plan", state: "failed", endedAt: start, usage: u(1, 1, 1, 1)})

	type got struct {
		Key, Label string
		Runs       int64
		Cost       int64
		Seconds    float64
	}
	rows := func(g usagestore.Group) []got {
		t.Helper()
		rep, err := store.Report(t.Context(), day(12, 1), day(12, 2), g, usagestore.Filter{})
		if err != nil {
			t.Fatalf("Report(%q): %v", g, err)
		}
		var out []got
		for _, r := range rep.Rows {
			out = append(out, got{r.Key, r.Label, r.Runs, r.CostMicros, r.RunSeconds})
		}
		return out
	}
	one, two := w.tasks["one"].String(), w.tasks["two"].String()
	for name, c := range map[string]struct {
		group usagestore.Group
		want  []got
	}{
		"task": {usagestore.GroupTask, []got{
			{one, "#" + taskNumber(t, w, "one") + " Task one", 3, 600_000, 180},
			{two, "#" + taskNumber(t, w, "two") + " Task two", 2, 400_001, 10},
		}},
		"step": {usagestore.GroupStep, []got{
			{"build", "Build", 1, 300_000, 60},
			{"plan", "Plan", 4, 700_001, 130},
		}},
		"provider": {usagestore.GroupProvider, []got{
			{"acc1/claude", "acc1/claude", 3, 600_000, 180},
			{"acc2/codex", "acc2/codex", 2, 400_001, 10},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			if d := cmp.Diff(c.want, rows(c.group)); d != "" {
				t.Errorf("rows (-want +got):\n%s", d)
			}
		})
	}
	rep, err := store.Report(t.Context(), day(12, 1), day(12, 2), usagestore.GroupNone, usagestore.Filter{})
	if err != nil || rep.Totals.RunSeconds != 190 {
		t.Errorf("total run seconds = %v, %v, want 190", rep.Totals.RunSeconds, err)
	}
}

func taskNumber(t *testing.T, w *world, task string) string {
	t.Helper()
	var n int64
	if err := w.pool.QueryRow(t.Context(), `SELECT number FROM tasks WHERE id = $1`, w.tasks[task]).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprint(n)
}

func TestTaskUsage(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	store := usagestore.New(w.pool)
	start := at(2026, 12, 1, 10, 0)
	w.run(runSpec{project: "p", task: "one", account: "a", model: "m", stepKey: "plan", stepName: "Plan", startedAt: start, endedAt: start.Add(60 * time.Second), usage: u(2, 100, 50, 1_000_000)})
	w.run(runSpec{project: "p", task: "one", account: "a", model: "m", stepKey: "build", stepName: "Build", startedAt: start, endedAt: start.Add(30 * time.Second), usage: u(1, 10, 5, 500_000)})
	// A run without usage counts as a run, a live run is shown separately,
	// and a run of another task is not seen.
	w.run(runSpec{project: "p", task: "one", account: "a", model: "m", stepKey: "build", stepName: "Build", state: "failed", endedAt: start})
	w.run(runSpec{project: "p", task: "one", account: "a", model: "m", state: "running"})
	w.run(runSpec{project: "p", task: "two", account: "a", model: "m", endedAt: start, usage: u(9, 9, 9, 9)})

	got, err := store.TaskUsage(t.Context(), w.tasks["one"])
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Steps) != 3 || got.Steps[0].StepKey != "plan" || got.Steps[1].StepKey != "build" || got.Steps[2].LiveRuns != 1 {
		t.Fatalf("steps = %+v, want plan, build and a live one", got.Steps)
	}
	plan := got.Steps[0]
	if plan.StepName != "Plan" || plan.Runs != 1 || plan.InputTokens != 100 || plan.CacheCreationTokens != 20 || plan.CostMicros != 1_000_000 || plan.RunSeconds != 60 {
		t.Errorf("plan = %+v", plan)
	}
	if b := got.Steps[1]; b.Runs != 2 || b.InputTokens != 10 || b.RunSeconds != 30 {
		t.Errorf("build = %+v", b)
	}
	if got.Total.Runs != 3 || got.Total.CostMicros != 1_500_000 || got.Total.RunSeconds != 90 || got.Total.InputTokens != 110 {
		t.Errorf("total = %+v", got.Total)
	}
	empty, err := store.TaskUsage(t.Context(), uuid.New())
	if err != nil || len(empty.Steps) != 0 || empty.Total.Runs != 0 {
		t.Errorf("unknown task = %+v, %v, want nothing", empty, err)
	}
}

func TestTaskLimitState(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	store := usagestore.New(w.pool)
	start := at(2026, 12, 1, 10, 0)
	// Three runs: two ended with 2.5 dollars and 100 seconds, one that failed
	// and never started, and one live that counts as a run only.
	w.run(runSpec{project: "p", account: "a", model: "m", stepKey: "s1", startedAt: start, endedAt: start.Add(60 * time.Second), usage: u(1, 1, 1, 1_000_000)})
	w.run(runSpec{project: "p", account: "a", model: "m", stepKey: "s2", startedAt: start, endedAt: start.Add(40 * time.Second), usage: u(1, 1, 1, 1_500_000)})
	w.run(runSpec{project: "p", account: "a", model: "m", stepKey: "s3", state: "failed", endedAt: start})
	w.run(runSpec{project: "p", account: "a", model: "m", state: "running"})
	task := w.tasks["p"]

	for name, c := range map[string]struct {
		limits usagestore.Limits
		reach  bool
		kind   usagestore.LimitKind
		detail string
	}{
		"none":              {usagestore.Limits{}, false, "", ""},
		"runs under":        {usagestore.Limits{Runs: i32(5)}, false, "", ""},
		"runs reached":      {usagestore.Limits{Runs: i32(4)}, true, usagestore.LimitRuns, "The task used 4 of 4 runs."},
		"runs over":         {usagestore.Limits{Runs: i32(2)}, true, usagestore.LimitRuns, "The task used 4 of 2 runs."},
		"cost under":        {usagestore.Limits{CostMicros: ptr(2_500_001)}, false, "", ""},
		"cost reached":      {usagestore.Limits{CostMicros: ptr(2_500_000)}, true, usagestore.LimitCost, "The task cost an estimated $2.50 of $2.50."},
		"time under":        {usagestore.Limits{RunSeconds: i32(101)}, false, "", ""},
		"time reached":      {usagestore.Limits{RunSeconds: i32(100)}, true, usagestore.LimitRunSeconds, "The task ran for 1m 40s of 1m 40s."},
		"runs name first":   {usagestore.Limits{Runs: i32(1), CostMicros: ptr(1)}, true, usagestore.LimitRuns, "The task used 4 of 1 runs."},
		"any one is enough": {usagestore.Limits{Runs: i32(99), CostMicros: ptr(1)}, true, usagestore.LimitCost, "The task cost an estimated $2.50 of $0.00."},
	} {
		t.Run(name, func(t *testing.T) {
			st, err := store.TaskLimitState(t.Context(), task, c.limits)
			if err != nil {
				t.Fatal(err)
			}
			if st.Reached != c.reach || st.Kind != c.kind || st.Detail != c.detail {
				t.Errorf("state = %+v, want reached %v, %q, %q", st, c.reach, c.kind, c.detail)
			}
			if st.Used.Runs != 4 || st.Used.CostMicros != 2_500_000 || st.Used.RunSeconds != 100 {
				t.Errorf("used = %+v", st.Used)
			}
		})
	}

	t.Run("override over the default", func(t *testing.T) {
		def := usagestore.Limits{Runs: i32(2), CostMicros: ptr(10_000_000)}
		over := usagestore.Limits{Runs: i32(10)}
		got := usagestore.Effective(over, def)
		if *got.Runs != 10 || *got.CostMicros != 10_000_000 || got.RunSeconds != nil {
			t.Errorf("Effective = %+v", got)
		}
		st, _ := store.TaskLimitState(t.Context(), task, got)
		if st.Reached {
			t.Errorf("reached with the raised override: %+v", st)
		}
		st, _ = store.TaskLimitState(t.Context(), task, usagestore.Effective(usagestore.Limits{}, def))
		if !st.Reached || st.Kind != usagestore.LimitRuns {
			t.Errorf("not reached with the default: %+v", st)
		}
	})
}

func TestSeries(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	store := usagestore.New(w.pool)
	w.run(runSpec{project: "p", account: "a", model: "m", endedAt: at(2026, 12, 1, 10, 5), usage: u(1, 1, 1, 100)})
	w.run(runSpec{project: "p", account: "a", model: "m", endedAt: at(2026, 12, 1, 10, 55), usage: u(1, 1, 1, 200)})
	w.run(runSpec{project: "p", account: "b", model: "m", endedAt: at(2026, 12, 1, 12, 0), usage: u(1, 1, 1, 400)})
	w.run(runSpec{project: "p", account: "b", model: "m", endedAt: at(2026, 12, 1, 13, 0), usage: u(1, 1, 1, 800)})

	ser, err := store.Series(t.Context(), at(2026, 12, 1, 10, 0), at(2026, 12, 1, 13, 0), usagestore.Bucket1h, usagestore.GroupNone, usagestore.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	// 13:00 is outside the half open range, an empty hour has no point.
	if len(ser.Points) != 2 || !ser.Points[0].Start.Equal(at(2026, 12, 1, 10, 0)) || ser.Points[0].CostMicros != 300 ||
		!ser.Points[1].Start.Equal(at(2026, 12, 1, 12, 0)) || ser.Points[1].CostMicros != 400 || ser.Totals.CostMicros != 700 {
		t.Errorf("series = %+v", ser)
	}
	ser, err = store.Series(t.Context(), at(2026, 12, 1, 10, 0), at(2026, 12, 1, 13, 0), usagestore.Bucket6h, usagestore.GroupAccount, usagestore.Filter{})
	if err != nil || len(ser.Points) != 2 || ser.Points[0].Key != "a" || ser.Points[1].Key != "b" {
		t.Errorf("grouped series = %+v, %v", ser.Points, err)
	}

	from := at(2026, 12, 1, 0, 0)
	for name, c := range map[string]struct {
		to     time.Time
		bucket usagestore.Bucket
		group  usagestore.Group
	}{
		"empty":          {from, usagestore.Bucket1h, ""},
		"too long":       {from.AddDate(0, 0, 32), usagestore.Bucket1d, ""},
		"too many":       {from.AddDate(0, 0, 30), usagestore.Bucket1m, ""},
		"unknown bucket": {from.AddDate(0, 0, 1), "2h", ""},
		"unknown group":  {from.AddDate(0, 0, 1), usagestore.Bucket1h, "runner"},
	} {
		if _, err := store.Series(t.Context(), from, c.to, c.bucket, c.group, usagestore.Filter{}); !errors.Is(err, usagestore.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := store.Series(t.Context(), from, from.AddDate(0, 0, 31), usagestore.Bucket1h, "", usagestore.Filter{}); err != nil {
		t.Errorf("31 days by the hour: %v", err)
	}
}

func i32(n int32) *int32 { return &n }

// check seeds a finished check of a task. The task must exist and a run must
// be seeded first.
func (w *world) check(task, action, outcome string, finishedAt time.Time) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.t.Context(), `INSERT INTO checks (task_id, runner_id, step_key, action, state, timeout_seconds, outcome, finished_at)
		VALUES ($1, $2, 'merge', $3, 'finished', 60, $4, $5)`, w.tasks[task], w.runner, action, outcome, finishedAt); err != nil {
		w.t.Fatalf("seed check: %v", err)
	}
}

func TestReportFilters(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	seedReport(w)
	store := usagestore.New(w.pool)
	acc2, beta := "acc2", w.projects["beta"]

	rep, err := store.Report(t.Context(), day(12, 1), day(12, 3), usagestore.GroupNone, usagestore.Filter{Account: &acc2})
	if err != nil || rep.Totals.Runs != 1 || rep.Totals.CostMicros != 500_000 {
		t.Errorf("account filter = %+v, %v, want one run of 500000", rep.Totals, err)
	}
	rep, err = store.Report(t.Context(), day(12, 1), day(12, 3), usagestore.GroupNone, usagestore.Filter{ProjectID: &beta})
	if err != nil || rep.Totals.Runs != 2 || rep.Totals.CostMicros != 350_000 {
		t.Errorf("project filter = %+v, %v, want two runs of 350000", rep.Totals, err)
	}
	acc1 := "acc1"
	rep, err = store.Report(t.Context(), day(12, 1), day(12, 3), usagestore.GroupNone, usagestore.Filter{ProjectID: &beta, Account: &acc1})
	if err != nil || rep.Totals.Runs != 2 {
		t.Errorf("both filters = %+v, %v, want two runs", rep.Totals, err)
	}
	ser, err := store.Series(t.Context(), at(2026, 12, 1, 0, 0), at(2026, 12, 3, 0, 0), usagestore.Bucket1d, usagestore.GroupNone, usagestore.Filter{Account: &acc2})
	if err != nil || ser.Totals.Runs != 1 {
		t.Errorf("series account filter = %+v, %v, want one run", ser.Totals, err)
	}
}

func TestReportAgentTypeAndFamily(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	store := usagestore.New(w.pool)
	end := at(2026, 12, 1, 10, 0)
	w.run(runSpec{project: "p", account: "acc1", model: "opus", endedAt: end, usage: u(1, 10, 5, 100_000)})
	w.run(runSpec{project: "p", account: "acc2", agentType: "codex", model: "gpt-6.3-astra", endedAt: end, usage: u(1, 10, 5, 100_000)})
	w.run(runSpec{project: "p", account: "acc2", agentType: "opencode", model: "mystery", endedAt: end, usage: u(1, 10, 5, 100_000)})
	w.run(runSpec{project: "p", account: "acc1", model: "", endedAt: end, usage: u(1, 10, 5, 100_000)})
	if _, err := w.pool.Exec(t.Context(), `INSERT INTO provider_accounts (name, family) VALUES ('acc1', 'anthropic'), ('acc2', 'google')
		ON CONFLICT (name) DO UPDATE SET family = EXCLUDED.family`); err != nil {
		t.Fatalf("set family: %v", err)
	}

	families := func(g usagestore.Group) map[string]string {
		t.Helper()
		rep, err := store.Report(t.Context(), day(12, 1), day(12, 2), g, usagestore.Filter{})
		if err != nil {
			t.Fatalf("Report(%q): %v", g, err)
		}
		out := map[string]string{}
		for _, r := range rep.Rows {
			out[r.Key] = r.Family
			if r.Merged != nil {
				t.Errorf("group %q: merged = %d, want nil", g, *r.Merged)
			}
		}
		return out
	}
	for name, c := range map[string]struct {
		group usagestore.Group
		want  map[string]string
	}{
		"model":      {usagestore.GroupModel, map[string]string{"opus": "anthropic", "gpt-6.3-astra": "openai", "mystery": "", "": ""}},
		"agent_type": {usagestore.GroupAgentType, map[string]string{"claude": "anthropic", "codex": "openai", "opencode": ""}},
		"account":    {usagestore.GroupAccount, map[string]string{"acc1": "anthropic", "acc2": "google"}},
		"provider":   {usagestore.GroupProvider, map[string]string{"acc1/claude": "anthropic", "acc2/codex": "google", "acc2/opencode": "google"}},
		"step":       {usagestore.GroupStep, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := families(c.group)
			if c.want == nil {
				for k, f := range got {
					if f != "" {
						t.Errorf("family of %q = %q, want none", k, f)
					}
				}
				return
			}
			if d := cmp.Diff(c.want, got); d != "" {
				t.Errorf("families (-want +got):\n%s", d)
			}
		})
	}
}

func TestReportMergedPullRequests(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	store := usagestore.New(w.pool)
	d1 := at(2026, 12, 1, 10, 0)
	w.run(runSpec{project: "p", task: "one", account: "acc1", model: "m", endedAt: d1, usage: u(1, 10, 5, 100_000)})
	w.run(runSpec{project: "q", task: "two", account: "acc2", model: "m", endedAt: d1, usage: u(1, 10, 5, 100_000)})
	// Task one has both merge checks on day 1: it counts once. Task two merged
	// on day 2, which has no run. A failed check and a wait_for_ci do not count.
	w.check("one", "wait_for_merge", "ok", d1.Add(time.Hour))
	w.check("one", "merge_pull_request", "ok", d1.Add(2*time.Hour))
	w.check("two", "merge_pull_request", "ok", at(2026, 12, 2, 9, 0))
	w.check("two", "merge_pull_request", "failed", at(2026, 12, 1, 9, 0))
	w.check("two", "wait_for_ci", "ok", at(2026, 12, 1, 9, 0))

	merged := func(r usagestore.Row) int64 {
		if r.Merged == nil {
			return -1
		}
		return *r.Merged
	}
	rep, err := store.Report(t.Context(), day(12, 1), day(12, 4), usagestore.GroupNone, usagestore.Filter{})
	if err != nil || rep.Merged != 2 || len(rep.Rows) != 2 {
		t.Fatalf("report = %+v, %v, want 2 merged and two days", rep, err)
	}
	if rep.Rows[0].Day != day(12, 1) || merged(rep.Rows[0]) != 1 || rep.Rows[0].Runs != 2 {
		t.Errorf("day 1 = %+v, want one merge and two runs", rep.Rows[0])
	}
	if rep.Rows[1].Day != day(12, 2) || merged(rep.Rows[1]) != 1 || rep.Rows[1].Runs != 0 || rep.Rows[1].CostMicros != 0 {
		t.Errorf("day 2 = %+v, want a row with one merge and no sums", rep.Rows[1])
	}

	rep, err = store.Report(t.Context(), day(12, 1), day(12, 4), usagestore.GroupProject, usagestore.Filter{})
	if err != nil || rep.Merged != 2 {
		t.Fatalf("by project = %+v, %v", rep, err)
	}
	perProject := map[string]int64{}
	for _, r := range rep.Rows {
		perProject[r.Label] += merged(r)
	}
	if d := cmp.Diff(map[string]int64{"p": 1, "q": 1}, perProject); d != "" {
		t.Errorf("merged per project (-want +got):\n%s", d)
	}

	rep, err = store.Report(t.Context(), day(12, 1), day(12, 4), usagestore.GroupModel, usagestore.Filter{})
	if err != nil || rep.Merged != 2 || len(rep.Rows) != 1 || rep.Rows[0].Merged != nil {
		t.Errorf("by model = %+v, %v, want the total and no merged on rows", rep, err)
	}

	acc2 := "acc2"
	rep, err = store.Report(t.Context(), day(12, 1), day(12, 4), usagestore.GroupNone, usagestore.Filter{Account: &acc2})
	if err != nil || rep.Merged != 1 {
		t.Errorf("account filter merged = %d, %v, want 1", rep.Merged, err)
	}
	// An account that never ran the task does not get its merge.
	w.check("one", "merge_pull_request", "ok", at(2026, 12, 3, 9, 0))
	rep, err = store.Report(t.Context(), day(12, 3), day(12, 4), usagestore.GroupNone, usagestore.Filter{Account: &acc2})
	if err != nil || rep.Merged != 0 || len(rep.Rows) != 0 {
		t.Errorf("foreign account = %+v, %v, want no merge", rep, err)
	}

	ser, err := store.Series(t.Context(), at(2026, 12, 1, 0, 0), at(2026, 12, 3, 0, 0), usagestore.Bucket1d, usagestore.GroupNone, usagestore.Filter{})
	if err != nil || ser.Merged != 2 || len(ser.Points) != 2 || ser.Points[1].Merged == nil || *ser.Points[1].Merged != 1 || ser.Points[1].Runs != 0 {
		t.Errorf("series = %+v, %v, want a point for the merge on day 2", ser, err)
	}
}

// A run without an account counts in the totals and as no account, and against no budget. A turn or
// a sorting has no project, which is no error.
func TestRunsWithoutAccountOrProject(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.run(runSpec{project: "alpha", account: "api", model: "m1", endedAt: at(2026, 12, 1, 10, 0), usage: u(1, 100, 50, 1_000_000)})
	w.run(runSpec{project: "alpha", account: "", model: "m1", endedAt: at(2026, 12, 1, 11, 0), usage: u(1, 10, 5, 500_000)})
	message := w.insert(`WITH m AS (INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at)
			VALUES (uuidv7(), 1, 'octocat', 'https://example.com/a.png', now(), now()) RETURNING id)
		INSERT INTO messages (body, created_by_user_id) SELECT 'm', id FROM m RETURNING id`)
	session := w.insert(`INSERT INTO sessions (message_id, step_key, step_name, runner_id, account, agent_type, model)
		VALUES ($1, 'sort', 'Sort', $2, 'api', 'claude', 'm1') RETURNING id`, message, w.runner)
	w.insert(`INSERT INTO runs (session_id, attempt, state, ended_at, account, usage_cost_micros)
		VALUES ($1, 1, 'succeeded', $2, 'api', 250000) RETURNING id`, session, at(2026, 12, 1, 12, 0))
	store := usagestore.New(w.pool)
	from, to := day(12, 1), day(12, 2)

	for group, want := range map[usagestore.Group]map[string]int64{
		usagestore.GroupNone:     {"": 1_750_000},
		usagestore.GroupAccount:  {"api": 1_250_000, "": 500_000},
		usagestore.GroupProvider: {"api/claude": 1_250_000, "": 500_000},
		usagestore.GroupProject:  {w.projects["alpha"].String(): 1_500_000, "": 250_000},
	} {
		rep, err := store.Report(t.Context(), from, to, group, usagestore.Filter{})
		if err != nil {
			t.Fatalf("Report(%q): %v", group, err)
		}
		got := map[string]int64{}
		for _, r := range rep.Rows {
			got[r.Key] += r.CostMicros
		}
		if d := cmp.Diff(want, got); d != "" {
			t.Errorf("by %q (-want +got):\n%s", group, d)
		}
		if _, err := store.Series(t.Context(), from, to, usagestore.Bucket1h, group, usagestore.Filter{}); err != nil {
			t.Errorf("Series(%q): %v", group, err)
		}
	}
	project := w.projects["alpha"]
	rep, err := store.Report(t.Context(), from, to, usagestore.GroupNone, usagestore.Filter{ProjectID: &project})
	if err != nil || rep.Totals.CostMicros != 1_500_000 {
		t.Errorf("project filter = %+v, %v", rep.Totals, err)
	}
	if err := store.ReplaceBudgets(t.Context(), []usagestore.Budget{{Account: "api", MonthlyMicros: ptr(10_000_000)}}); err != nil {
		t.Fatal(err)
	}
	budgets, err := store.Budgets(t.Context(), at(2026, 12, 1, 13, 0))
	if err != nil || len(budgets) != 1 || budgets[0].SpentMicros != 1_250_000 {
		t.Errorf("budgets = %+v, %v", budgets, err)
	}
}
