// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestAnUnsentStartUsesNoRunOfTheLimit(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	e.runnerOf("r1", "a", 1, true)
	setDefaultLimits(t, e.env, map[string]any{"runs": 1, "cost_usd": nil, "run_seconds": nil})
	task := e.started(project.Id)

	e.hub.failStart = engine.ErrRunnerGone
	e.tick()
	e.tick()
	got := e.getTask(task.Id)
	if got.State != gen.TaskStateActive || got.LimitsEffective == nil || got.LimitsEffective.UsedRuns != 0 {
		t.Fatalf("after two unsent starts: %s, limits %+v", got.State, got.LimitsEffective)
	}
	e.hub.failStart = nil
	e.tick()
	if len(e.hub.starts) != 1 {
		t.Fatalf("starts = %d, want 1", len(e.hub.starts))
	}
	// A run that reached the runner counts, also when it is lost.
	if err := e.svc.LoseRun(t.Context(), e.hub.lastStart(t).RunID, "gone", engine.LossNotReported); err != nil {
		t.Fatal(err)
	}
	e.tick()
	if got := e.getTask(task.Id); got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReasonLimitReached {
		t.Errorf("after a lost run: %s %v, want limit_reached", got.State, got.AttentionReason)
	}
}

// The runner connects again between the commit of the run and its start frame, so the
// run is already lost when the send fails.
func TestAnUnsentStartThatAReconnectEndedUsesNoRunOfTheLimit(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	runner := e.runnerOf("r1", "a", 1, true)
	setDefaultLimits(t, e.env, map[string]any{"runs": 1, "cost_usd": nil, "run_seconds": nil})
	task := e.started(project.Id)
	e.hub.failStart = engine.ErrRunnerGone
	e.hub.onStart = func() {
		if _, err := e.svc.Reports().RunnerConnected(t.Context(), runner, engine.Hello{}); err != nil {
			t.Errorf("RunnerConnected: %v", err)
		}
	}
	e.tick()
	if n := e.count("SELECT count(*) FROM runs WHERE state = 'lost'"); n != 1 {
		t.Fatalf("lost runs = %d, want 1", n)
	}
	if got := e.getTask(task.Id); got.LimitsEffective == nil || got.LimitsEffective.UsedRuns != 0 {
		t.Errorf("limits = %+v, want no used run", got.LimitsEffective)
	}
}

// A start frame above the limit stays above it, so the start is not tried again.
func TestAStartFrameAboveTheLimitNeedsAttention(t *testing.T) {
	t.Parallel()
	const detail = "The start frame of the run has 2100378 bytes, and at most 2097152 are allowed. " +
		"Answers of people are never cut, so this task cannot go on as it is. Continue the work in a new task."
	tooLarge := fmt.Errorf("send the start: %w", &wire.FrameTooLargeError{Size: 2100378, Limit: wire.MaxTextFrame})
	needsAttention := func(t *testing.T, e *schedEnv, id uuid.UUID, runs int) {
		t.Helper()
		got := e.getTask(id)
		if got.State != gen.TaskStateNeedsAttention || got.AttentionReason == nil || string(*got.AttentionReason) != "brief_too_large" {
			t.Fatalf("task = %s %v, want needs_attention brief_too_large", got.State, got.AttentionReason)
		}
		if got.AttentionDetail == nil || *got.AttentionDetail != detail {
			t.Errorf("detail = %v", got.AttentionDetail)
		}
		if n := e.count("SELECT count(*) FROM runs"); n != runs {
			t.Errorf("runs = %d, want %d", n, runs)
		}
	}

	t.Run("a new task", func(t *testing.T) {
		t.Parallel()
		e := newSchedEnv(t)
		project := e.project("shop", e.workflow("flow", "build").Id)
		e.runnerOf("r1", "a", 1, true)
		task := e.started(project.Id)
		e.hub.failStart = tooLarge
		e.tick()
		needsAttention(t, e, task.Id, 1)
		if n := e.count("SELECT count(*) FROM runs WHERE state = 'lost' AND not_sent AND failure_detail = $1", detail); n != 1 {
			t.Errorf("lost unsent runs with the detail = %d, want 1", n)
		}
		if n := e.count("SELECT count(*) FROM task_step_counters WHERE task_id = $1 AND failures > 0", task.Id); n != 0 {
			t.Errorf("counted failures = %d", n)
		}
		if n := e.count("SELECT count(*) FROM comments WHERE task_id = $1 AND code = 'needs_attention.brief_too_large' AND body = $2", task.Id, detail); n != 1 {
			t.Errorf("system comments = %d, want 1", n)
		}
		if id := e.runnerOfTask(task.Id); id != nil {
			t.Errorf("the binding of this start stays: %v", id)
		}
		e.tick()
		needsAttention(t, e, task.Id, 1)

		decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/retry", nil), http.StatusOK)
		e.tick()
		e.tick()
		needsAttention(t, e, task.Id, 2)
	})

	t.Run("a task that was bound before keeps its runner", func(t *testing.T) {
		t.Parallel()
		e := newSchedEnv(t)
		project := e.project("shop", e.workflow("flow", "build", "review").Id)
		runner := e.runnerOf("r1", "a", 1, true)
		task := e.started(project.Id)
		e.tick()
		e.hub.failStart = tooLarge
		e.finishRun(e.hub.lastStart(t).RunID, okResult("ok"))
		e.tick()
		needsAttention(t, e, task.Id, 2)
		if id := e.runnerOfTask(task.Id); id == nil || *id != runner {
			t.Errorf("runner = %v, want %v", id, runner)
		}
	})
}

