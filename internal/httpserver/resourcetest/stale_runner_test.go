// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// A refusal can commit while a tick runs: the tick has then read the runner as
// ready and sees the task waiting again. The hook of the hub forces this order.
func TestARefusalDuringATickStartsNoSecondRun(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name     string
		refuse   func(e *schedEnv, runner, run uuid.UUID)
		notReady bool
	}{
		{"the runner is not ready", func(e *schedEnv, runner, run uuid.UUID) { e.refuseHost(runner, run) }, true},
		{"the runner is in the hold-off", func(e *schedEnv, runner, run uuid.UUID) { e.refuse(runner, run, "mise install failed") }, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			w := e.workflow("flow", "build")
			project := e.project("shop", w.Id)
			// Two slots: the tick counts the busy ones before the hook, so one would look taken.
			runner := e.runnerOf("r1", "a", 2, true)
			task := e.started(project.Id)
			e.tickOnly()
			run := e.hub.lastStart(t).RunID

			e.hub.onConnected = func() { tt.refuse(e, runner, run) }
			e.tickOnly()

			if n := len(e.hub.started()); n != 1 {
				t.Errorf("runs started = %d, want only the refused one", n)
			}
			got := e.getTask(task.Id)
			if _, status := e.state(task.Id); status != "waiting" {
				t.Errorf("status = %s, want waiting", status)
			}
			if !tt.notReady {
				return
			}
			if len(got.RunnersNotReady) != 1 || got.RunnersNotReady[0].RunnerId != runner {
				t.Errorf("runners not ready = %+v", got.RunnersNotReady)
			}
			e.reportReady(runner)
			e.tickOnly()
			if n := len(e.hub.started()); n != 2 {
				t.Errorf("runs started after ready = %d, want 2", n)
			}
		})
	}
}

// A check step opens on a runner in the hold-off, but not on one that is not ready.
func TestACheckOpensInTheHoldOffButNotOnARunnerThatIsNotReady(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		block func(e *schedEnv, runner uuid.UUID)
		opens int
	}{
		{"hold-off", func(e *schedEnv, runner uuid.UUID) {
			e.exec("UPDATE runners SET refused_reason = 'r', refused_until = $1 WHERE id = $2", e.clock.Now().Add(engine.RefusalHoldOff), runner)
		}, 1},
		{"not ready", func(e *schedEnv, runner uuid.UUID) {
			e.exec("UPDATE runners SET not_ready_cause = 'login', not_ready_reason = 'r', not_ready_since = now() WHERE id = $1", runner)
		}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			steps := []map[string]any{
				agentStep("build"),
				{
					"key": "ci", "name": "CI", "type": "check", "check": map[string]any{"action": "wait_for_ci"},
					"outcomes": []map[string]any{{"key": "ok", "to": "next"}, {"key": "failed", "to": "build"}},
				},
			}
			w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "c", "steps": steps}), http.StatusCreated)
			project := e.project("shop", w.Id)
			runner := e.runnerOf("r1", "a", 1, true)
			task := e.started(project.Id)
			e.tick()
			e.finishRun(e.hub.lastStart(t).RunID, `{"outcome":"ok","comment":"Done.","pull_request_url":"https://github.com/example/shop/pull/7"}`)
			if _, status := e.state(task.Id); status != "checking" {
				t.Fatalf("status = %s, want checking", status)
			}
			// The task waits on the check step without a check, so the tick opens one.
			e.exec("DELETE FROM checks WHERE task_id = $1", task.Id)

			e.hub.onConnected = func() { tt.block(e, runner) }
			e.tickOnly()

			if n := e.count("SELECT count(*) FROM checks"); n != tt.opens {
				t.Errorf("checks = %d, want %d", n, tt.opens)
			}
		})
	}
}
