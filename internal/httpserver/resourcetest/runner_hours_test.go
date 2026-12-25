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

// hoursFrom are hours in UTC with one window on every weekday, from the minute of start and for
// the given time.
func hoursFrom(start time.Time, length time.Duration) map[string]any {
	return map[string]any{"time_zone": "UTC", "windows": []map[string]any{{
		"days": []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"},
		"from": start.UTC().Format("15:04"), "to": start.Add(length).UTC().Format("15:04"),
	}}}
}

// writeRunner replaces a runner over the API. A nil map of more leaves the hours out.
func (e *schedEnv) writeRunner(id uuid.UUID, enabled bool, more map[string]any) gen.Runner {
	e.t.Helper()
	body := map[string]any{"name": e.getRunner(id).Name, "enabled": enabled, "read_access": true, "capacity": []map[string]any{{"agent_type": "claude", "slots": 1}}}
	for k, v := range more {
		body[k] = v
	}
	return decode[gen.Runner](e.t, e.do(http.MethodPut, "/runners/"+id.String(), body), http.StatusOK)
}

func (e *schedEnv) setHours(id uuid.UUID, hours any) gen.Runner {
	e.t.Helper()
	return e.writeRunner(id, e.getRunner(id).Enabled, map[string]any{"hours": hours})
}

// closeFor gives the runner a window of two hours that opens in three hours, and returns its start.
func (e *schedEnv) closeFor(id uuid.UUID) time.Time {
	e.t.Helper()
	start := e.clock.Now().Add(3 * time.Hour).Truncate(time.Minute)
	got := e.setHours(id, hoursFrom(start, 2*time.Hour))
	if got.OutsideHoursUntil == nil || !got.OutsideHoursUntil.Equal(start) || got.Hours == nil || !got.Enabled {
		e.t.Fatalf("runner outside its hours = until %v, hours %v, enabled %v", got.OutsideHoursUntil, got.Hours, got.Enabled)
	}
	return start
}

// at moves the clock to a time.
func (e *schedEnv) at(t time.Time) { e.clock.Advance(t.Sub(e.clock.Now())) }

func (e *schedEnv) hasNoStart() {
	e.t.Helper()
	e.hub.mu.Lock()
	defer e.hub.mu.Unlock()
	if len(e.hub.starts) != 0 {
		e.t.Fatalf("runs started = %d, want none", len(e.hub.starts))
	}
}

func TestNoRunStartsOutsideTheHoursAndOneStartsWithTheWindow(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	runner := e.runnerOf("r1", "a", 1, true)
	start := e.closeFor(runner)
	task := e.started(project.Id)
	e.tick()
	e.at(start.Add(-time.Minute))
	e.tick()
	e.hasNoStart()
	if !e.getTask(task.Id).WaitsForPausedRunner {
		t.Error("the task does not say that it waits for the runner")
	}
	e.at(start)
	e.tick()
	e.hub.lastStart(t)
	if got := e.getRunner(runner); got.OutsideHoursUntil != nil {
		t.Errorf("outside until %v inside the window", got.OutsideHoursUntil)
	}
}

func TestARunFinishesAfterTheEndAndItsCheckWaitsForTheNextWindow(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.checkFlow().Id)
	runner := e.runnerOf("r1", "a", 1, true)
	start := e.clock.Now().Truncate(time.Minute)
	e.setHours(runner, hoursFrom(start, time.Hour))
	task := e.started(project.Id)
	e.tick()
	e.at(start.Add(2 * time.Hour))
	e.tick()
	e.finishRun(e.hub.lastStart(t).RunID, prResult)
	e.tick()
	e.age(time.Hour)
	e.tick()
	if st, status := e.state(task.Id); st != "active" || status != "checking" || len(e.hub.checks) != 0 {
		t.Fatalf("outside the hours: %s/%s, checks sent %d", st, status, len(e.hub.checks))
	}
	// Nothing is sent to it when it connects again.
	listed, err := e.svc.Reports().RunnerConnected(t.Context(), runner, engine.Hello{})
	if err != nil || len(listed.ResendChecks) != 0 {
		t.Fatalf("resend = %+v, %v", listed.ResendChecks, err)
	}
	e.at(start.Add(24 * time.Hour))
	e.tick()
	if len(e.hub.checks) != 1 {
		t.Fatalf("checks sent in the next window = %d", len(e.hub.checks))
	}
}