// An unsent start says nothing about the work of the task: the run before it decides.
func TestAnUnsentStartPutsNoWorkAtRisk(t *testing.T) {
	t.Parallel()
	unsentAfterSuccess := func(t *testing.T) (*schedEnv, uuid.UUID, uuid.UUID) {
		t.Helper()
		e := newSchedEnv(t)
		project := e.project("shop", e.workflow("flow", "build", "review").Id)
		runner := e.runnerOf("r1", "a", 1, true)
		e.runnerOf("r2", "b", 0, true) // The project keeps a runner after the delete.
		task := e.started(project.Id)
		e.tick()
		e.hub.failStart = engine.ErrRunnerGone
		e.finishRun(e.hub.lastStart(t).RunID, okResult("ok"))
		e.tick()
		if n := e.count("SELECT count(*) FROM runs WHERE state = 'lost'"); n != 1 {
			t.Fatalf("unsent runs = %d, want 1", n)
		}
		return e, runner, task.Id
	}
	t.Run("a paused runner releases the task", func(t *testing.T) {
		t.Parallel()
		e, runner, task := unsentAfterSuccess(t)
		e.switchRunner(runner, false)
		e.tick()
		if id := e.runnerOfTask(task); id != nil {
			t.Errorf("the task is still on %v", id)
		}
	})
	t.Run("the runner can be deleted", func(t *testing.T) {
		t.Parallel()
		e, runner, _ := unsentAfterSuccess(t)
		e.exec("UPDATE runners SET enabled = false WHERE id = $1", runner)
		if rec := e.do(http.MethodDelete, runnerPath(runner), nil); rec.Code != http.StatusNoContent {
			t.Errorf("delete = %d %s", rec.Code, rec.Body)
		}
	})
	t.Run("a deleted runner is repaired without a loss", func(t *testing.T) {
		t.Parallel()
		e, runner, task := unsentAfterSuccess(t)
		e.exec("UPDATE runners SET enabled = false, deleted_at = now() WHERE id = $1", runner)
		e.tick()
		if got := e.getTask(task); got.State != gen.TaskStateActive || got.RunnerId != nil {
			t.Errorf("task = %s on %v, want active on none", got.State, got.RunnerId)
		}
	})
	t.Run("its family wrote nothing", func(t *testing.T) {
		t.Parallel()
		e := newSchedEnv(t)
		project := e.project("shop", e.workflow("flow", "build").Id)
		e.runnerOf("r1", "a", 1, true)
		task := e.started(project.Id)
		e.hub.failStart = engine.ErrRunnerGone
		e.tick()
		if rows, err := sqlcgen.New(e.pool).ListWriterFamilies(t.Context(), &task.Id); err != nil || len(rows) != 0 {
			t.Errorf("writer families = %+v, %v, want none", rows, err)
		}
	})
}

// fullPage is the page size of the lists a pass reads.
const fullPage = 500

