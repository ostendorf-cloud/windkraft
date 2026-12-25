// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
)

// counted returns the failures and interruptions of the step build of a task.
func (e *schedEnv) counted(task uuid.UUID) (failures, interruptions int) {
	e.t.Helper()
	err := e.pool.QueryRow(e.t.Context(), "SELECT coalesce(sum(failures), 0), coalesce(sum(interruptions), 0) FROM task_step_counters WHERE task_id = $1", task).
		Scan(&failures, &interruptions)
	if err != nil {
		e.t.Fatalf("read the counters: %v", err)
	}
	return failures, interruptions
}

func (e *schedEnv) needsAttention(task uuid.UUID, reason string) {
	e.t.Helper()
	got := e.getTask(task)
	if got.State != gen.TaskState("needs_attention") || got.AttentionReason == nil || string(*got.AttentionReason) != reason {
		e.t.Fatalf("task = %+v, want needs_attention with %s", got, reason)
	}
}

func TestAnInterruptedRunRepeatsUntilTheThirdInARow(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	shutdown := "the runner shut down"

	for n := 1; n <= 2; n++ {
		if err := e.run(engine.RunFinished{Interrupted: true, Error: &shutdown}, start.RunID); err != nil {
			t.Fatalf("RunFinished: %v", err)
		}
		var state string
		if err := e.pool.QueryRow(t.Context(), "SELECT state FROM runs WHERE id = $1", start.RunID).Scan(&state); err != nil || state != "lost" {
			t.Fatalf("run = %s, %v, want lost", state, err)
		}
		if failures, interruptions := e.counted(task.Id); failures != 0 || interruptions != n {
			t.Fatalf("failures = %d, interruptions = %d, want 0 and %d", failures, interruptions, n)
		}
		e.tick()
		start = e.hub.lastStart(t)
	}
	if err := e.run(engine.RunFinished{Interrupted: true, Error: &shutdown}, start.RunID); err != nil {
		t.Fatalf("RunFinished: %v", err)
	}
	e.needsAttention(task.Id, "run_failed")
}

func TestATaskContinuesWhenItsRunnerReturns(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		lose func(e *schedEnv, runner uuid.UUID)
		back func(e *schedEnv, runner uuid.UUID)
	}{
		"away": {
			lose: func(e *schedEnv, runner uuid.UUID) {
				e.hub.disconnect(runner)
				e.clock.Advance(engine.RunnerGoneAfter + time.Minute)
			},
			back: func(e *schedEnv, runner uuid.UUID) { e.hub.connect(runner) },
		},
		// A task that a disable moved to needs attention before the upgrade: a pause moves none.
		"disabled before the upgrade": {
			lose: func(e *schedEnv, runner uuid.UUID) {
				e.disableRunner(runner)
				var task uuid.UUID
				if err := e.pool.QueryRow(e.t.Context(), "SELECT id FROM tasks WHERE runner_id = $1", runner).Scan(&task); err != nil {
					e.t.Fatalf("read the task: %v", err)
				}
				e.apply(task, engine.Command{Kind: engine.CmdAttention, Reason: engine.ReasonRunnerLost})
			},
			back: func(e *schedEnv, runner uuid.UUID) { e.exec("UPDATE runners SET enabled = true WHERE id = $1", runner) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			w := e.workflow("flow", "build")
			project := e.project("shop", w.Id)
			// Without read access the task waits for its own runner.
			runner := e.runnerOf("r1", "a", 1, true)
			e.exec("UPDATE runners SET read_access = false WHERE id = $1", runner)
			task := e.boundTask(project.Id, runner, "lost")

			tc.lose(e, runner)
			e.tick()
			e.tick()
			e.needsAttention(task.Id, "runner_lost")
			onlyAttention := func() {
				t.Helper()
				// The runner that stayed away has a message of its own.
				const others = "SELECT count(*) FROM notifications WHERE kind <> 'runner_disconnected'"
				if all, asked := e.count(others), e.count(others+" AND reason = $1", engine.ReasonNeedsAttention); all != 1 || asked != 1 {
					t.Fatalf("notifications = %d, %d with %s, want one", all, asked, engine.ReasonNeedsAttention)
				}
			}
			onlyAttention()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ch := e.bus.Subscribe(ctx)
			tc.back(e, runner)
			e.tick()
			if st, status := e.state(task.Id); st != "active" || status != "running" {
				t.Fatalf("after the return: %s/%s, want active/running", st, status)
			}
			onlyAttention()
			for {
				select {
				case ev := <-ch:
					if ev.Kind == events.KindInbox && ev.TaskID != nil && *ev.TaskID == task.Id {
						return
					}
				case <-time.After(5 * time.Second):
					t.Fatal("no inbox event for the task that continues")
				}
			}
		})
	}
}

func TestAReturningRunnerLeavesAMovedTaskAlone(t *testing.T) {
	t.Parallel()
	for name, moved := range map[string]func(e *schedEnv, task, other uuid.UUID){
		"rebound": func(e *schedEnv, task, other uuid.UUID) {
			e.do("POST", "/tasks/"+task.String()+"/rebind", map[string]any{"runner_id": other})
		},
		"deferred": func(e *schedEnv, task, _ uuid.UUID) { e.do("POST", "/tasks/"+task.String()+"/defer", nil) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			w := e.workflow("flow", "build")
			project := e.project("shop", w.Id)
			runner := e.runnerOf("r1", "a", 1, true)
			e.exec("UPDATE runners SET read_access = false WHERE id = $1", runner)
			task := e.boundTask(project.Id, runner, "lost")
			e.disableRunner(runner)
			e.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: engine.ReasonRunnerLost})
			e.needsAttention(task.Id, "runner_lost")
			other := e.runnerOf("r2", "b", 1, false)

			moved(e, task.Id, other)
			before := e.getTask(task.Id)
			e.exec("UPDATE runners SET enabled = true WHERE id = $1", runner)
			e.tick()
			if got := e.getTask(task.Id); got.State != before.State || len(e.hub.started()) != 0 {
				t.Errorf("task = %s, started %v, want %s and none", got.State, e.hub.started(), before.State)
			}
		})
	}
}
