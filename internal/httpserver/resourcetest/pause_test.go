// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// switchRunner pauses or resumes a runner over the API, as a person does.
func (e *schedEnv) switchRunner(id uuid.UUID, enabled bool) gen.Runner {
	e.t.Helper()
	found := e.getRunner(id)
	body := map[string]any{"name": found.Name, "enabled": enabled, "read_access": true, "capacity": []map[string]any{{"agent_type": "claude", "slots": 1}}}
	return decode[gen.Runner](e.t, e.do(http.MethodPut, "/runners/"+id.String(), body), http.StatusOK)
}

func (e *schedEnv) resumeRunner(id uuid.UUID) {
	e.t.Helper()
	e.switchRunner(id, true)
}

func (e *schedEnv) getRunner(id uuid.UUID) gen.Runner {
	e.t.Helper()
	return decode[gen.Runner](e.t, e.do(http.MethodGet, "/runners/"+id.String(), nil), http.StatusOK)
}

// checkFlow is an agent step and a check of its pull request.
func (e *schedEnv) checkFlow() gen.Workflow {
	e.t.Helper()
	steps := []map[string]any{
		agentStep("build"),
		{
			"key": "ci", "name": "CI", "type": "check", "check": map[string]any{"action": "wait_for_ci", "timeout_seconds": 600},
			"outcomes": []map[string]any{{"key": "ok", "to": "next"}, {"key": "failed", "to": "build"}},
		},
	}
	return decode[gen.Workflow](e.t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "c", "steps": steps}), http.StatusCreated)
}

const prResult = `{"outcome":"ok","comment":"Done.","pull_request_url":"https://github.com/example/shop/pull/7"}`

// pausedBeforeCheck pauses a runner while its run lives, lets the run end and ticks: the task is on
// its check step and the check is not sent.
func pausedBeforeCheck(t *testing.T) (*schedEnv, uuid.UUID, uuid.UUID) {
	t.Helper()
	e := newSchedEnv(t)
	project := e.project("shop", e.checkFlow().Id)
	runner := e.runnerOf("r1", "a", 1, true)
	task := e.started(project.Id)
	e.tick()
	if got := e.switchRunner(runner, false); got.LiveRuns != 1 || got.LiveChecks != 0 {
		t.Fatalf("work of the paused runner = %d runs, %d checks", got.LiveRuns, got.LiveChecks)
	}
	e.finishRun(e.hub.lastStart(t).RunID, prResult)
	e.tick()
	return e, runner, task.Id
}

// switchScheduler pauses or resumes the scheduler over the API, as a person does.
func (e *schedEnv) switchScheduler(paused bool) {
	e.t.Helper()
	decode[gen.Scheduler](e.t, e.do(http.MethodPatch, "/scheduler", map[string]any{"paused": paused}), http.StatusOK)
}

// age moves the checks and the resumes into the past on the clock of the database.
func (e *schedEnv) age(d time.Duration) {
	e.t.Helper()
	e.exec("UPDATE checks SET created_at = created_at - make_interval(secs => $1), scheduler_resumed_at = scheduler_resumed_at - make_interval(secs => $1)", d.Seconds())
	e.exec("UPDATE runners SET resumed_at = resumed_at - make_interval(secs => $1)", d.Seconds())
}

func TestAnUnsentCheckWaitsForTheResumeAndGetsItsFullTime(t *testing.T) {
	t.Parallel()
	e, runner, task := pausedBeforeCheck(t)

	got := e.getRunner(runner)
	if got.LiveRuns != 0 || got.LiveChecks != 0 {
		t.Errorf("an unsent check counts: %d runs, %d checks", got.LiveRuns, got.LiveChecks)
	}
	if !e.getTask(task).WaitsForPausedRunner {
		t.Error("the task does not say that it waits for a paused runner")
	}
	e.age(time.Hour)
	e.tick()
	if st, status := e.state(task); st != "active" || status != "checking" || len(e.hub.checks) != 0 {
		t.Fatalf("past the timeout: %s/%s, checks sent %d", st, status, len(e.hub.checks))
	}

	// Nothing is sent to a paused runner that connects again.
	listed, err := e.svc.Reports().RunnerConnected(t.Context(), runner, engine.Hello{})
	if err != nil || len(listed.ResendChecks) != 0 {
		t.Fatalf("resend to the paused runner = %+v, %v", listed.ResendChecks, err)
	}

	e.resumeRunner(runner)
	e.tick()
	if st, status := e.state(task); st != "active" || status != "checking" || len(e.hub.checks) != 1 {
		t.Fatalf("after the resume: %s/%s, checks sent %d", st, status, len(e.hub.checks))
	}
	if e.getTask(task).WaitsForPausedRunner {
		t.Error("the task still says that it waits")
	}
}

