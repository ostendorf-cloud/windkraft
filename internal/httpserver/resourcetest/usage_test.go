// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"maps"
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
			INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model, ended)
			VALUES ($1, 'old', 'Old', $2, 'claude-sonnet', 'claude', 'sonnet', true) RETURNING id)
		INSERT INTO runs (session_id, attempt, state, started_at, ended_at, usage_requests, usage_costed_requests,
			usage_input_tokens, usage_output_tokens, usage_cache_read_tokens, usage_cache_creation_tokens, usage_cost_micros, account)
		SELECT id, 1, 'succeeded', $3, $3, 3, 3, 100, 50, 10, 20, $4,
			(SELECT account FROM runner_capacities WHERE runner_id = $2 AND agent_type = 'claude') FROM s`, task, runner, endedAt, costMicros)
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
	w := e.workflow("flow", "build")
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
		sched.BudgetStops[0].BudgetUsd != 5 || sched.BudgetStops[0].Period != gen.Month || !sched.BudgetStops[0].Until.Equal(next) {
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
	w := e.workflow("flow", "build")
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
	if len(got) != 2 || got[0].Account != "a-account" || *got[1].MonthlyUsd != 12.5 || got[0].SpentUsd != 0 || got[0].Exceeded {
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
	expectProblem(t, e.do(http.MethodPut, "/budgets", []map[string]any{{"account": "x", "daily_usd": 0}}), http.StatusBadRequest, gen.ValidationFailed)
	// A budget needs a daily or a monthly value.
	expectProblem(t, e.do(http.MethodPut, "/budgets", []map[string]any{{"account": "x"}}), http.StatusBadRequest, gen.ValidationFailed)
	expectProblem(t, e.do(http.MethodPut, "/budgets", []map[string]any{{"account": "x", "monthly_usd": nil, "daily_usd": nil}}), http.StatusBadRequest, gen.ValidationFailed)
	expectProblem(t, e.do(http.MethodPut, "/budgets", []map[string]any{{"account": "X Y", "monthly_usd": 1}}), http.StatusBadRequest, gen.ValidationFailed)
	if kept := decode[[]gen.Budget](t, e.do(http.MethodGet, "/budgets", nil), http.StatusOK); len(kept) != 2 {
		t.Errorf("a refused list changed the budgets: %+v", kept)
	}
	daily := decode[[]gen.Budget](t, e.do(http.MethodPut, "/budgets", []map[string]any{{"account": "d-account", "daily_usd": 2.5}}), http.StatusOK)
	if len(daily) != 1 || daily[0].MonthlyUsd != nil || daily[0].DailyUsd == nil || *daily[0].DailyUsd != 2.5 || daily[0].DayStart.IsZero() {
		t.Errorf("a daily budget = %+v", daily)
	}
	if empty := decode[[]gen.Budget](t, e.do(http.MethodPut, "/budgets", []map[string]any{}), http.StatusOK); len(empty) != 0 {
		t.Errorf("PUT [] = %+v", empty)
	}
}

func TestGetUsage(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r", "personal", 1, false)
	task := e.doneTask(project.Id)
	end := e.clock.Now().Add(-time.Hour)
	e.endedRunWithCost(runner, task, end, 2_500_000)
	e.endedRunWithCost(runner, task, end, 500_000)

	rep := decode[gen.UsageReport](t, e.do(http.MethodGet, "/usage", nil), http.StatusOK)
	if !rep.Approximate || rep.GroupBy != nil || len(rep.Rows) != 1 || rep.Rows[0].Key != nil ||
		rep.Rows[0].Runs != 2 || rep.Rows[0].CostUsd != 3 || rep.Rows[0].InputTokens != 200 || rep.Totals.CostUsd != 3 ||
		rep.Totals.Requests != 6 || rep.Totals.CostedRequests != 6 || rep.Totals.EstimatedRequests != 0 {
		t.Errorf("report = %+v", rep)
	}
	if rep.To.Sub(rep.From.Time) != 29*24*time.Hour {
		t.Errorf("default range = %s to %s, want 30 days", rep.From, rep.To)
	}

	// The answers carry how many of the costed requests windkraft estimated.
	e.exec(`UPDATE runs SET usage_estimated_requests = 1`)
	rep = decode[gen.UsageReport](t, e.do(http.MethodGet, "/usage", nil), http.StatusOK)
	if rep.Totals.EstimatedRequests != 2 || rep.Rows[0].EstimatedRequests != 2 {
		t.Errorf("estimated requests = %+v", rep)
	}
	taskUsage := decode[gen.TaskUsage](t, e.do(http.MethodGet, "/tasks/"+task.String()+"/usage", nil), http.StatusOK)
	if taskUsage.Total.EstimatedRequests != 2 {
		t.Errorf("usage of the task = %+v", taskUsage)
	}

	rep = decode[gen.UsageReport](t, e.do(http.MethodGet, "/usage?group_by=project", nil), http.StatusOK)
	if rep.GroupBy == nil || *rep.GroupBy != gen.UsageGroupBy("project") || len(rep.Rows) != 1 ||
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

func TestGetUsageFiltersAndAgentType(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	shop := e.project("shop", w.Id)
	other := e.project("other", w.Id)
	mine := e.runnerOf("r1", "personal", 1, false)
	theirs := e.runnerOf("r2", "team", 1, false)
	end := e.clock.Now().Add(-time.Hour)
	e.endedRunWithCost(mine, e.doneTask(shop.Id), end, 2_000_000)
	e.endedRunWithCost(theirs, e.doneTask(other.Id), end, 1_000_000)

	rep := decode[gen.UsageReport](t, e.do(http.MethodGet, "/usage?project="+shop.Id.String(), nil), http.StatusOK)
	if rep.Totals.CostUsd != 2 || rep.MergedPullRequests != 0 {
		t.Errorf("by project filter = %+v", rep)
	}
	rep = decode[gen.UsageReport](t, e.do(http.MethodGet, "/usage?account=team&group_by=agent_type", nil), http.StatusOK)
	if rep.Totals.CostUsd != 1 || len(rep.Rows) != 1 || *rep.Rows[0].Key != "claude" ||
		rep.Rows[0].Family == nil || *rep.Rows[0].Family != gen.Anthropic {
		t.Errorf("by account filter and agent type = %+v", rep)
	}
	rep = decode[gen.UsageReport](t, e.do(http.MethodGet, "/usage?group_by=model", nil), http.StatusOK)
	if len(rep.Rows) != 1 || rep.Rows[0].Family == nil || *rep.Rows[0].Family != gen.Anthropic || rep.Rows[0].MergedPullRequests != nil {
		t.Errorf("by model = %+v", rep)
	}
	for _, q := range []string{"project=not-a-uuid", "account=Not%20Valid"} {
		expectProblem(t, e.do(http.MethodGet, "/usage?"+q, nil), http.StatusBadRequest, gen.ValidationFailed)
		expectProblem(t, e.do(http.MethodGet, "/usage/series?bucket=1h&from=2026-12-01T00:00:00Z&to=2026-12-01T05:00:00Z&"+q, nil), http.StatusBadRequest, gen.ValidationFailed)
	}
}

func TestSchedulerDailyBudgetBlocksTheAccountUntilMidnight(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	// Another day than the system clock has: every part of the server must follow the clock of the test.
	e.clock.Advance(-24 * time.Hour)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("api", "api-account", 2, true)

	// 3 dollars today, 4 earlier this month: a daily budget of 3 is spent, the
	// monthly budget of 100 is not.
	now := e.clock.Now()
	old := e.doneTask(project.Id)
	e.endedRunWithCost(runner, old, usagestore.DayStart(now), 3_000_000)
	e.endedRunWithCost(runner, old, usagestore.DayStart(now).Add(-time.Hour), 4_000_000)
	budgets := []map[string]any{{"account": "api-account", "daily_usd": 3, "monthly_usd": 100}}
	got := decode[[]gen.Budget](t, e.do(http.MethodPut, "/budgets", budgets), http.StatusOK)
	if len(got) != 1 || !got[0].Exceeded || got[0].SpentTodayUsd != 3 {
		t.Fatalf("budgets = %+v, want a spent daily budget", got)
	}

	e.apply(e.newTask(project.Id, "waits").Id, engine.Command{Kind: engine.CmdStart})
	e.tick()
	if len(e.hub.starts) != 0 {
		t.Fatalf("starts = %d, want none while the daily budget is spent", len(e.hub.starts))
	}
	sched := decode[gen.Scheduler](t, e.do(http.MethodGet, "/scheduler", nil), http.StatusOK)
	next := usagestore.NextDayStart(now)
	if len(sched.BudgetStops) != 1 || sched.BudgetStops[0].Period != gen.Day || sched.BudgetStops[0].SpentUsd != 3 ||
		sched.BudgetStops[0].BudgetUsd != 3 || !sched.BudgetStops[0].Until.Equal(next) {
		t.Errorf("budget_stops = %+v, want a day stop until %s", sched.BudgetStops, next)
	}

	// At the next UTC midnight the account starts again by itself.
	e.clock.Advance(next.Sub(now))
	e.tick()
	if len(e.hub.starts) != 1 {
		t.Errorf("on the next day: %d starts, want 1", len(e.hub.starts))
	}
	if stops := decode[gen.Scheduler](t, e.do(http.MethodGet, "/scheduler", nil), http.StatusOK).BudgetStops; len(stops) != 0 {
		t.Errorf("budget_stops = %+v, want none on the next day", stops)
	}
}

func TestGetUsageNewGroupsAndRunSeconds(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r", "personal", 1, false)
	task := e.doneTask(project.Id)
	end := e.clock.Now().Add(-time.Hour)
	e.endedRunWithCost(runner, task, end, 1_000_000)

	for group, key := range map[string]string{"task": task.String(), "step": "old", "provider": "personal/claude"} {
		rep := decode[gen.UsageReport](t, e.do(http.MethodGet, "/usage?group_by="+group, nil), http.StatusOK)
		if len(rep.Rows) != 1 || rep.Rows[0].Key == nil || *rep.Rows[0].Key != key || rep.Rows[0].Runs != 1 {
			t.Errorf("by %s = %+v, want key %q", group, rep.Rows, key)
		}
	}
	// The seeded run started and ended at the same time.
	rep := decode[gen.UsageReport](t, e.do(http.MethodGet, "/usage?group_by=step", nil), http.StatusOK)
	if *rep.Rows[0].Label != "Old" || rep.Rows[0].RunSeconds != 0 || rep.Totals.RunSeconds != 0 {
		t.Errorf("by step = %+v", rep.Rows)
	}
}

func TestGetUsageSeries(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r", "personal", 1, false)
	task := e.doneTask(project.Id)
	end := e.clock.Now().Truncate(time.Hour).Add(-2 * time.Hour).Add(10 * time.Minute)
	e.endedRunWithCost(runner, task, end, 2_000_000)
	e.exec(`UPDATE runs SET usage_estimated_requests = 1`)

	from, to := end.Truncate(time.Hour), end.Truncate(time.Hour).Add(3*time.Hour)
	q := "/usage/series?bucket=1h&group_by=provider&from=" + from.Format(time.RFC3339) + "&to=" + to.Format(time.RFC3339)
	ser := decode[gen.UsageSeries](t, e.do(http.MethodGet, q, nil), http.StatusOK)
	if len(ser.Points) != 1 || !ser.Points[0].Start.Equal(from) || ser.Points[0].CostUsd != 2 || *ser.Points[0].Key != "personal/claude" ||
		ser.Points[0].EstimatedRequests != 1 || ser.Totals.EstimatedRequests != 1 ||
		ser.Totals.CostUsd != 2 || ser.Bucket != gen.UsageSeriesBucket("1h") {
		t.Errorf("series = %+v", ser)
	}
	for _, bad := range []string{
		"bucket=2h&from=" + from.Format(time.RFC3339) + "&to=" + to.Format(time.RFC3339),
		"from=" + to.Format(time.RFC3339) + "&to=" + from.Format(time.RFC3339),
		"bucket=1m&from=" + from.Format(time.RFC3339) + "&to=" + from.AddDate(0, 0, 30).Format(time.RFC3339),
	} {
		expectProblem(t, e.do(http.MethodGet, "/usage/series?"+bad, nil), http.StatusBadRequest, gen.ValidationFailed)
	}
	expectProblem(t, e.do(http.MethodGet, "/usage/series", nil), http.StatusBadRequest, gen.ValidationFailed)
}

func TestGetTaskUsage(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r", "personal", 1, false)
	task := e.doneTask(project.Id)
	e.endedRunWithCost(runner, task, e.clock.Now().Add(-time.Hour), 2_000_000)

	got := decode[gen.TaskUsage](t, e.do(http.MethodGet, "/tasks/"+task.String()+"/usage", nil), http.StatusOK)
	if len(got.Steps) != 1 || got.Steps[0].StepKey != "old" || got.Steps[0].StepName != "Old" || got.Steps[0].Sums.InputTokens != 100 ||
		got.Steps[0].Sums.CacheCreationTokens != 20 || got.Total.CostUsd != 2 || got.Total.Runs != 1 {
		t.Errorf("task usage = %+v", got)
	}
	empty := decode[gen.TaskUsage](t, e.do(http.MethodGet, "/tasks/"+e.doneTask(project.Id).String()+"/usage", nil), http.StatusOK)
	if len(empty.Steps) != 0 || empty.Total.Runs != 0 {
		t.Errorf("task without runs = %+v", empty)
	}
	expectProblem(t, e.do(http.MethodGet, "/tasks/"+uuid.NewString()+"/usage", nil), http.StatusNotFound, gen.NotFound)
}

// One runner is signed in to two accounts, one per program. Every number goes to the account that
// did the work, also for a turn of a chat and the sorting of a message, and Usage, Budgets and
// Providers agree on it.
func TestUsageAndBudgetsCountForTheAccountOfTheRun(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	// Another day than the system clock has: every part of the server must follow the clock of the test.
	e.clock.Advance(-24 * time.Hour)
	runner := e.runnerWith("box", true, capacity{"claude", "ultra", 3}, capacity{"codex", "pro", 3})
	flow := func(name, agent string) gen.Project {
		steps := []map[string]any{choiceStep("build", map[string]any{"provider": agent})}
		w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": name, "steps": steps}), http.StatusCreated)
		return e.project(name, w.Id)
	}
	claude, codex := flow("with-claude", "claude"), flow("with-codex", "codex")

	end := usagestore.DayStart(e.clock.Now())
	// Every run: 100 input, 50 output, 10 cache read and 20 cache write tokens.
	run := func(owner string, id uuid.UUID, agent, account string, cost int64) {
		e.exec(`WITH s AS (
				INSERT INTO sessions (`+owner+`, step_key, step_name, runner_id, account, agent_type, model, ended)
				VALUES ($1, 'old', 'Old', $2, $3, $4, 'm', true) RETURNING id)
			INSERT INTO runs (session_id, attempt, state, started_at, ended_at, account, usage_requests, usage_costed_requests,
				usage_input_tokens, usage_output_tokens, usage_cache_read_tokens, usage_cache_creation_tokens, usage_cost_micros)
			SELECT id, 1, 'succeeded', $5, $5, $3, 1, 1, 100, 50, 10, 20, $6 FROM s`, id, runner, account, agent, end, cost)
	}
	run("task_id", e.doneTask(claude.Id), "claude", "ultra", 1_000_000)
	run("task_id", e.doneTask(codex.Id), "codex", "pro", 2_000_000)
	var initiative, message uuid.UUID
	// A turn of a chat from before the upgrade keeps its usage.
	e.exec("ALTER TABLE initiatives DISABLE TRIGGER USER")
	for sql, id := range map[string]*uuid.UUID{
		`INSERT INTO initiatives (title, idea, state, created_by_user_id) SELECT 'i', 'idea', 'asking', id FROM users LIMIT 1 RETURNING id`: &initiative,
		`INSERT INTO messages (body, created_by_user_id) SELECT 'm', id FROM users LIMIT 1 RETURNING id`:                                    &message,
	} {
		if err := e.pool.QueryRow(t.Context(), sql).Scan(id); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	run("initiative_id", initiative, "claude", "ultra", 3_000_000)
	run("message_id", message, "codex", "pro", 4_000_000)

	type sums struct {
		tokens int64
		cost   float64
	}
	want := map[string]sums{"ultra": {360, 4}, "pro": {360, 6}}
	for group, keys := range map[string]map[string]string{
		"account":  {"ultra": "ultra", "pro": "pro"},
		"provider": {"ultra/claude": "ultra", "pro/codex": "pro"},
	} {
		got := map[string]sums{}
		for _, r := range decode[gen.UsageReport](t, e.do(http.MethodGet, "/usage?group_by="+group, nil), http.StatusOK).Rows {
			s := got[keys[*r.Key]]
			s.tokens += r.InputTokens + r.OutputTokens + r.CacheReadTokens + r.CacheCreationTokens
			s.cost += r.CostUsd
			got[keys[*r.Key]] = s
		}
		if !maps.Equal(got, want) {
			t.Errorf("by %s = %v, want %v", group, got, want)
		}
		q := "/usage/series?bucket=1h&group_by=" + group + "&from=" + end.Format(time.RFC3339) + "&to=" + end.Add(time.Hour).Format(time.RFC3339)
		got = map[string]sums{}
		for _, p := range decode[gen.UsageSeries](t, e.do(http.MethodGet, q, nil), http.StatusOK).Points {
			got[keys[*p.Key]] = sums{p.InputTokens + p.OutputTokens + p.CacheReadTokens + p.CacheCreationTokens, p.CostUsd}
		}
		if !maps.Equal(got, want) {
			t.Errorf("series by %s = %v, want %v", group, got, want)
		}
	}
	// A turn and a sorting have no project: they show as such, and a project filter leaves them out.
	projects := map[string]float64{}
	for _, r := range decode[gen.UsageReport](t, e.do(http.MethodGet, "/usage?group_by=project", nil), http.StatusOK).Rows {
		projects[*r.Label] += r.CostUsd
	}
	if !maps.Equal(projects, map[string]float64{"": 7, "with-claude": 1, "with-codex": 2}) {
		t.Errorf("by project = %v", projects)
	}
	if got := decode[gen.UsageReport](t, e.do(http.MethodGet, "/usage?account=pro&project="+codex.Id.String(), nil), http.StatusOK).Totals.CostUsd; got != 2 {
		t.Errorf("pro in its project = %v, want 2", got)
	}
	for account, w := range want {
		if got := e.account(account).Usage.TodayTokens; got != w.tokens {
			t.Errorf("Providers counts %d tokens today for %s, want %d", got, account, w.tokens)
		}
	}

	budgets := decode[[]gen.Budget](t, e.do(http.MethodPut, "/budgets", []map[string]any{{"account": "pro", "monthly_usd": 6}, {"account": "ultra", "monthly_usd": 100}}), http.StatusOK)
	if len(budgets) != 2 || budgets[0].SpentUsd != 6 || !budgets[0].Exceeded || budgets[1].SpentUsd != 4 || budgets[1].Exceeded {
		t.Fatalf("budgets = %+v", budgets)
	}
	stopped, goes := e.started(codex.Id), e.started(claude.Id)
	e.tick()
	if _, status := e.state(stopped.Id); status != "waiting" {
		t.Errorf("the Codex task is %s, want it to wait for the budget of pro", status)
	}
	if _, status := e.state(goes.Id); status != "running" {
		t.Errorf("the Claude Code task is %s, want it to go on", status)
	}
}

// The share of the cache, the cost by kind, the saving, the period before, the
// averages and the failed runs come in the reports.
func TestGetUsageCacheNumbers(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r", "personal", 1, false)
	task := e.doneTask(project.Id)
	// Noon: the run and the clock of the test are on one UTC day, whatever the time is.
	e.clock.Advance(e.clock.Now().Truncate(24 * time.Hour).Add(12 * time.Hour).Sub(e.clock.Now()))
	now := e.clock.Now()
	// The run ends now: an earlier time is on the day before just after midnight.
	e.endedRunWithCost(runner, task, now, 3_000_000)

	path := "/usage?from=" + now.Format(time.DateOnly) + "&to=" + now.Format(time.DateOnly)
	rep := decode[gen.UsageReport](t, e.do(http.MethodGet, path, nil), http.StatusOK)
	// The run has 100 input, 10 read and 20 written tokens and no split.
	if share := rep.Totals.CacheShare; share == nil || *share != 10.0/130 || rep.Rows[0].CacheShare == nil {
		t.Errorf("cache share = %v", share)
	}
	if rep.Totals.SplitRequests != 0 || rep.Totals.CostByKind != nil || rep.Totals.CacheSavedUsd != nil || len(rep.Groups) != 0 {
		t.Errorf("without a split: %+v", rep.Totals)
	}
	if p := rep.Previous; p == nil || p.Totals.Runs != 0 || p.Totals.CacheShare != nil || !p.From.Equal(rep.From.AddDate(0, 0, -1)) || p.To != p.From {
		t.Errorf("previous = %+v", p)
	}
	if a := rep.Averages; a == nil || a.CostUsdPerRun == nil || *a.CostUsdPerRun != 3 || *a.TokensPerRun != float64(rep.Totals.InputTokens+rep.Totals.OutputTokens+30) ||
		a.TokensPerMergedPullRequest != nil || a.CostUsdPerMergedPullRequest != nil {
		t.Errorf("averages = %+v", a)
	}
	if f := rep.FailedOrRepeated; f == nil || f.Runs != 0 || f.CostShare == nil || *f.CostShare != 0 {
		t.Errorf("failed or repeated = %+v", f)
	}

	e.exec(`UPDATE runs SET usage_split_requests = 2, usage_input_cost_micros = 500000, usage_output_cost_micros = 1000000,
		usage_cache_read_cost_micros = 100000, usage_cache_write_cost_micros = 400000, usage_cache_saved_micros = -250000, state = 'failed'`)
	rep = decode[gen.UsageReport](t, e.do(http.MethodGet, path, nil), http.StatusOK)
	kinds, saved := rep.Totals.CostByKind, rep.Totals.CacheSavedUsd
	if kinds == nil || kinds.Input.CostUsd != 0.5 || kinds.Output.CostUsd != 1 || kinds.CacheRead.CostUsd != 0.1 ||
		kinds.CacheWrite.CostUsd != 0.4 || kinds.NotSplit.CostUsd != 1 || *kinds.Output.Share != 1.0/3 || saved == nil || *saved != -0.25 {
		t.Errorf("cost by kind = %+v, saved %v", kinds, saved)
	}
	if f := rep.FailedOrRepeated; f.Runs != 1 || f.CostUsd != 3 || *f.CostShare != 1 {
		t.Errorf("failed or repeated = %+v", f)
	}
	usage := decode[gen.TaskUsage](t, e.do(http.MethodGet, "/tasks/"+task.String()+"/usage", nil), http.StatusOK)
	if usage.Total.CacheShare == nil || usage.Steps[0].Sums.CostByKind == nil {
		t.Errorf("usage of the task = %+v", usage)
	}

	grouped := decode[gen.UsageReport](t, e.do(http.MethodGet, path+"&group_by=project", nil), http.StatusOK)
	if len(grouped.Groups) != 1 || grouped.Groups[0].Label != "shop" || grouped.Groups[0].Runs != 1 || grouped.Groups[0].CacheShare == nil ||
		grouped.Groups[0].MergedPullRequests == nil || grouped.Previous != nil || grouped.Averages != nil || grouped.FailedOrRepeated != nil {
		t.Errorf("by project = %+v", grouped)
	}

	from := now.Add(-2 * time.Hour).Truncate(time.Hour)
	q := "/usage/series?bucket=1h&from=" + from.Format(time.RFC3339) + "&to=" + from.Add(3*time.Hour).Format(time.RFC3339)
	ser := decode[gen.UsageSeries](t, e.do(http.MethodGet, q, nil), http.StatusOK)
	if len(ser.Points) != 1 || ser.Points[0].CacheShare == nil || ser.Previous == nil || !ser.Previous.From.Equal(from.Add(-3*time.Hour)) ||
		!ser.Previous.To.Equal(from) || ser.Averages == nil || ser.FailedOrRepeated == nil || len(ser.Groups) != 0 {
		t.Errorf("series = %+v", ser)
	}
}

func TestGetUsageSummary(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	path := "/usage/summary?from=2026-12-01T00:00:00Z&to=2026-12-02T00:00:00Z"
	external := newExternalEnv(t, "tester")
	expectProblem(t, external.asToken("wku_invalid", http.MethodGet, path, ""), http.StatusUnauthorized, gen.Unauthenticated)
	expectProblem(t, external.asToken(external.computer().Token, http.MethodGet, path, ""), http.StatusForbidden, gen.Forbidden)
	got := decode[gen.UsageSummary](t, e.do(http.MethodGet, path, nil), http.StatusOK)
	if got.Tasks.Current.Average != nil || got.Notices == nil || got.Runs != 0 {
		t.Errorf("empty summary %+v", got)
	}
	for _, bad := range []string{path + "&provider=bad", path + "&account=BAD", "/usage/summary?from=2024-01-01T00:00:00Z&to=2026-01-01T00:00:00Z"} {
		expectProblem(t, e.do(http.MethodGet, bad, nil), http.StatusBadRequest, gen.ValidationFailed)
	}
}
