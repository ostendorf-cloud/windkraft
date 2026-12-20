// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// endedRunWithCost seeds a finished run of a runner with an estimated cost.
func (e *schedEnv) endedRunWithCost(runner, task uuid.UUID, endedAt time.Time, costMicros int64) {
	e.t.Helper()
	e.exec(`WITH s AS (
			INSERT INTO sessions (task_id, step_key, step_name, runner_id, agent_profile, agent_type, model, arguments, ended)
			VALUES ($1, 'old', 'Old', $2, 'claude-sonnet', 'claude', 'sonnet', '{}', true) RETURNING id)
		INSERT INTO runs (session_id, attempt, state, started_at, ended_at, usage_requests, usage_costed_requests,
			usage_input_tokens, usage_output_tokens, usage_cache_read_tokens, usage_cache_creation_tokens, usage_cost_micros)
		SELECT id, 1, 'succeeded', $3, $3, 3, 3, 100, 50, 10, 20, $4 FROM s`, task, runner, endedAt, costMicros)
}

// doneTask inserts a task that is done, to hang old runs on.
func (e *schedEnv) doneTask(project uuid.UUID) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(e.t.Context(),
		`INSERT INTO tasks (project_id, title, state, created_by) VALUES ($1, 'done', 'done', 'agent') RETURNING id`, project).Scan(&id); err != nil {
		e.t.Fatalf("insert task: %v", err)
	}
	return id
}

func TestSchedulerBudgetBlocksTheAccountUntilTheNextMonth(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.profile("claude-sonnet")
	w := e.workflow("flow", "claude-sonnet", "build")
	project := e.project("shop", w.Id)
	spender := e.runnerOf("api", "api-account", 2, true)
	other := e.runnerOf("sub", "subscription", 1, true)

	// The account spent 5 US dollars this month and has a budget of 5.
	now := e.clock.Now()
	old := e.doneTask(project.Id)
	e.endedRunWithCost(spender, old, usagestore.MonthStart(now), 5_000_000)
	budgets := []map[string]any{{"account": "api-account", "monthly_usd": 5}}
	decode[[]gen.Budget](t, e.do(http.MethodPut, "/budgets", budgets), http.StatusOK)

	for i := range 3 {
		e.apply(e.newTask(project.Id, "t"+string(rune('a'+i))).Id, engine.Command{Kind: engine.CmdStart})
	}
	e.tick()
	// Only the runner without a budget starts a run.
	if len(e.hub.starts) != 1 {
		t.Fatalf("starts = %d, want 1 (the account over budget gets none)", len(e.hub.starts))
	}
	var bound uuid.UUID
	if err := e.pool.QueryRow(t.Context(), "SELECT runner_id FROM tasks WHERE number = $1", e.hub.starts[0].TaskNumber).Scan(&bound); err != nil || bound != other {
		t.Errorf("the task is bound to %v, want %v", bound, other)
	}

	sched := decode[gen.Scheduler](t, e.do(http.MethodGet, "/scheduler", nil), http.StatusOK)
	next := usagestore.NextMonthStart(now)
	if len(sched.BudgetStops) != 1 || sched.BudgetStops[0].Account != "api-account" || sched.BudgetStops[0].SpentUsd != 5 ||
		sched.BudgetStops[0].MonthlyUsd != 5 || !sched.BudgetStops[0].Until.Equal(next) {
		t.Errorf("budget_stops = %+v, want api-account until %s", sched.BudgetStops, next)
	}

	// A higher budget frees the runner on the next tick.
	budgets[0]["monthly_usd"] = 6
	decode[[]gen.Budget](t, e.do(http.MethodPut, "/budgets", budgets), http.StatusOK)
	e.tick()
	if len(e.hub.starts) != 3 {
		t.Errorf("after a higher budget: %d starts, want 3", len(e.hub.starts))
	}
}