func TestASentCheckCountsIsResentAndTimesOutDuringAPause(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.checkFlow().Id)
	runner := e.runnerOf("r1", "a", 1, true)
	task := e.started(project.Id)
	e.tick()
	e.finishRun(e.hub.lastStart(t).RunID, prResult)
	e.tick()

	if got := e.switchRunner(runner, false); got.LiveChecks != 1 {
		t.Errorf("live checks = %d, want 1", got.LiveChecks)
	}
	if e.getTask(task.Id).WaitsForPausedRunner {
		t.Error("a task whose check runs does not wait")
	}
	again, err := e.svc.Reports().RunnerConnected(t.Context(), runner, engine.Hello{})
	if err != nil || len(again.ResendChecks) != 1 {
		t.Fatalf("resend = %+v, %v", again.ResendChecks, err)
	}
	e.age(time.Hour)
	e.tick()
	if _, status := e.state(task.Id); status == "checking" {
		t.Error("the sent check did not time out")
	}
}

func TestAnUnsentCheckWaitsForTheResumeOfTheScheduler(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.checkFlow().Id)
	e.runnerOf("r1", "a", 1, true)
	task := e.started(project.Id)
	e.tick()
	e.switchScheduler(true)
	e.finishRun(e.hub.lastStart(t).RunID, prResult)
	want := func(when, status string, sent int) {
		t.Helper()
		e.tick()
		if _, got := e.state(task.Id); got != status || len(e.hub.checks) != sent {
			t.Fatalf("%s: %s, checks sent %d, want %s, %d", when, got, len(e.hub.checks), status, sent)
		}
	}
	want("paused", "checking", 0)
	e.age(time.Hour)
	want("paused past the timeout", "checking", 0)

	e.switchScheduler(false)
	want("resumed", "checking", 1)
	// The timeout is 10 minutes and the margin 2.
	e.age(11 * time.Minute)
	want("before the timeout since the resume", "checking", 1)
	// Neither a second resume nor a later pause gives a sent check more time.
	e.switchScheduler(false)
	e.switchScheduler(true)
	e.switchScheduler(false)
	e.age(2 * time.Minute)
	e.tick()
	if got := e.getTask(task.Id); got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReason("check_timeout") {
		t.Errorf("past the timeout since the resume: %s %v", got.State, got.AttentionReason)
	}
}

func TestASentCheckTimesOutWhileTheSchedulerIsPaused(t *testing.T) {
	t.Parallel()
	e, task, _ := overdueCheck(t)
	e.switchScheduler(true)
	e.tick()
	if got := e.getTask(task.Id); got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReason("check_timeout") {
		t.Errorf("task = %s %v, want check_timeout", got.State, got.AttentionReason)
	}
}

