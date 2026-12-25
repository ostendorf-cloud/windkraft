// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// tickOnly runs the scheduler and sends no started frame: the run stays starting.
func (e *schedEnv) tickOnly() {
	e.t.Helper()
	if err := e.svc.Tick(e.t.Context()); err != nil {
		e.t.Fatalf("Tick: %v", err)
	}
}

func (e *schedEnv) refuse(runner, run uuid.UUID, reason string) bool {
	e.t.Helper()
	ok, err := e.svc.Reports().RunRefused(e.t.Context(), runner, run, engine.Refusal{Reason: reason})
	if err != nil {
		e.t.Fatalf("RunRefused: %v", err)
	}
	return ok
}

func (e *schedEnv) refusedOf(runner uuid.UUID) (reason *string, until *time.Time) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.t.Context(), "SELECT refused_reason, refused_until FROM runners WHERE id = $1", runner).Scan(&reason, &until); err != nil {
		e.t.Fatal(err)
	}
	return reason, until
}

func TestRefusedRunWaitsAgainWithoutAFailureAndHoldsTheRunnerOff(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r1", "a", 1, true)
	task := e.started(project.Id)

	e.tickOnly()
	start := e.hub.lastStart(t)
	if !e.refuse(runner, start.RunID, "the required plugin skills@market is not loaded") {
		t.Fatal("the refusal was not accepted")
	}

	// The run is lost without a failure and the task waits again, unbound.
	var state, detail string
	var failure *string
	if err := e.pool.QueryRow(t.Context(), "SELECT state, failure, failure_detail FROM runs WHERE id = $1", start.RunID).Scan(&state, &failure, &detail); err != nil {
		t.Fatal(err)
	}
	if state != "lost" || failure != nil || detail != "Refused by the runner: the required plugin skills@market is not loaded" {
		t.Errorf("run = %q, failure %v, detail %q", state, failure, detail)
	}
	if st, status := e.state(task.Id); st != "active" || status != "waiting" {
		t.Errorf("task = %s/%s", st, status)
	}
	var failures int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM task_step_counters WHERE task_id = $1 AND failures > 0", task.Id).Scan(&failures); err != nil || failures != 0 {
		t.Errorf("failures = %d, %v", failures, err)
	}
	var bound *uuid.UUID
	var ended bool
	if err := e.pool.QueryRow(t.Context(), "SELECT t.runner_id, s.ended FROM tasks t JOIN sessions s ON s.task_id = t.id WHERE t.id = $1", task.Id).Scan(&bound, &ended); err != nil {
		t.Fatal(err)
	}
	if bound != nil || !ended {
		t.Errorf("task bound to %v, session ended %v: want unbound and ended", bound, ended)
	}

	// The runner has the reason and the end of the hold-off, and the API shows both.
	reason, until := e.refusedOf(runner)
	if reason == nil || *reason != "the required plugin skills@market is not loaded" || until == nil || until.Sub(e.clock.Now().Add(engine.RefusalHoldOff)).Abs() >= time.Millisecond {
		t.Fatalf("refused = %v until %v", reason, until)
	}
	got := decode[gen.Runner](t, e.do(http.MethodGet, "/runners/"+runner.String(), nil), http.StatusOK)
	if got.Refused == nil || got.Refused.Reason != *reason || got.Refused.Until.Sub(*until).Abs() > time.Millisecond {
		t.Errorf("API refused = %+v", got.Refused)
	}

	// The scheduler gives the runner nothing until the hold-off ends.
	e.tickOnly()
	e.clock.Advance(engine.RefusalHoldOff - time.Minute)
	e.tickOnly()
	if n := len(e.hub.started()); n != 1 {
		t.Fatalf("runs started during the hold-off = %d, want only the refused one", n)
	}
	e.clock.Advance(2 * time.Minute)
	e.tickOnly()
	if n := len(e.hub.started()); n != 2 {
		t.Errorf("runs started after the hold-off = %d, want 2", n)
	}
}

func TestRefusedRunGoesToAnotherRunner(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	broken := e.runnerOf("broken", "a", 4, true)
	task := e.started(project.Id)
	e.tickOnly()
	start := e.hub.lastStart(t)
	e.refuse(broken, start.RunID, "git cannot sign a commit")

	healthy := e.runnerOf("healthy", "b", 1, true)
	e.tickOnly()
	if last := e.hub.lastStart(t); last.TaskID != task.Id || last.RunID == start.RunID {
		t.Fatalf("last start = %+v", last)
	}
	var bound uuid.UUID
	if err := e.pool.QueryRow(t.Context(), "SELECT runner_id FROM tasks WHERE id = $1", task.Id).Scan(&bound); err != nil || bound != healthy {
		t.Errorf("task bound to %v, want the healthy runner %v (%v)", bound, healthy, err)
	}
}