func TestOutsideTheHoursASafeTaskMovesAndAnUnsafeOneWaits(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	runner := e.runnerOf("r1", "a", 1, true)
	safe := e.boundTask(project.Id, runner, "succeeded")
	unsafe := e.boundTask(project.Id, runner, "failed")
	e.closeFor(runner)
	other := e.runnerOf("r2", "b", 1, true)
	e.tick()
	if got := e.getTask(safe.Id); got.RunnerId == nil || *got.RunnerId != other {
		t.Errorf("the safe task is on %v, want the other runner", got.RunnerId)
	}
	got := e.getTask(unsafe.Id)
	if got.State != "active" || got.RunnerId == nil || *got.RunnerId != runner || !slices.Contains(got.Actions, gen.Rebind) {
		t.Fatalf("the unsafe task = %s on %v, actions %v", got.State, got.RunnerId, got.Actions)
	}
	moved := decode[gen.Task](t, e.rebind(unsafe.Id, other), http.StatusOK)
	if moved.RunnerId == nil || *moved.RunnerId != other {
		t.Errorf("moved task runs on %v", moved.RunnerId)
	}
}

func TestAPauseWinsOverTheHours(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	runner := e.runnerOf("r1", "a", 1, true)
	start := e.closeFor(runner)
	e.writeRunner(runner, false, nil)
	// Resume outside the hours starts nothing.
	if got := e.writeRunner(runner, true, nil); got.OutsideHoursUntil == nil {
		t.Fatal("a resume removed the time outside the hours")
	}
	e.started(project.Id)
	e.tick()
	e.hasNoStart()
	// A pause holds inside the window too.
	e.writeRunner(runner, false, nil)
	e.at(start)
	e.tick()
	e.hasNoStart()
	if got := e.getRunner(runner); got.Enabled || got.OutsideHoursUntil != nil {
		t.Errorf("paused runner in its window = enabled %v, outside until %v", got.Enabled, got.OutsideHoursUntil)
	}
	e.writeRunner(runner, true, nil)
	e.tick()
	e.hub.lastStart(t)
}

func TestTheHoursRaiseNoAlarmAndTheWaitStartsWithTheWindow(t *testing.T) {
	t.Parallel()
	for name, bound := range map[string]bool{"bound": true, "unbound": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newAlarmEnv(t, 10*time.Minute)
			project := e.project("shop", e.workflow("flow", "build").Id)
			runner := e.runnerOf("r1", "a", 1, false)
			if bound {
				e.boundTask(project.Id, runner, "failed")
			} else {
				e.started(project.Id)
			}
			start := e.closeFor(runner)
			e.tick()
			e.clock.Advance(time.Hour)
			e.tick()
			e.expect()

			// Connected, but with no program: the task keeps waiting.
			e.hub.connectTypes(runner)
			e.at(start)
			e.tick()
			e.clock.Advance(9 * time.Minute)
			e.tick()
			e.expect()
			e.clock.Advance(2 * time.Minute)
			e.tick()
			e.expect("task_waiting_too_long/firing")
		})
	}
}

func TestAMachineThatWasOffKeepsItsTasksForTheGraceTimeOfTheWindow(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	runner := e.runnerOf("r1", "a", 1, false)
	task := e.boundTask(project.Id, runner, "failed")
	start := e.closeFor(runner)
	e.tick()
	for _, after := range []time.Duration{0, engine.RunnerGoneAfter - time.Minute} {
		e.at(start.Add(after))
		e.tick()
		if got := e.getTask(task.Id); got.State != "active" || got.RunnerId == nil {
			t.Fatalf("%s after the start of the window: %s on %v", after, got.State, got.RunnerId)
		}
	}
	// No step that may push finished, so the task leaves the runner that stayed away.
	e.at(start.Add(engine.RunnerGoneAfter))
	e.tick()
	if got := e.getTask(task.Id); got.RunnerId != nil {
		t.Errorf("after the grace time the task is still on %v", got.RunnerId)
	}
}

func TestARunOfARunnerThatStaysAwayOutsideItsHoursIsLost(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	runner := e.runnerOf("r1", "a", 1, true)
	task := e.started(project.Id)
	e.tick()
	e.closeFor(runner)
	e.hub.disconnect(runner)
	e.clock.Advance(engine.RunnerGoneAfter + time.Minute)
	e.tick()
	got := e.getTask(task.Id)
	if got.State != "needs_attention" || got.AttentionReason == nil || *got.AttentionReason != "runner_lost" {
		t.Errorf("task = %s %v", got.State, got.AttentionReason)
	}
}