func TestOnlyAResumeOfAPausedSchedulerRestartsAnUnsentCheck(t *testing.T) {
	t.Parallel()
	e, _, _ := pausedBeforeCheck(t) // The paused runner keeps the check unsent.
	restarted := func() *time.Time {
		t.Helper()
		var at *time.Time
		if err := e.pool.QueryRow(t.Context(), "SELECT scheduler_resumed_at FROM checks").Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	e.switchScheduler(false)
	e.switchScheduler(true)
	if at := restarted(); at != nil {
		t.Fatalf("scheduler_resumed_at = %v before a resume", at)
	}
	e.switchScheduler(false)
	first := restarted()
	if first == nil {
		t.Fatal("no scheduler_resumed_at after the resume")
	}
	e.switchScheduler(false)
	if second := restarted(); !second.Equal(*first) {
		t.Errorf("a resume of a running scheduler moved it from %v to %v", first, second)
	}
}

func TestARunOfAPausedRunnerThatVanishesIsLost(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r1", "a", 1, true)
	task := e.started(project.Id)
	e.tick()
	e.switchRunner(runner, false)
	e.hub.disconnect(runner)
	e.clock.Advance(engine.RunnerGoneAfter + time.Minute)
	e.tick()
	got := e.getTask(task.Id)
	if got.State != gen.TaskState("needs_attention") || got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReason("runner_lost") {
		t.Errorf("task = %s %v", got.State, got.AttentionReason)
	}
}

func TestOnlyAResumeSetsResumedAt(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	runner := e.runnerOf("r1", "a", 1, true)
	resumed := func() *time.Time {
		t.Helper()
		var at *time.Time
		if err := e.pool.QueryRow(t.Context(), "SELECT resumed_at FROM runners WHERE id = $1", runner).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	e.switchRunner(runner, true)
	e.switchRunner(runner, false)
	if at := resumed(); at != nil {
		t.Fatalf("resumed_at = %v before a resume", at)
	}
	e.switchRunner(runner, true)
	first := resumed()
	if first == nil {
		t.Fatal("no resumed_at after the resume")
	}
	e.switchRunner(runner, true)
	if second := resumed(); !second.Equal(*first) {
		t.Errorf("a write that keeps the runner enabled moved resumed_at from %v to %v", first, second)
	}
}

func TestATaskSaysThatItWaitsForAPausedRunner(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	first := e.runnerOf("r1", "a", 1, false)
	bound := e.boundTask(project.Id, first, "failed")
	unbound := e.started(project.Id)
	waits := func(want bool) {
		t.Helper()
		for name, id := range map[string]uuid.UUID{"bound": bound.Id, "unbound": unbound.Id} {
			if got := e.getTask(id).WaitsForPausedRunner; got != want {
				t.Errorf("%s task waits = %v, want %v", name, got, want)
			}
		}
	}
	waits(false)
	e.switchRunner(first, false)
	waits(true)
	// A second runner that could take the unbound task ends its wait.
	e.runnerOf("r2", "b", 1, false)
	if e.getTask(unbound.Id).WaitsForPausedRunner {
		t.Error("the unbound task waits although an enabled runner is allowed")
	}
}

func TestAPauseRaisesNoWaitAlarmAndTheWaitStartsAgain(t *testing.T) {
	t.Parallel()
	for name, bound := range map[string]bool{"bound": true, "unbound": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newAlarmEnv(t, 10*time.Minute)
			w := e.workflow("flow", "build")
			project := e.project("shop", w.Id)
			runner := e.runnerOf("r1", "a", 1, false)
			if bound {
				e.boundTask(project.Id, runner, "failed")
			} else {
				e.started(project.Id)
			}
			e.switchRunner(runner, false)
			e.clock.Advance(time.Hour)
			e.tick()
			e.expect()

			e.switchRunner(runner, true)
			e.hub.connect(runner)
			e.hub.connectTypes(runner) // Connected, but with no program: the task keeps waiting.
			// The column has the clock of the database, the test its own.
			e.exec("UPDATE runners SET resumed_at = $1 WHERE id = $2", e.clock.Now(), runner)
			e.clock.Advance(9 * time.Minute)
			e.tick()
			e.expect()
			e.clock.Advance(2 * time.Minute)
			e.tick()
			e.expect("task_waiting_too_long/firing")
		})
	}
}

func TestPauseBesideOtherRunnersAlarms(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*alarmEnv, uuid.UUID) {
		e := newAlarmEnv(t, 10*time.Minute)
		w := e.workflow("flow", "build")
		project := e.project("shop", w.Id)
		paused := e.runnerOf("r1", "a", 1, false)
		other := e.runnerOf("r2", "b", 1, true)
		e.hub.disconnect(other)
		e.switchRunner(paused, false)
		e.started(project.Id)
		return e, other
	}
	t.Run("an enabled runner vanished", func(t *testing.T) {
		t.Parallel()
		e, _ := setup(t)
		e.tick()
		e.clock.Advance(11 * time.Minute)
		e.tick()
		e.expect("runner_disconnected/firing", "no_runner_connected/firing", "task_waiting_too_long/firing")
	})
	t.Run("the other runner is not ready", func(t *testing.T) {
		t.Parallel()
		e, other := setup(t)
		e.hub.connect(other)
		e.exec("UPDATE runners SET not_ready_cause = 'disk', not_ready_reason = 'full', not_ready_since = now() WHERE id = $1", other)
		e.tick()
		e.clock.Advance(11 * time.Minute)
		e.tick()
		e.expect()
	})
}