func TestRefusedRunOfATaskThatRanBeforeStaysBound(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r1", "a", 1, true)
	task := e.started(project.Id)

	// The first run starts and fails once: the task repeats it on the same runner.
	e.tick()
	first := e.hub.lastStart(t)
	one := 1
	if err := e.run(engine.RunFinished{ExitCode: &one}, first.RunID); err != nil {
		t.Fatal(err)
	}
	e.tickOnly()
	second := e.hub.lastStart(t)
	if second.RunID == first.RunID {
		t.Fatal("the run was not repeated")
	}
	e.refuse(runner, second.RunID, "mise install failed")

	var bound *uuid.UUID
	var failures int
	if err := e.pool.QueryRow(t.Context(), "SELECT runner_id FROM tasks WHERE id = $1", task.Id).Scan(&bound); err != nil {
		t.Fatal(err)
	}
	if bound == nil || *bound != runner {
		t.Errorf("task bound to %v: its workspace is on %v", bound, runner)
	}
	if err := e.pool.QueryRow(t.Context(), "SELECT coalesce(max(failures), 0) FROM task_step_counters WHERE task_id = $1", task.Id).Scan(&failures); err != nil || failures != 1 {
		t.Errorf("failures = %d, %v: only the first run failed", failures, err)
	}
	if st, status := e.state(task.Id); st != "active" || status != "waiting" {
		t.Errorf("task = %s/%s", st, status)
	}
}

func TestRefusalOfAnotherRunnerOrARunThatIsNotStartingChangesNothing(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r1", "a", 2, true)
	other := e.runnerOf("r2", "b", 2, false)
	task := e.started(project.Id)

	e.tick() // the run starts and the started frame arrives
	start := e.hub.lastStart(t)
	if e.refuse(runner, start.RunID, "late") {
		t.Error("a run that is running was refused")
	}
	if e.refuse(other, start.RunID, "not mine") {
		t.Error("a run of another runner was refused")
	}
	if e.refuse(runner, uuid.New(), "unknown") {
		t.Error("an unknown run was refused")
	}
	if st, status := e.state(task.Id); st != "active" || status != "running" {
		t.Errorf("task = %s/%s", st, status)
	}
	for _, id := range []uuid.UUID{runner, other} {
		if reason, until := e.refusedOf(id); reason != nil || until != nil {
			t.Errorf("runner %v has refused %v until %v", id, reason, until)
		}
	}

	// A repeated frame of a run that was refused changes nothing.
	e2 := newSchedEnv(t)
	w2 := e2.workflow("flow", "build")
	p2 := e2.project("shop", w2.Id)
	r2 := e2.runnerOf("r1", "a", 1, true)
	e2.started(p2.Id)
	e2.tickOnly()
	s2 := e2.hub.lastStart(t)
	if !e2.refuse(r2, s2.RunID, "once") || e2.refuse(r2, s2.RunID, "twice") {
		t.Error("the second refusal of one run was accepted, or the first was not")
	}
}

func (e *schedEnv) noReadAccess(runner uuid.UUID) {
	e.t.Helper()
	e.exec("UPDATE runners SET read_access = false WHERE id = $1", runner)
}

// keptTask lets a runner without read access refuse the first start of a task
// while no other runner exists.
func keptTask(t *testing.T) (e *schedEnv, narrow, task uuid.UUID) {
	t.Helper()
	e = newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	narrow = e.runnerOf("narrow", "a", 1, true)
	e.noReadAccess(narrow)
	task = e.started(project.Id).Id
	e.tickOnly()
	if !e.refuse(narrow, e.hub.lastStart(t).RunID, "mise install failed") {
		t.Fatal("the refusal was not accepted")
	}
	return e, narrow, task
}

// wantKept checks that the task stays with the runner after the next pass, that
// its session has ended and that no other run started.
func (e *schedEnv) wantKept(task, runner uuid.UUID) {
	e.t.Helper()
	e.tickOnly()
	if bound := e.runnerOfTask(task); bound == nil || *bound != runner {
		e.t.Errorf("task bound to %v, want %v", bound, runner)
	}
	if n := e.count("SELECT count(*) FROM sessions WHERE NOT ended"); n != 0 {
		e.t.Errorf("open sessions = %d", n)
	}
	if n := e.count("SELECT count(*) FROM runs"); n != 1 {
		e.t.Errorf("runs = %d, want only the one that did not start", n)
	}
}

