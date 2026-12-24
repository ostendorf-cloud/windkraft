// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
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