func TestBlockedChecksHideNoOther(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.checkFlow().Id)
	away, here := e.runnerOf("away", "a", 1, false), e.runnerOf("here", "b", 1, true)
	add := func(n int, runner uuid.UUID) {
		t.Helper()
		e.exec(`INSERT INTO tasks (project_id, title, state, step_key, step_status, step_entered_at, runner_id, created_by, pull_request_url)
			SELECT $1, 'task', 'active', 'ci', 'checking', $2, $3, 'agent', 'https://github.com/example/shop/pull/7' FROM generate_series(1, $4::int)`,
			project.Id, e.clock.Now(), runner, n)
	}
	add(fullPage, away)
	add(1, here)
	e.tick()
	if len(e.hub.checks) != 1 {
		t.Errorf("checks sent = %d, want the one of the connected runner", len(e.hub.checks))
	}
}

func TestWaitingOpinionsHideNoOther(t *testing.T) {
	t.Parallel()
	e := newOpinionEnv(t, 1)
	e.hub.disconnect(e.runner)
	// The jobs of a project whose only runner is away wait in front of one that can start.
	e.exec(`WITH t AS (
			INSERT INTO tasks (project_id, title, state, created_by) SELECT $1, 'task', 'backlog', 'agent' FROM generate_series(1, $3::int) RETURNING id),
		r AS (INSERT INTO opinion_rounds (task_id, requested_by_user_id, subject) SELECT id, $2, 's' FROM t RETURNING id)
		INSERT INTO opinion_jobs (round_id, kind, number, choice, waiting_since)
		SELECT id, 'opinion', 1, '{"provider":"claude","model":"opus"}', $4 FROM r`, e.project.Id, e.user.ID, fullPage, e.clock.Now())
	e.exec("INSERT INTO project_runners (project_id, runner_id) VALUES ($1, $2)", e.project.Id, e.runner)
	e.runnerOf("r2", "other", 1, true)
	other := e.schedEnv.project("other", e.project.WorkflowId)
	task := e.newTask(other.Id, "Other")
	e.exec("UPDATE tasks SET state = 'backlog', description = 'Text.' WHERE id = $1", task.Id)
	e.task = e.getTask(task.Id)
	e.askModels("opus", "sonnet")
	e.tick()
	if len(e.hub.starts) != 1 {
		t.Errorf("starts = %d, want the opinion of the other project", len(e.hub.starts))
	}
}

func TestAlertedTasksHideNoNewer(t *testing.T) {
	t.Parallel()
	e := newAlarmEnv(t, 10*time.Minute)
	project := e.project("shop", e.workflow("flow", "build").Id)
	add := func(n int) {
		t.Helper()
		e.exec(`INSERT INTO tasks (project_id, title, state, step_key, step_status, step_entered_at, created_by)
			SELECT $1, 'task', 'active', 'build', 'waiting', $2, 'agent' FROM generate_series(1, $3::int)`, project.Id, e.clock.Now(), n)
	}
	// All of the first page wait since the same moment.
	add(fullPage + 1)
	e.clock.Advance(time.Minute)
	add(1)
	e.clock.Advance(11 * time.Minute)
	e.tick()
	e.tick()
	if n := len(e.alerts.all()); n != fullPage+2 {
		t.Errorf("alerts = %d, want one for each of the %d tasks", n, fullPage+2)
	}
}

func TestTasksOfARunnerThatIsNotReadyHideNoOther(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	broken, back := e.runnerOf("broken", "a", 1, true), e.runnerOf("back", "b", 1, true)
	e.exec("UPDATE runners SET not_ready_cause = 'disk', not_ready_reason = 'full', not_ready_since = now() WHERE id = $1", broken)
	add := func(n int, runner uuid.UUID) {
		t.Helper()
		e.exec(`INSERT INTO tasks (project_id, title, state, attention_reason, step_key, runner_id, created_by)
			SELECT $1, 'task', 'needs_attention', 'runner_lost', 'build', $2, 'agent' FROM generate_series(1, $3::int)`, project.Id, runner, n)
	}
	add(fullPage, broken)
	add(1, back)
	e.tick()
	if len(e.hub.starts) != 1 {
		t.Errorf("starts = %d, want the task of the runner that is back", len(e.hub.starts))
	}
}