func TestARefusedStartKeepsATaskOnARunnerWithoutReadAccess(t *testing.T) {
	t.Parallel()
	for name, refuse := range map[string]func(e *schedEnv, runner, run uuid.UUID){
		"refusal":    func(e *schedEnv, runner, run uuid.UUID) { e.refuse(runner, run, "mise install failed") },
		"host cause": (*schedEnv).refuseHost,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			w := e.workflow("flow", "build")
			project := e.project("shop", w.Id)
			narrow := e.runnerOf("narrow", "a", 1, true)
			e.noReadAccess(narrow)
			task := e.started(project.Id)
			e.tickOnly()
			run := e.hub.lastStart(t).RunID
			e.runnerOf("wide", "b", 1, true)
			refuse(e, narrow, run)
			e.wantKept(task.Id, narrow)
		})
	}
}

func TestAnUnsentStartKeepsATaskOnARunnerWithoutReadAccess(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	narrow := e.runnerOf("narrow", "a", 1, true)
	e.noReadAccess(narrow)
	task := e.started(project.Id)

	e.hub.failStart = engine.ErrRunnerGone
	e.tickOnly()
	e.hub.failStart = nil
	e.hub.disconnect(narrow)
	e.runnerOf("wide", "b", 1, true)
	e.wantKept(task.Id, narrow)
}

func TestAKeptTaskMovesToAnotherRunnerWithoutReadAccess(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	broken := e.runnerOf("broken", "a", 1, true)
	e.noReadAccess(broken)
	task := e.started(project.Id)
	e.tickOnly()
	e.refuseHost(broken, e.hub.lastStart(t).RunID)
	other := e.runnerOf("other", "b", 1, true)
	e.noReadAccess(other)
	e.tickOnly()
	if bound := e.runnerOfTask(task.Id); bound == nil || *bound != other {
		t.Errorf("task bound to %v, want %v", bound, other)
	}
}

func TestAPersonMovesAKeptTaskToARunnerWithReadAccess(t *testing.T) {
	t.Parallel()
	e, _, task := keptTask(t)
	got := e.getTask(task)
	if !slices.Contains(got.Actions, gen.Rebind) {
		t.Errorf("actions = %v, want rebind", got.Actions)
	}
	if want := "Refused by the runner: mise install failed"; got.KeptOnRunnerReason == nil || *got.KeptOnRunnerReason != want {
		t.Errorf("kept on runner reason = %v, want %q", got.KeptOnRunnerReason, want)
	}

	wide := e.runnerOf("wide", "b", 1, true)
	moved := decode[gen.Task](t, e.rebind(task, wide), http.StatusOK)
	if moved.RunnerId == nil || *moved.RunnerId != wide || moved.KeptOnRunnerReason != nil {
		t.Errorf("moved task: runner %v, reason %v", moved.RunnerId, moved.KeptOnRunnerReason)
	}
	e.tick()
	if st, status := e.state(task); st != "active" || status != "running" {
		t.Errorf("task = %s/%s", st, status)
	}
	if got := e.getTask(task); got.KeptOnRunnerReason != nil {
		t.Errorf("reason = %q after the start", *got.KeptOnRunnerReason)
	}
}

func TestOnlyATaskThatNeverRanIsKeptAfterALostStart(t *testing.T) {
	t.Parallel()
	notKept := func(t *testing.T, e *schedEnv, task uuid.UUID) {
		t.Helper()
		got := e.getTask(task)
		if slices.Contains(got.Actions, gen.Rebind) || got.KeptOnRunnerReason != nil {
			t.Errorf("actions = %v, reason %v", got.Actions, got.KeptOnRunnerReason)
		}
	}
	t.Run("ran before", func(t *testing.T) {
		t.Parallel()
		e := newSchedEnv(t)
		w := e.workflow("flow", "build")
		project := e.project("shop", w.Id)
		runner := e.runnerOf("narrow", "a", 1, true)
		e.noReadAccess(runner)
		task := e.started(project.Id)
		e.tick()
		one := 1
		if err := e.run(engine.RunFinished{ExitCode: &one}, e.hub.lastStart(t).RunID); err != nil {
			t.Fatal(err)
		}
		e.tickOnly()
		e.refuse(runner, e.hub.lastStart(t).RunID, "mise install failed")
		notKept(t, e, task.Id)
	})
	t.Run("never got a start", func(t *testing.T) {
		t.Parallel()
		e := newSchedEnv(t)
		w := e.workflow("flow", "build")
		project := e.project("shop", w.Id)
		runner := e.runnerOf("narrow", "a", 1, false)
		e.noReadAccess(runner)
		task := e.started(project.Id)
		e.exec("UPDATE tasks SET runner_id = $1 WHERE id = $2", runner, task.Id)
		e.tickOnly()
		notKept(t, e, task.Id)
	})
}
