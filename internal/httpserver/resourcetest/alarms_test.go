// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// fakeAlerter records the alerts of the engine.
type fakeAlerter struct {
	mu   sync.Mutex
	list []engine.Alert
}

func (f *fakeAlerter) Alert(_ context.Context, a engine.Alert) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = append(f.list, a)
}

// events lists "event/status" of the alerts so far.
func (f *fakeAlerter) events() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.list))
	for _, a := range f.list {
		out = append(out, a.Event+"/"+a.Status)
	}
	return out
}

func (f *fakeAlerter) all() []engine.Alert {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.list)
}

// fakeObserver records what the engine observes.
type fakeObserver struct {
	mu          sync.Mutex
	inputTokens int64
	ended       []string
	started     []string
	persons     []string
	// waits are the durations of persons, returns the reasons of the returns.
	waits   []time.Duration
	returns []string
	waited  []time.Duration
}

func (*fakeObserver) OrchestratorTurnStarted(string, int)          {}
func (*fakeObserver) OrchestratorTurnEnded(string, string, string) {}
func (f *fakeObserver) OrchestratorTokens(input, _, _ int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inputTokens += input
}

func (f *fakeObserver) TaskReturned(reason string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.returns = append(f.returns, reason)
}

func (f *fakeObserver) RunEnded(agentType, state string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if d < 0 {
		panic("a negative duration")
	}
	f.ended = append(f.ended, agentType+"/"+state)
}

func (f *fakeObserver) RunStarted(agentType string, wait time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.waited = append(f.waited, wait)
	f.started = append(f.started, agentType+"/"+wait.String())
}

func (f *fakeObserver) PersonWaitEnded(resolution string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.persons = append(f.persons, resolution)
	f.waits = append(f.waits, d)
}

func (f *fakeObserver) observed() (waits []time.Duration, returns []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.waits), slices.Clone(f.returns)
}

func (f *fakeObserver) snapshot() (ended, started, persons []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.ended), slices.Clone(f.started), slices.Clone(f.persons)
}

type alarmEnv struct {
	*schedEnv
	alerts *fakeAlerter
	obs    *fakeObserver
}

func newAlarmEnv(t *testing.T, threshold time.Duration) *alarmEnv {
	t.Helper()
	hub, clk := newFakeHub(), newClock()
	a := &alarmEnv{alerts: &fakeAlerter{}, obs: &fakeObserver{}}
	e := newEnvOptions(t, hub, clk.Now, nil, func(o *engine.Options) {
		o.Alert, o.Observe, o.AlertWaitThreshold = a.alerts, a.obs, threshold
	})
	a.schedEnv = &schedEnv{env: e, hub: hub, clock: clk}
	return a
}

func (a *alarmEnv) expect(want ...string) {
	a.t.Helper()
	if got := a.alerts.events(); !slices.Equal(got, want) {
		a.t.Errorf("alerts = %v, want %v", got, want)
	}
}

func TestTwoFailedRunsGiveOneNeedsAttentionAlert(t *testing.T) {
	t.Parallel()
	e := newAlarmEnv(t, 0)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.runnerOf("r1", "personal", 2, true)

	task := e.started(project.Id)
	one := 1
	var run uuid.UUID
	for range 2 {
		e.tick()
		run = e.hub.lastStart(t).RunID
		if err := e.run(engine.RunFinished{ExitCode: &one}, run); err != nil {
			t.Fatalf("RunFinished: %v", err)
		}
	}
	if got := e.getTask(task.Id); got.State != gen.TaskState("needs_attention") {
		t.Fatalf("task = %s", got.State)
	}
	e.expect("task_needs_attention/firing")
	a := e.alerts.all()[0]
	if a.Severity != "warning" || a.Reason != "run_failed" || a.TaskID == nil || *a.TaskID != task.Id || a.TaskNumber != int64(task.Number) ||
		a.ProjectID == nil || *a.ProjectID != project.Id || a.Message == "" || a.RunID == nil || *a.RunID != run {
		t.Errorf("alert = %+v", a)
	}
	// More ticks and a change that keeps the state fire nothing more.
	e.tick()
	e.tick()
	e.expect("task_needs_attention/firing")

	ended, started, _ := e.obs.snapshot()
	if want := []string{"claude/failed", "claude/failed"}; !slices.Equal(ended, want) {
		t.Errorf("ended = %v, want %v", ended, want)
	}
	if len(started) != 2 {
		t.Errorf("started = %v, want two", started)
	}
}

