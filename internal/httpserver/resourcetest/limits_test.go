// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
)

// endedRunOfTask seeds a run of the task that ended after the given seconds.
func (e *schedEnv) endedRunOfTask(runner, task uuid.UUID, seconds int, costMicros int64) {
	e.t.Helper()
	end := e.clock.Now().Add(-time.Minute)
	e.exec(`WITH s AS (
			INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model, ended)
			VALUES ($1, 'old', 'Old', $2, 'claude-sonnet', 'claude', 'sonnet', true) RETURNING id)
		INSERT INTO runs (session_id, attempt, state, started_at, ended_at, usage_requests, usage_costed_requests,
			usage_input_tokens, usage_output_tokens, usage_cache_read_tokens, usage_cache_creation_tokens, usage_cost_micros)
		SELECT id, 1, 'failed', $3::timestamptz - make_interval(secs => $4::int), $3, 1, 1, 1, 1, 1, 1, $5 FROM s`,
		task, runner, end, seconds, costMicros)
}

func setDefaultLimits(t *testing.T, e *env, limits map[string]any) {
	t.Helper()
	body := settingsBody(nil, nil, nil)
	body["task_limits"] = limits
	decode[gen.Settings](t, e.do(http.MethodPut, "/settings", body), http.StatusOK)
}

func TestSchedulerStopsATaskAtItsLimits(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		limits map[string]any
		detail string
	}{
		"tokens": {map[string]any{"runs": nil, "cost_usd": nil, "run_seconds": nil, "tokens": 7}, "The task used 7 of 7 weighted tokens."},
		"runs":   {map[string]any{"runs": 1, "cost_usd": nil, "run_seconds": nil}, "The task used 1 of 1 runs."},
		"cost":   {map[string]any{"runs": nil, "cost_usd": 2, "run_seconds": nil}, "The task cost an estimated $2.50 of $2.00."},
		"time":   {map[string]any{"runs": nil, "cost_usd": nil, "run_seconds": 120}, "The task ran for 2m 30s of 2m 00s."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			w := e.workflow("flow", "build")
			project := e.project("shop", w.Id)
			runner := e.runnerOf("r", "personal", 2, true)
			setDefaultLimits(t, e.env, c.limits)

			task := e.newTask(project.Id, "limited")
			e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
			// One failed run of 150 seconds and 2.5 dollars.
			e.endedRunOfTask(runner, task.Id, 150, 2_500_000)
			// A second task without runs is under every limit.
			fresh := e.newTask(project.Id, "fresh")
			e.apply(fresh.Id, engine.Command{Kind: engine.CmdStart})

			e.tick()
			if len(e.hub.starts) != 1 || e.hub.starts[0].TaskNumber == int64(task.Number) {
				t.Fatalf("starts = %+v, want only the fresh task", e.hub.starts)
			}
			got := e.getTask(task.Id)
			if got.State != gen.TaskStateNeedsAttention || got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReasonLimitReached ||
				got.AttentionDetail == nil || *got.AttentionDetail != c.detail {
				t.Fatalf("task = state %s reason %v detail %v, want limit_reached %q", got.State, got.AttentionReason, got.AttentionDetail, c.detail)
			}
			// The task keeps its step.
			if got.StepKey == nil || *got.StepKey != "build" {
				t.Errorf("step = %v, want build", got.StepKey)
			}
			if e.getTask(fresh.Id).State != gen.TaskStateActive {
				t.Errorf("the fresh task = %s, want active", e.getTask(fresh.Id).State)
			}
			// It does not start again on the next tick.
			e.tick()
			if len(e.hub.starts) != 1 {
				t.Errorf("starts = %d, want 1", len(e.hub.starts))
			}
		})
	}
}