func TestAWriteKeepsRemovesAndChecksTheHours(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	runner := e.runnerOf("r1", "a", 1, true)
	start := e.closeFor(runner)
	if got := e.writeRunner(runner, true, nil); got.Hours == nil || got.OutsideHoursUntil == nil || !got.OutsideHoursUntil.Equal(start) {
		t.Errorf("a write without hours: hours %v, outside until %v", got.Hours, got.OutsideHoursUntil)
	}
	if got := e.setHours(runner, nil); got.Hours != nil || got.OutsideHoursUntil != nil {
		t.Errorf("null: hours %v, outside until %v", got.Hours, got.OutsideHoursUntil)
	}
	var resumed *time.Time
	if err := e.pool.QueryRow(t.Context(), "SELECT resumed_at FROM runners WHERE id = $1", runner).Scan(&resumed); err != nil {
		t.Fatal(err)
	}
	if resumed == nil || resumed.Sub(e.clock.Now()).Abs() > time.Millisecond {
		t.Errorf("resumed_at = %v, want the time of the server", resumed)
	}

	window := map[string]any{"days": []string{"mon"}, "from": "18:00", "to": "23:00"}
	for name, bad := range map[string]any{
		"unknown zone":  map[string]any{"time_zone": "Europe/Nowhere", "windows": []any{window}},
		"server zone":   map[string]any{"time_zone": "Local", "windows": []any{window}},
		"no window":     map[string]any{"time_zone": "UTC", "windows": []any{}},
		"bad time":      map[string]any{"time_zone": "UTC", "windows": []any{map[string]any{"days": []string{"mon"}, "from": "24:00", "to": "23:00"}}},
		"weekday twice": map[string]any{"time_zone": "UTC", "windows": []any{map[string]any{"days": []string{"mon", "mon"}, "from": "18:00", "to": "23:00"}}},
		"no object":     "evenings",
	} {
		body := map[string]any{"name": "r1", "enabled": true, "read_access": true, "capacity": []any{}, "hours": bad}
		for method, path := range map[string]string{http.MethodPut: "/runners/" + runner.String(), http.MethodPost: "/runners"} {
			// The schema answers 400, what it cannot check 422.
			res := e.do(method, path, body)
			p := decode[gen.Problem](t, res, res.Code)
			if (res.Code != http.StatusBadRequest && res.Code != http.StatusUnprocessableEntity) || p.Errors == nil || len(*p.Errors) == 0 {
				t.Errorf("%s %s: %d %s", method, name, res.Code, res.Body)
			}
		}
	}
	created := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", map[string]any{
		"name": "r2", "enabled": true, "read_access": true, "capacity": []any{}, "hours": hoursFrom(e.clock.Now().Add(time.Hour), time.Hour),
	}), http.StatusCreated)
	if created.Runner.Hours == nil || created.Runner.OutsideHoursUntil == nil {
		t.Errorf("new runner: hours %v, outside until %v", created.Runner.Hours, created.Runner.OutsideHoursUntil)
	}
}

func TestTheHoursChangeWhileTheSchedulerIsPaused(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	runner := e.runnerOf("r1", "a", 1, true)
	start := e.closeFor(runner)
	decode[gen.Scheduler](t, e.do(http.MethodPatch, "/scheduler", map[string]any{"paused": true}), http.StatusOK)
	e.at(start)
	e.tick()
	if got := e.getRunner(runner); got.OutsideHoursUntil != nil {
		t.Errorf("outside until %v in the window", got.OutsideHoursUntil)
	}
	e.at(start.Add(2 * time.Hour))
	e.tick()
	if got := e.getRunner(runner); got.OutsideHoursUntil == nil || !got.OutsideHoursUntil.Equal(start.Add(24*time.Hour)) {
		t.Errorf("outside until %v after the end", got.OutsideHoursUntil)
	}
}

func TestATaskKeptOnARunnerOutsideItsHoursOnlyWaitsForTheRunner(t *testing.T) {
	t.Parallel()
	e, narrow, task := keptTask(t)
	e.closeFor(narrow)
	e.noReadAccess(narrow) // closeFor writes the runner with read access
	got := e.getTask(task)
	if got.KeptOnRunnerReason != nil || !got.WaitsForPausedRunner || !slices.Contains(got.Actions, gen.Rebind) {
		t.Errorf("outside the hours: reason %v, waits %v, actions %v", got.KeptOnRunnerReason, got.WaitsForPausedRunner, got.Actions)
	}
	e.setHours(narrow, nil)
	e.noReadAccess(narrow)
	if got := e.getTask(task); got.KeptOnRunnerReason == nil || got.WaitsForPausedRunner {
		t.Errorf("without hours: reason %v, waits %v", got.KeptOnRunnerReason, got.WaitsForPausedRunner)
	}
}

func TestARunnerOutsideItsHoursIsNotReportedAsDisconnected(t *testing.T) {
	t.Parallel()
	e, runner := goneEnv(t)
	start := e.closeFor(runner)
	e.after(30 * time.Minute)
	e.expect()
	if n := e.reports(); n != 0 {
		t.Fatalf("notifications outside the hours = %d", n)
	}
	// The wait counts from the start of the window.
	e.at(start)
	e.tick()
	e.after(9 * time.Minute)
	e.expect()
	e.after(time.Minute)
	e.expect("runner_disconnected/firing")
	// The end of the window ends the report without a message, as a pause does.
	e.at(start.Add(2 * time.Hour))
	e.tick()
	e.expect("runner_disconnected/firing")
	if e.states() != 0 || e.reports() != 1 {
		t.Errorf("after the end: reported runners = %d, notifications = %d, want 0 and 1", e.states(), e.reports())
	}
}