func TestAPauseSendsNoNeedsAttentionAlert(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(e *alarmEnv, project, runner uuid.UUID){
		"failed last run": func(e *alarmEnv, project, runner uuid.UUID) { e.boundTask(project, runner, "failed") },
		"check step": func(e *alarmEnv, project, runner uuid.UUID) {
			task := e.boundTask(project, runner, "succeeded")
			e.exec("UPDATE tasks SET step_status = 'checking' WHERE id = $1", task.Id)
		},
		"no read access": func(e *alarmEnv, project, runner uuid.UUID) {
			e.exec("UPDATE runners SET read_access = false WHERE id = $1", runner)
			e.boundTask(project, runner, "succeeded")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newAlarmEnv(t, time.Hour)
			w := e.workflow("flow", "build")
			project := e.project("shop", w.Id)
			runner := e.runnerOf("r1", "a", 1, true)
			prepare(e, project.Id, runner)
			e.exec("UPDATE runners SET enabled = false WHERE id = $1", runner)
			e.hub.disconnect(runner)
			e.tick()
			e.clock.Advance(engine.RunnerGoneAfter + time.Minute)
			e.tick()
			e.expect()
		})
	}
}

// rebind asks to move a task to a runner, as a person does.
func (e *schedEnv) rebind(task, runner uuid.UUID) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(http.MethodPost, "/tasks/"+task.String()+"/rebind", map[string]any{"runner_id": runner})
}

func TestAPersonMovesAWaitingTaskOffAPausedRunner(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r1", "a", 1, true)
	task := e.started(project.Id)
	e.tick()
	e.switchRunner(runner, false)
	if actions := e.getTask(task.Id).Actions; slices.Contains(actions, gen.Rebind) {
		t.Errorf("a running task offers %v", actions)
	}
	decode[gen.Problem](t, e.rebind(task.Id, runner), http.StatusConflict)

	// The run fails, so the scheduler may not release the task.
	e.finishRun(e.hub.lastStart(t).RunID, `not a result`)
	e.tick()
	got := e.getTask(task.Id)
	if got.State != "active" || got.RunnerId == nil || *got.RunnerId != runner || !slices.Contains(got.Actions, gen.Rebind) {
		t.Fatalf("waiting task = %s, runner %v, actions %v", got.State, got.RunnerId, got.Actions)
	}

	other := e.runnerOf("r2", "b", 1, true)
	moved := decode[gen.Task](t, e.rebind(task.Id, other), http.StatusOK)
	if moved.RunnerId == nil || *moved.RunnerId != other || moved.WaitsForPausedRunner {
		t.Errorf("moved task: runner %v, waits %v", moved.RunnerId, moved.WaitsForPausedRunner)
	}
}

func TestAPersonMovesATaskWithAnUnsentCheckOffAPausedRunner(t *testing.T) {
	t.Parallel()
	e, runner, task := pausedBeforeCheck(t)
	if actions := e.getTask(task).Actions; !slices.Contains(actions, gen.Rebind) {
		t.Fatalf("actions = %v", actions)
	}
	other := e.runnerOf("r2", "b", 1, true)
	moved := decode[gen.Task](t, e.rebind(task, other), http.StatusOK)
	if moved.RunnerId == nil || *moved.RunnerId != other {
		t.Fatalf("moved task runs on %v", moved.RunnerId)
	}
	e.tick()
	if len(e.hub.checks) != 1 {
		t.Fatalf("checks sent = %d, want the one of the new runner", len(e.hub.checks))
	}
	var onOld int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM checks WHERE runner_id = $1 AND state <> 'canceled'", runner).Scan(&onOld); err != nil {
		t.Fatal(err)
	}
	if onOld != 0 {
		t.Errorf("checks left on the paused runner = %d", onOld)
	}
}

func TestATaskWithASentCheckStaysOnItsPausedRunner(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.checkFlow().Id)
	runner := e.runnerOf("r1", "a", 1, true)
	task := e.started(project.Id)
	e.tick()
	e.finishRun(e.hub.lastStart(t).RunID, prResult)
	e.tick()
	e.switchRunner(runner, false)
	if actions := e.getTask(task.Id).Actions; slices.Contains(actions, gen.Rebind) {
		t.Errorf("a task whose check runs offers %v", actions)
	}
	decode[gen.Problem](t, e.rebind(task.Id, runner), http.StatusConflict)
}