func TestRetryNeedsALimitRaised(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r", "personal", 2, true)
	setDefaultLimits(t, e.env, map[string]any{"runs": 1, "cost_usd": nil, "run_seconds": nil})

	task := e.newTask(project.Id, "limited")
	e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
	e.endedRunOfTask(runner, task.Id, 10, 0)
	e.tick()
	if len(e.hub.starts) != 0 || e.getTask(task.Id).State != gen.TaskStateNeedsAttention {
		t.Fatalf("starts = %d, state = %s, want a stopped task", len(e.hub.starts), e.getTask(task.Id).State)
	}
	got := e.getTask(task.Id)
	if got.LimitsEffective == nil || got.LimitsEffective.Runs == nil || *got.LimitsEffective.Runs != 1 || got.LimitsEffective.UsedRuns != 1 ||
		got.Limits == nil || got.Limits.Runs != nil {
		t.Errorf("limits = %+v effective = %+v", got.Limits, got.LimitsEffective)
	}

	// Retry is refused while the limit is reached, and the task stays put.
	p := expectProblem(t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/retry", nil), http.StatusConflict, gen.InvalidState)
	if p.Title == "" {
		t.Errorf("problem = %+v", p)
	}
	if e.getTask(task.Id).State != gen.TaskStateNeedsAttention {
		t.Errorf("state after a refused retry = %s", e.getTask(task.Id).State)
	}

	// An override that is still too low does not help either.
	decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"limits": map[string]any{"runs": 1, "cost_usd": nil, "run_seconds": nil}}), http.StatusOK)
	expectProblem(t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/retry", nil), http.StatusConflict, gen.InvalidState)

	// A raised override, then retry: the task is back on the same step and runs.
	raised := decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"limits": map[string]any{"runs": 3, "cost_usd": nil, "run_seconds": nil}}), http.StatusOK)
	if raised.Limits == nil || *raised.Limits.Runs != 3 || *raised.LimitsEffective.Runs != 3 {
		t.Errorf("raised = %+v / %+v", raised.Limits, raised.LimitsEffective)
	}
	retried := decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/retry", nil), http.StatusOK)
	if retried.State != gen.TaskStateActive || retried.StepKey == nil || *retried.StepKey != "build" {
		t.Fatalf("retried = %s on %v", retried.State, retried.StepKey)
	}
	e.tick()
	if len(e.hub.starts) != 1 {
		t.Errorf("starts = %d, want the run of the retried task", len(e.hub.starts))
	}
}

func TestRaisingTheDefaultAlsoLetsARetryThrough(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r", "personal", 1, true)
	setDefaultLimits(t, e.env, map[string]any{"runs": 1, "cost_usd": nil, "run_seconds": nil})
	task := e.newTask(project.Id, "limited")
	e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
	e.endedRunOfTask(runner, task.Id, 1, 0)
	e.tick()
	expectProblem(t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/retry", nil), http.StatusConflict, gen.InvalidState)

	setDefaultLimits(t, e.env, map[string]any{"runs": nil, "cost_usd": nil, "run_seconds": nil})
	decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/retry", nil), http.StatusOK)
	e.tick()
	if len(e.hub.starts) != 1 {
		t.Errorf("starts = %d, want 1 without a limit", len(e.hub.starts))
	}
}

func TestSettingsTaskLimits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	initial := decode[gen.Settings](t, e.do(http.MethodGet, "/settings", nil), http.StatusOK)
	if initial.TaskLimits == nil || initial.TaskLimits.CostUsd != nil || initial.TaskLimits.Runs != nil || initial.TaskLimits.RunSeconds != nil {
		t.Fatalf("initial = %+v, want no limit", initial.TaskLimits)
	}
	body := settingsBody(nil, nil, nil)
	body["task_limits"] = map[string]any{"cost_usd": 5.5, "runs": 12, "run_seconds": 7200}
	set := decode[gen.Settings](t, e.do(http.MethodPut, "/settings", body), http.StatusOK)
	if *set.TaskLimits.CostUsd != 5.5 || *set.TaskLimits.Runs != 12 || *set.TaskLimits.RunSeconds != 7200 {
		t.Errorf("set = %+v", set.TaskLimits)
	}
	// A body without task_limits keeps them.
	decode[gen.Settings](t, e.do(http.MethodPut, "/settings", settingsBody(nil, nil, nil)), http.StatusOK)
	if got := decode[gen.Settings](t, e.do(http.MethodGet, "/settings", nil), http.StatusOK); *got.TaskLimits.Runs != 12 {
		t.Errorf("get = %+v, want the limits kept", got.TaskLimits)
	}
	// A null clears one value.
	body["task_limits"] = map[string]any{"cost_usd": nil, "runs": 12, "run_seconds": nil}
	cleared := decode[gen.Settings](t, e.do(http.MethodPut, "/settings", body), http.StatusOK)
	if cleared.TaskLimits.CostUsd != nil || *cleared.TaskLimits.Runs != 12 || cleared.TaskLimits.RunSeconds != nil {
		t.Errorf("cleared = %+v", cleared.TaskLimits)
	}

	for name, limits := range map[string]map[string]any{
		"zero cost":         {"cost_usd": 0, "runs": nil, "run_seconds": nil},
		"negative cost":     {"cost_usd": -1, "runs": nil, "run_seconds": nil},
		"tiny cost":         {"cost_usd": 0.0000001, "runs": nil, "run_seconds": nil},
		"zero runs":         {"cost_usd": nil, "runs": 0, "run_seconds": nil},
		"zero seconds":      {"cost_usd": nil, "runs": nil, "run_seconds": 0},
		"missing run limit": {"cost_usd": nil, "runs": nil},
	} {
		body["task_limits"] = limits
		expectProblem(t, e.do(http.MethodPut, "/settings", body), http.StatusBadRequest, gen.ValidationFailed)
		_ = name
	}
	if got := decode[gen.Settings](t, e.do(http.MethodGet, "/settings", nil), http.StatusOK); *got.TaskLimits.Runs != 12 {
		t.Errorf("a refused body changed the limits: %+v", got.TaskLimits)
	}
}

