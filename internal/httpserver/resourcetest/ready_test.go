// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// allStarts are the start frames the hub got so far.
func (h *fakeHub) allStarts() []engine.RunStart {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.starts)
}

func (e *schedEnv) refuseHost(runner, run uuid.UUID) {
	e.t.Helper()
	host := &engine.HostFailure{Cause: gen.Login, RepositoryURL: "https://github.com/acme/shop"}
	if _, err := e.svc.Reports().RunRefused(e.t.Context(), runner, run, engine.Refusal{Reason: "git fetch: Authentication failed", Host: host}); err != nil {
		e.t.Fatalf("RunRefused: %v", err)
	}
}

func (e *schedEnv) reportReady(runner uuid.UUID) {
	e.t.Helper()
	if err := e.svc.Reports().RunnerReady(e.t.Context(), runner); err != nil {
		e.t.Fatalf("RunnerReady: %v", err)
	}
}

func TestARunnerThatIsNotReadyTakesNoWorkAndTheTasksWait(t *testing.T) {
	t.Parallel()
	const count = 11
	e := newAlarmEnv(t, 15*time.Minute)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("broken", "a", count, true)
	var tasks []gen.Task
	for range count {
		tasks = append(tasks, e.started(project.Id))
	}
	e.tickOnly()
	starts := e.hub.allStarts()
	if len(starts) != count {
		t.Fatalf("starts = %d", len(starts))
	}
	for _, s := range starts {
		e.refuseHost(runner, s.RunID)
	}

	for _, task := range tasks {
		got := e.getTask(task.Id)
		if got.State != gen.TaskStateActive || got.RunnerId != nil {
			t.Fatalf("task = %s, runner %v", got.State, got.RunnerId)
		}
		if len(got.RunnersNotReady) != 1 || got.RunnersNotReady[0].RunnerId != runner || got.RunnersNotReady[0].Name != "broken" ||
			got.RunnersNotReady[0].Cause != gen.Login || got.RunnersNotReady[0].Reason != "git fetch: Authentication failed" {
			t.Fatalf("runners not ready = %+v", got.RunnersNotReady)
		}
	}
	if n := e.count(`SELECT count(*) FROM runs WHERE failure IS NOT NULL`); n != 0 {
		t.Errorf("failed runs = %d", n)
	}
	if n := e.count(`SELECT count(*) FROM notifications WHERE kind = 'runner_not_ready' AND runner_id = '` + runner.String() + `' AND title = 'broken' AND reason = 'login' AND audience = 'person'`); n != 1 {
		t.Errorf("notifications about the runner = %d", n)
	}
	if n := e.count(`SELECT count(*) FROM notifications`); n != 1 {
		t.Errorf("notifications = %d", n)
	}
	got := decode[gen.Runner](t, e.do(http.MethodGet, "/runners/"+runner.String(), nil), http.StatusOK)
	if got.NotReady == nil || got.NotReady.Cause != gen.Login || got.Refused != nil {
		t.Errorf("runner: not_ready %+v, refused %+v", got.NotReady, got.Refused)
	}

	// Long past the hold-off and the alarm threshold: no run and no alert per task.
	e.clock.Advance(time.Hour)
	e.tickOnly()
	if n := len(e.hub.allStarts()); n != count {
		t.Errorf("runs started = %d", n)
	}
	// The history names the runner, not a missing slot.
	if got := e.stays(tasks[0].Id); got[len(got)-1] != "active/waiting/runner_not_ready*" {
		t.Errorf("stays = %q", got)
	}
	e.expect("runner_not_ready/firing")
	a := e.alerts.all()[0]
	if a.Severity != engine.SeverityWarning || a.Reason != "login" || a.RunnerID == nil || *a.RunnerID != runner ||
		a.Message != "Runner broken is not ready: git fetch: Authentication failed" {
		t.Errorf("alert = %+v", a)
	}

	e.reportReady(runner)
	e.reportReady(runner)
	e.expect("runner_not_ready/firing", "runner_not_ready/resolved")
	e.tickOnly()
	if n := len(e.hub.allStarts()); n != 2*count {
		t.Errorf("runs started after ready = %d, want %d", n, 2*count)
	}
	if got := e.getTask(tasks[0].Id); len(got.RunnersNotReady) != 0 {
		t.Errorf("runners not ready = %+v", got.RunnersNotReady)
	}
}

func TestAWaitingTaskAlertsOnceAlsoWhenItsRunnerWasNotReadyInBetween(t *testing.T) {
	t.Parallel()
	e := newAlarmEnv(t, 15*time.Minute)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("box", "a", 1, true)
	e.started(project.Id)
	e.started(project.Id)
	e.tickOnly() // The one slot is taken, the second task waits.
	e.clock.Advance(16 * time.Minute)
	e.tickOnly()
	e.expect("task_waiting_too_long/firing")

	e.exec("UPDATE runners SET not_ready_cause = 'login', not_ready_reason = 'r', not_ready_since = now() WHERE id = $1", runner)
	e.tickOnly()
	e.exec("UPDATE runners SET not_ready_cause = NULL, not_ready_reason = NULL, not_ready_since = NULL WHERE id = $1", runner)
	e.tickOnly()
	e.expect("task_waiting_too_long/firing")
}

func TestAnotherRunnerTakesTheTasksOfOneThatIsNotReady(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	broken := e.runnerOf("broken", "a", 3, true)
	for range 3 {
		e.started(project.Id)
	}
	e.tickOnly()
	for _, s := range e.hub.allStarts() {
		e.refuseHost(broken, s.RunID)
	}
	healthy := e.runnerOf("healthy", "b", 3, true)
	e.tickOnly()
	if n := e.count(`SELECT count(*) FROM tasks WHERE runner_id = '` + healthy.String() + `'`); n != 3 {
		t.Errorf("tasks on the healthy runner = %d", n)
	}
}

// A task that ran before leaves its runner only when the last run whose agent
// started succeeded, and never to a runner that may read more.
func TestATaskThatRanMovesFromARunnerThatIsNotReadyOnlyWithoutALoss(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		succeeded, readAccess, moves bool
	}{
		{succeeded: true, readAccess: true, moves: true},
		{succeeded: false, readAccess: true, moves: false},
		{succeeded: true, readAccess: false, moves: false},
	} {
		t.Run(fmt.Sprintf("succeeded %t, read access of the first %t", tt.succeeded, tt.readAccess), func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			w := e.workflow("flow", "build", "review")
			project := e.project("shop", w.Id)
			first := e.runnerOf("first", "a", 1, true)
			e.exec("UPDATE runners SET read_access = $1 WHERE id = $2", tt.readAccess, first)
			task := e.started(project.Id)
			e.tick()
			run := e.hub.lastStart(t).RunID
			if tt.succeeded {
				e.finishRun(run, okResult("ok"))
			} else {
				one := 1
				if err := e.run(engine.RunFinished{ExitCode: &one}, run); err != nil {
					t.Fatal(err)
				}
			}
			e.tickOnly()
			next := e.hub.lastStart(t)
			if next.RunID == run {
				t.Fatal("no next run")
			}
			e.refuseHost(first, next.RunID)
			second := e.runnerOf("second", "b", 1, true)
			e.tickOnly()

			bound := e.runnerOfTask(task.Id)
			want := first
			if tt.moves {
				want = second
			}
			if bound == nil || *bound != want {
				t.Errorf("bound to %v, want %v", bound, want)
			}
		})
	}
}