func TestSchedulerBudgetEndsWithTheMonth(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.profile("claude-sonnet")
	w := e.workflow("flow", "claude-sonnet", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("api", "api-account", 2, true)

	now := e.clock.Now()
	e.endedRunWithCost(runner, e.doneTask(project.Id), now, 9_000_000)
	decode[[]gen.Budget](t, e.do(http.MethodPut, "/budgets", []map[string]any{{"account": "api-account", "monthly_usd": 1}}), http.StatusOK)
	e.apply(e.newTask(project.Id, "waits").Id, engine.Command{Kind: engine.CmdStart})
	e.tick()
	if len(e.hub.starts) != 0 {
		t.Fatalf("starts = %d, want none while the budget is spent", len(e.hub.starts))
	}

	e.clock.Advance(usagestore.NextMonthStart(now).Sub(now))
	e.tick()
	if len(e.hub.starts) != 1 {
		t.Errorf("in the next month: %d starts, want 1", len(e.hub.starts))
	}
	if stops := decode[gen.Scheduler](t, e.do(http.MethodGet, "/scheduler", nil), http.StatusOK).BudgetStops; len(stops) != 0 {
		t.Errorf("budget_stops = %+v, want none in the new month", stops)
	}
}

func TestBudgetsRoundTrip(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if got := decode[[]gen.Budget](t, e.do(http.MethodGet, "/budgets", nil), http.StatusOK); len(got) != 0 {
		t.Fatalf("budgets = %+v, want none", got)
	}
	put := []map[string]any{{"account": "b-account", "monthly_usd": 12.5}, {"account": "a-account", "monthly_usd": 100}}
	got := decode[[]gen.Budget](t, e.do(http.MethodPut, "/budgets", put), http.StatusOK)
	if len(got) != 2 || got[0].Account != "a-account" || got[1].MonthlyUsd != 12.5 || got[0].SpentUsd != 0 || got[0].Exceeded {
		t.Errorf("PUT = %+v", got)
	}
	if again := decode[[]gen.Budget](t, e.do(http.MethodGet, "/budgets", nil), http.StatusOK); len(again) != 2 || again[0].PeriodStart.IsZero() {
		t.Errorf("GET = %+v", again)
	}

	p := expectProblem(t, e.do(http.MethodPut, "/budgets", []map[string]any{{"account": "x", "monthly_usd": 1}, {"account": "x", "monthly_usd": 2}}), http.StatusBadRequest, gen.ValidationFailed)
	if p.Errors == nil || len(*p.Errors) == 0 {
		t.Errorf("a duplicate account names no field: %+v", p)
	}
	expectProblem(t, e.do(http.MethodPut, "/budgets", []map[string]any{{"account": "x", "monthly_usd": 0}}), http.StatusBadRequest, gen.ValidationFailed)
	expectProblem(t, e.do(http.MethodPut, "/budgets", []map[string]any{{"account": "X Y", "monthly_usd": 1}}), http.StatusBadRequest, gen.ValidationFailed)
	if kept := decode[[]gen.Budget](t, e.do(http.MethodGet, "/budgets", nil), http.StatusOK); len(kept) != 2 {
		t.Errorf("a refused list changed the budgets: %+v", kept)
	}
	if empty := decode[[]gen.Budget](t, e.do(http.MethodPut, "/budgets", []map[string]any{}), http.StatusOK); len(empty) != 0 {
		t.Errorf("PUT [] = %+v", empty)
	}
}

func TestGetUsage(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.profile("claude-sonnet")
	w := e.workflow("flow", "claude-sonnet", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r", "personal", 1, false)
	task := e.doneTask(project.Id)
	end := time.Now().UTC().Add(-time.Hour)
	e.endedRunWithCost(runner, task, end, 2_500_000)
	e.endedRunWithCost(runner, task, end, 500_000)

	rep := decode[gen.UsageReport](t, e.do(http.MethodGet, "/usage", nil), http.StatusOK)
	if !rep.Approximate || rep.GroupBy != nil || len(rep.Rows) != 1 || rep.Rows[0].Key != nil ||
		rep.Rows[0].Runs != 2 || rep.Rows[0].CostUsd != 3 || rep.Rows[0].InputTokens != 200 || rep.Totals.CostUsd != 3 ||
		rep.Totals.Requests != 6 || rep.Totals.CostedRequests != 6 {
		t.Errorf("report = %+v", rep)
	}
	if rep.To.Sub(rep.From.Time) != 29*24*time.Hour {
		t.Errorf("default range = %s to %s, want 30 days", rep.From, rep.To)
	}

	rep = decode[gen.UsageReport](t, e.do(http.MethodGet, "/usage?group_by=project", nil), http.StatusOK)
	if rep.GroupBy == nil || *rep.GroupBy != gen.UsageReportGroupBy("project") || len(rep.Rows) != 1 ||
		rep.Rows[0].Key == nil || *rep.Rows[0].Key != project.Id.String() || *rep.Rows[0].Label != "shop" {
		t.Errorf("by project = %+v", rep)
	}
	rep = decode[gen.UsageReport](t, e.do(http.MethodGet, "/usage?group_by=model", nil), http.StatusOK)
	if len(rep.Rows) != 1 || *rep.Rows[0].Key != "sonnet" {
		t.Errorf("by model = %+v", rep)
	}

	for _, q := range []string{
		"from=2026-12-10&to=2026-12-01", "from=2024-01-01&to=2026-12-01", "group_by=runner", "from=yesterday",
	} {
		p := expectProblem(t, e.do(http.MethodGet, "/usage?"+q, nil), http.StatusBadRequest, gen.ValidationFailed)
		if p.Errors == nil || len(*p.Errors) == 0 {
			t.Errorf("%s: the problem names no field", q)
		}
	}
}