func TestAResultWithADescriptionKeepsTheTaskLimits(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{
		"limits": map[string]any{"cost_usd": 2.5, "runs": 7, "run_seconds": 600},
	}), http.StatusOK)

	e.finishRun(start.RunID, `{"outcome":"no_questions","comment":"Done.","description":"## New text"}`)

	got := e.getTask(task.Id)
	if got.Description != "## New text" {
		t.Errorf("description = %q, want the one of the result", got.Description)
	}
	l := got.Limits
	if l == nil || l.CostUsd == nil || l.Runs == nil || l.RunSeconds == nil {
		t.Fatalf("limits = %+v, want all three kept", l)
	}
	if *l.CostUsd != 2.5 || *l.Runs != 7 || *l.RunSeconds != 600 {
		t.Errorf("limits = %v dollars, %v runs, %v seconds, want 2.5, 7, 600", *l.CostUsd, *l.Runs, *l.RunSeconds)
	}
}

func TestTaskLimitsUpdate(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.base()
	project := e.project("shop", w.Id)
	setDefaultLimits(t, e, map[string]any{"cost_usd": 10, "runs": 5, "run_seconds": nil})
	task := e.newTask(project.Id, "t")
	if task.Limits == nil || task.Limits.CostUsd != nil || task.Limits.Runs != nil {
		t.Fatalf("a new task has overrides: %+v", task.Limits)
	}

	got := decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{
		"limits": map[string]any{"cost_usd": 2.5, "runs": nil, "run_seconds": 600},
	}), http.StatusOK)
	// The override wins where it is set, the default fills the rest.
	eff := got.LimitsEffective
	if *got.Limits.CostUsd != 2.5 || got.Limits.Runs != nil || *eff.CostUsd != 2.5 || *eff.Runs != 5 || *eff.RunSeconds != 600 || eff.UsedRuns != 0 {
		t.Errorf("limits = %+v effective = %+v", got.Limits, eff)
	}
	// A patch without limits keeps them, a patch with null values clears them.
	kept := decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"title": "renamed"}), http.StatusOK)
	if *kept.Limits.CostUsd != 2.5 {
		t.Errorf("the title patch lost the limits: %+v", kept.Limits)
	}
	cleared := decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{
		"limits": map[string]any{"cost_usd": nil, "runs": nil, "run_seconds": nil},
	}), http.StatusOK)
	if cleared.Limits.CostUsd != nil || cleared.Limits.RunSeconds != nil || *cleared.LimitsEffective.CostUsd != 10 {
		t.Errorf("cleared = %+v / %+v", cleared.Limits, cleared.LimitsEffective)
	}
	for _, limits := range []map[string]any{
		{"cost_usd": 0, "runs": nil, "run_seconds": nil},
		{"cost_usd": nil, "runs": 0, "run_seconds": nil},
		{"cost_usd": nil, "runs": nil, "run_seconds": -5},
		{"cost_usd": 0.0000001, "runs": nil, "run_seconds": nil},
	} {
		expectProblem(t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"limits": limits}), http.StatusBadRequest, gen.ValidationFailed)
	}
}