func TestFinishedRunIsObservedOnce(t *testing.T) {
	t.Parallel()
	e := newAlarmEnv(t, 0)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.runnerOf("r1", "personal", 2, true)
	e.started(project.Id)
	e.clock.Advance(0)
	e.tick()
	run := e.hub.lastStart(t).RunID
	e.finishRun(run, okResult("ok"))
	// The runner reports the same end again after a reconnect.
	e.finishRun(run, okResult("ok"))

	ended, started, _ := e.obs.snapshot()
	if want := []string{"claude/succeeded"}; !slices.Equal(ended, want) {
		t.Errorf("ended = %v, want %v", ended, want)
	}
	if len(started) != 1 {
		t.Errorf("started = %v", started)
	}
	e.expect()
}

func TestRunNotSentIsObservedAsLost(t *testing.T) {
	t.Parallel()
	e := newAlarmEnv(t, 0)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.runnerOf("r1", "personal", 2, true)
	e.hub.failStart = engine.ErrRunnerGone
	e.started(project.Id)
	e.tick()
	ended, _, _ := e.obs.snapshot()
	if want := []string{"claude/lost"}; !slices.Equal(ended, want) {
		t.Errorf("ended = %v, want %v", ended, want)
	}
}

func TestPersonWaitIsObservedWhenTheRequestCloses(t *testing.T) {
	t.Parallel()
	e := newAlarmEnv(t, 0)
	_, project := e.taskFlow()
	e.runnerOf("r1", "personal", 2, true)
	task, start := e.running(project.Id)
	e.finishRun(start.RunID, okResult("no_questions"))
	if got := e.getTask(task.Id); stepOf(got) != "approve" || got.PendingRequest == nil {
		t.Fatalf("task = %+v", got)
	}
	if _, _, persons := e.obs.snapshot(); len(persons) != 0 {
		t.Fatalf("persons = %v before the request closed", persons)
	}
	e.apply(task.Id, engine.Command{Kind: engine.CmdCancel})
	if _, _, persons := e.obs.snapshot(); !slices.Equal(persons, []string{"canceled"}) {
		t.Errorf("persons = %v, want [canceled]", persons)
	}
}

func TestTaskThatWaitsTooLongAlertsOnce(t *testing.T) {
	t.Parallel()
	e := newAlarmEnv(t, 10*time.Minute)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	// Ends of runs have the clock of the database, so the test starts in the past.
	e.clock.Advance(-3 * time.Hour)
	// No runner at all: the task waits, and no runner alarm applies either.
	task := e.started(project.Id)

	e.tick()
	e.clock.Advance(9 * time.Minute)
	e.tick()
	e.expect()

	e.clock.Advance(2 * time.Minute)
	e.tick()
	e.expect("task_waiting_too_long/firing")
	a := e.alerts.all()[0]
	if a.Severity != "warning" || a.TaskID == nil || *a.TaskID != task.Id || a.ProjectID == nil || *a.ProjectID != project.Id || a.TaskNumber != int64(task.Number) {
		t.Errorf("alert = %+v", a)
	}
	e.tick()
	e.clock.Advance(time.Minute)
	e.tick()
	e.expect("task_waiting_too_long/firing")

	// A new wait is a new alarm: the task ran for the rest of the three hours and waits again.
	runner := e.runnerOf("r1", "personal", 1, true)
	e.tick()
	e.clock.Advance(3*time.Hour - 12*time.Minute)
	one := 1
	if err := e.run(engine.RunFinished{ExitCode: &one}, e.hub.lastStart(t).RunID); err != nil {
		t.Fatal(err)
	}
	e.hub.disconnect(runner)
	e.tick()
	e.expect("task_waiting_too_long/firing")
	e.clock.Advance(11 * time.Minute)
	e.tick()
	if n := e.waitAlarms(); n != 2 {
		t.Errorf("alarms = %d, want one for each wait", n)
	}
	if n := len(e.svc.WaitAlertKeys()); n != 1 {
		t.Errorf("alerted keys = %d, want the one task that still waits", n)
	}

	// The task is placed: the key is pruned.
	e.hub.connect(runner)
	e.tick()
	e.tick()
	if n := len(e.svc.WaitAlertKeys()); n != 0 {
		t.Errorf("alerted keys = %d after the task left waiting", n)
	}
}

