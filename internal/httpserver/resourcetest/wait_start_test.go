// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// Ends of runs and stays have the clock of the database, the engine has the clock of the
// test. So a test starts three hours in the past and comes back to now.
const beforeTheWait = 3 * time.Hour

func (a *alarmEnv) oldestWait() time.Duration {
	a.t.Helper()
	rows, err := sqlcgen.New(a.pool).OldestWaitingTasks(a.t.Context())
	if err != nil {
		a.t.Fatal(err)
	}
	for _, r := range rows {
		if r.StepStatus == "waiting" {
			return time.Duration(r.AgeSeconds * float64(time.Second))
		}
	}
	return -1
}

func (a *alarmEnv) waitAlarms() int {
	n := 0
	for _, e := range a.alerts.events() {
		if e == "task_waiting_too_long/firing" {
			n++
		}
	}
	return n
}

func TestTheWaitCountsFromItsStart(t *testing.T) {
	t.Parallel()
	one := 1
	finish := func(fin engine.RunFinished) func(*alarmEnv, uuid.UUID, uuid.UUID) {
		return func(e *alarmEnv, _, _ uuid.UUID) {
			e.tick()
			e.clock.Advance(beforeTheWait)
			if err := e.run(fin, e.hub.lastStart(e.t).RunID); err != nil {
				e.t.Fatal(err)
			}
		}
	}
	for name, interrupt := range map[string]func(e *alarmEnv, task, runner uuid.UUID){
		"failed run":  finish(engine.RunFinished{ExitCode: &one}),
		"usage limit": finish(engine.RunFinished{UsageLimit: true}),
		"interrupted": finish(engine.RunFinished{Interrupted: true}),
		"backlog": func(e *alarmEnv, task, _ uuid.UUID) {
			e.apply(task, engine.Command{Kind: engine.CmdDefer})
			e.clock.Advance(beforeTheWait)
			e.apply(task, engine.Command{Kind: engine.CmdActivate})
		},
		"runner returned": func(e *alarmEnv, task, runner uuid.UUID) {
			e.exec("UPDATE tasks SET runner_id = $1 WHERE id = $2", runner, task)
			e.apply(task, engine.Command{Kind: engine.CmdAttention, Reason: engine.ReasonRunnerLost})
			e.clock.Advance(beforeTheWait)
			e.apply(task, engine.Command{Kind: engine.CmdRunnerReturned, RunnerID: &runner})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newAlarmEnv(t, 15*time.Minute)
			e.clock.Advance(-beforeTheWait)
			project := e.project("shop", e.workflow("flow", "build").Id)
			runner := e.runnerOf("r1", "a", 1, true)
			task := e.started(project.Id)
			interrupt(e, task.Id, runner)
			if age := e.oldestWait(); age < 0 || age > 5*time.Minute {
				t.Errorf("oldest wait = %v, want about 0", age)
			}
			e.hub.disconnect(runner)
			e.tick()
			if n := e.waitAlarms(); n != 0 {
				t.Errorf("alarms at the start of the wait = %d", n)
			}
			e.clock.Advance(16 * time.Minute)
			e.tick()
			if n := e.waitAlarms(); n != 1 {
				t.Errorf("alarms after 16 minutes = %d, want 1", n)
			}
			if name == "usage limit" {
				return // The pause of the account outlasts the test.
			}
			e.hub.connect(runner)
			e.tick()
			waits := e.obs.queueWaits()
			if n := len(waits); n == 0 || waits[n-1] < 15*time.Minute || waits[n-1] > 20*time.Minute {
				t.Errorf("observed waits = %v, want a last one of about 16 minutes", waits)
			}
		})
	}
}

func TestAStartThatNeverRanDoesNotRestartTheWait(t *testing.T) {
	t.Parallel()
	for name, fail := range map[string]func(e *alarmEnv, runner uuid.UUID){
		"refused": func(e *alarmEnv, runner uuid.UUID) {
			e.tickOnly()
			e.refuse(runner, e.hub.lastStart(e.t).RunID, "no")
		},
		"not sent": func(e *alarmEnv, _ uuid.UUID) {
			e.hub.failStart = engine.ErrRunnerGone
			e.tickOnly()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newAlarmEnv(t, 15*time.Minute)
			e.clock.Advance(-beforeTheWait)
			project := e.project("shop", e.workflow("flow", "build").Id)
			runner := e.runnerOf("r1", "a", 1, true)
			e.started(project.Id)
			e.clock.Advance(beforeTheWait)
			fail(e, runner)
			if age := e.oldestWait(); age < beforeTheWait-5*time.Minute {
				t.Errorf("oldest wait = %v, want about %v", age, beforeTheWait)
			}
			e.hub.disconnect(runner)
			e.tickOnly()
			if n := e.waitAlarms(); n != 1 {
				t.Errorf("alarms = %d, want 1", n)
			}
		})
	}
}

// The resume of a runner that is outside its hours cannot take the task, so it starts no wait.
func TestTheResumeOfARunnerOutsideItsHoursDoesNotRestartTheWait(t *testing.T) {
	t.Parallel()
	e := newAlarmEnv(t, 15*time.Minute)
	e.clock.Advance(-beforeTheWait)
	project := e.project("shop", e.workflow("flow", "build").Id)
	e.runnerOf("r1", "a", 1, false)
	other := e.runnerOf("r2", "b", 1, false)
	e.started(project.Id)
	e.clock.Advance(beforeTheWait)
	e.writeRunner(other, false, nil)
	e.writeRunner(other, true, nil)
	e.closeFor(other)
	if age := e.oldestWait(); age < beforeTheWait-5*time.Minute {
		t.Errorf("oldest wait = %v, want about %v", age, beforeTheWait)
	}
}