func TestTokenStopAndLateUsage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		live     bool
		delivery *string
	}{{true, nil}, {true, ptr("push refused")}, {false, nil}} {
		live := tc.live
		e, project, runner := reportsEnv(t)
		settings := settingsBody(nil, nil, nil)
		settings["run_warning_tokens"], settings["run_stop_tokens"] = 5, 10
		decode[gen.Settings](t, e.do(http.MethodPut, "/settings", settings), http.StatusOK)
		task, start := e.running(project.Id)
		if start.RunStopTokens != 10 || start.CommandOutputChars != 30000 {
			t.Fatal("missing snapshot")
		}
		e.exec("UPDATE runs SET usage_requests=1, usage_input_tokens=10,usage_cache_creation_tokens=0,usage_cache_read_tokens=0,usage_output_tokens=0,usage_costed_requests=0,usage_cost_micros=0 WHERE id=$1", start.RunID)
		result := `{"outcome":"questions","comment":"Who?","questions":[{"id":"q","title":"Who","body":"Who?"}]}`
		fin := engine.RunFinished{StoppedByTokenLimit: live, Result: &result, Error: tc.delivery}
		if live {
			e.confirmPush(runner, start)
			commit := pushIntent(start).Commit
			if tc.delivery == nil {
				fin.VerifiedPush = commit
				fin.PushedCommit = &commit
				fin.Pushed = new(true)
			} else {
				fin.FailedPushes = []string{commit}
				fin.Result = nil
			}

		}
		for range 2 {
			if err := e.run(fin, start.RunID); err != nil {
				t.Fatal(err)
			}
		}
		code := "run_token_limit"
		if live {
			code = "needs_attention.limit_reached"
		}
		var notices int
		if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM comments WHERE task_id=$1 AND code=$2", task.Id, code).Scan(&notices); err != nil || notices != 1 {
			t.Fatalf("notices %d %v", notices, err)
		}
		got := e.getTask(task.Id)
		if live {
			e.tick()
			if e.confirmedPush(task.Id) != nil || got.BranchPushed != (tc.delivery == nil) || len(e.hub.starts) != 1 {
				t.Fatal("unsettled push or automatic retry")
			}
			if got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReasonLimitReached {
				t.Fatalf("expected limit, got %v %v", got.State, got.AttentionDetail)
			}
			if tc.delivery != nil && (got.AttentionDetail == nil || !strings.Contains(*got.AttentionDetail, *tc.delivery)) {
				t.Fatal("lost push refusal")
			}
			var stopped bool
			if err := e.pool.QueryRow(t.Context(), "SELECT state='stopped' AND failure IS NULL AND stopped_by_token_limit FROM runs WHERE id=$1", start.RunID).Scan(&stopped); err != nil || !stopped {
				t.Fatalf("stop %v %v", stopped, err)
			}
		} else if stepOf(got) != "answers" {
			t.Fatalf("late usage lost outcome: %s %v", stepOf(got), got.AttentionDetail)
		}
	}
}