func TestNoRunnerConnectedAlertsAfterTheGraceAndResolves(t *testing.T) {
	t.Parallel()
	e := newAlarmEnv(t, 0)
	runner := e.runnerOf("r1", "personal", 1, false)

	e.tick()
	e.clock.Advance(time.Minute)
	e.tick()
	e.expect() // Inside the grace of two minutes.

	e.clock.Advance(90 * time.Second)
	e.tick()
	e.expect("no_runner_connected/firing")
	if a := e.alerts.all()[0]; a.Severity != "critical" || a.TaskID != nil {
		t.Errorf("alert = %+v", a)
	}
	e.clock.Advance(time.Minute)
	e.tick()
	e.expect("no_runner_connected/firing")

	e.hub.connect(runner)
	e.tick()
	e.expect("no_runner_connected/firing", "no_runner_connected/resolved")
	if a := e.alerts.all()[1]; a.Severity != "info" {
		t.Errorf("resolved alert = %+v", a)
	}
	e.tick()
	e.expect("no_runner_connected/firing", "no_runner_connected/resolved")
}

func TestShortOutageInsideTheGraceGivesNoAlert(t *testing.T) {
	t.Parallel()
	e := newAlarmEnv(t, 0)
	runner := e.runnerOf("r1", "personal", 1, true)
	e.tick()
	e.hub.disconnect(runner)
	e.tick()
	e.clock.Advance(time.Minute)
	e.tick()
	e.hub.connect(runner)
	e.tick()
	e.clock.Advance(3 * time.Minute)
	e.tick()
	e.expect()
}

func TestNoRunnerAlarmNeedsAnEnabledRunner(t *testing.T) {
	t.Parallel()
	e := newAlarmEnv(t, 0)
	runner := e.runnerOf("r1", "personal", 1, false)
	body := map[string]any{"name": "r1", "enabled": false, "read_access": true, "capacity": []map[string]any{{"agent_type": "claude", "slots": 1}}}
	decode[gen.Runner](t, e.do(http.MethodPut, "/runners/"+runner.String(), body), http.StatusOK)
	e.tick()
	e.clock.Advance(10 * time.Minute)
	e.tick()
	e.expect()
}

func TestPausedSchedulerGivesNoWaitOrRunnerAlarm(t *testing.T) {
	t.Parallel()
	e := newAlarmEnv(t, 10*time.Minute)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.runnerOf("r1", "personal", 1, false)
	e.started(project.Id)

	decode[gen.Scheduler](t, e.do(http.MethodPatch, "/scheduler", map[string]any{"paused": true}), http.StatusOK)
	e.tick()
	e.clock.Advance(30 * time.Minute)
	e.tick()
	// A runner that lost its connection is reported while the scheduler is paused too.
	e.expect("runner_disconnected/firing")

	decode[gen.Scheduler](t, e.do(http.MethodPatch, "/scheduler", map[string]any{"paused": false}), http.StatusOK)
	e.tick()
	e.expect("runner_disconnected/firing", "task_waiting_too_long/firing")
}

func (f *fakeObserver) queueWaits() []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.waited)
}