func TestTokenGateAcrossProviders(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.choiceFlow(map[string]any{"provider": "codex"})
	runner := e.runnerWith("host", true, capacity{"codex", "codex-a", 1})
	setDefaultLimits(t, e.env, map[string]any{"runs": nil, "cost_usd": nil, "run_seconds": nil, "tokens": 7})
	task := e.newTask(project.Id, "token gate")
	e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
	e.endedRunOfTask(runner, task.Id, 10, 0)
	e.tick()
	e.tick()
	path := "/tasks/" + task.Id.String()
	expectProblem(t, e.do(http.MethodPost, path+"/retry", nil), http.StatusConflict, gen.InvalidState)
	got := e.getTask(task.Id)
	if len(e.hub.starts) != 0 || got.LimitsEffective == nil || *got.LimitsEffective.UsedTokens != 7 || *got.LimitsEffective.Reached != "tokens" {
		t.Fatalf("limits %+v starts %d", got.LimitsEffective, len(e.hub.starts))
	}
	report := decode[gen.TaskUsage](t, e.do(http.MethodGet, path+"/usage", nil), http.StatusOK)
	if l := report.LimitsEffective; l == nil || l.Tokens == nil || *l.Tokens != 7 || l.UsedTokens == nil || *l.UsedTokens != 7 {
		t.Fatalf("usage disagrees with task: %+v", l)
	}
	var notices int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM comments WHERE task_id=$1 AND code='needs_attention.limit_reached'", task.Id).Scan(&notices); err != nil || notices != 1 {
		t.Fatalf("notices %d %v", notices, err)
	}
	l := limits(nil, nil)
	l["tokens"] = 8
	decode[gen.Task](t, e.do(http.MethodPatch, path, map[string]any{"limits": l}), http.StatusOK)
	decode[gen.Task](t, e.do(http.MethodPost, path+"/retry", nil), http.StatusOK)
	e.tick()
	if start := e.hub.startOf(t, task.Id); start.TaskLimitTokens != 8 || start.AgentType != "codex" {
		t.Fatal("retry did not use new limit")
	}
}

func TestTokenDefaultsChangeDuringSelection(t *testing.T) {
	for _, tc := range []struct {
		name          string
		before, after int
	}{{"raise", 7, 8}, {"lower", 8, 7}, {"change", 9, 8}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			project := e.choiceFlow(map[string]any{"provider": "codex"})
			runner := e.runnerWith("host", true, capacity{"codex", "codex-a", 1})
			e.exec("UPDATE settings SET task_limit_tokens=$1", tc.before)
			task := e.newTask(project.Id, "selection")
			e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
			e.endedRunOfTask(runner, task.Id, 10, 0)
			e.hub.onConnected = func() {
				e.exec("UPDATE settings SET task_limit_tokens=$1, command_output_chars=4567,run_warning_tokens=123,run_stop_tokens=456", tc.after)
			}
			e.tick()
			e.tick()
			if tc.after == 7 {
				if len(e.hub.starts) != 0 || e.getTask(task.Id).State != gen.TaskStateNeedsAttention {
					t.Fatal("lowered allowance ignored")
				}
				return
			}
			if start := e.hub.startOf(t, task.Id); start.TaskLimitTokens != 8 || start.CommandOutputChars != 4567 || start.RunWarningTokens != 123 || start.RunStopTokens != 456 {
				t.Fatal("stale thresholds")
			}
		})
	}
}

func TestTaskTokenSumsRoundEachAttempt(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.choiceFlow(map[string]any{"provider": "codex"})
	runner := e.runnerWith("host", true, capacity{"codex", "codex-a", 1})
	task := e.newTask(project.Id, "rounding")
	other := e.newTask(project.Id, "excluded")
	e.endedRunOfTask(runner, other.Id, 10, 0)
	e.endedRunOfTask(runner, task.Id, 10, 0)
	e.exec("UPDATE runs SET not_sent=true")
	e.endedRunOfTask(runner, other.Id, 10, 0)
	var want int64
	for i, r := range []usage.Report{{CacheReadTokens: 10}, {CacheReadTokens: 10}, {InputTokens: 1 << 50, OutputTokens: 1 << 48, CacheCreationTokens: 7, CacheReadTokens: 19}} {
		e.endedRunOfTask(runner, task.Id, i+1, 0)
		e.exec(`UPDATE runs SET usage_input_tokens=$1,usage_output_tokens=$2,usage_cache_creation_tokens=$3,usage_cache_read_tokens=$4 WHERE ended_at-started_at=make_interval(secs=>$5::int)`, r.InputTokens, r.OutputTokens, r.CacheCreationTokens, r.CacheReadTokens, i+1)
		want += r.WeightedTokens()
		got, err := sqlcgen.New(e.pool).TaskLimitSums(t.Context(), &task.Id)
		if err != nil || got.Tokens != want || got.Runs != int64(i+1) {
			t.Fatalf("sums %+v want %d err %v", got, want, err)
		}
	}
}
