// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
)

// fullRunner is a runner whose only slot a task holds.
type fullRunner struct {
	*schedEnv
	project gen.Project
	first   uuid.UUID
}

func newFullRunner(t *testing.T) *fullRunner {
	t.Helper()
	e := newSchedEnv(t)
	f := &fullRunner{schedEnv: e, project: e.project("shop", e.workflow("flow", "build").Id)}
	f.first = e.runnerWith("first", true, capacity{"claude", "claude-a", 1})
	e.running(f.project.Id)
	return f
}

// idle connects a second runner with a free slot.
func (f *fullRunner) idle(name, account string) uuid.UUID {
	f.t.Helper()
	return f.runnerWith(name, true, capacity{"claude", account, 1})
}

// bound is a task that waits for the full runner, after a run that ended in lastRun.
func (f *fullRunner) bound(lastRun string) uuid.UUID {
	f.t.Helper()
	return f.boundTask(f.project.Id, f.first, lastRun).Id
}

func (e *schedEnv) checked() []cleanedWorkspace {
	e.hub.mu.Lock()
	defer e.hub.mu.Unlock()
	return slices.Clone(e.hub.checkedCleanups)
}

// keptRowsOf counts the workspaces noted for the task: all, and those the runner is to check.
func (e *schedEnv) keptRowsOf(task uuid.UUID) (all, toCheck int) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.t.Context(), "SELECT count(*), count(*) FILTER (WHERE check_pushed) FROM kept_workspaces WHERE task_id = $1", task).Scan(&all, &toCheck); err != nil {
		e.t.Fatalf("count kept workspaces: %v", err)
	}
	return all, toCheck
}

// keptComments lists the bodies of the comments that name a runner that keeps work.
func (e *schedEnv) keptComments(task uuid.UUID) []string {
	e.t.Helper()
	list := decode[gen.CommentList](e.t, e.do(http.MethodGet, "/tasks/"+task.String()+"/comments", nil), http.StatusOK)
	var out []string
	for _, c := range list.Items {
		if c.Code != nil && *c.Code == engine.CodeWorkKept {
			out = append(out, c.Body)
		}
	}
	return out
}

func (e *schedEnv) answerCleanup(runner, task uuid.UUID, kept bool) {
	e.t.Helper()
	if err := e.svc.Reports().CleanupFinished(e.t.Context(), runner, task, kept); err != nil {
		e.t.Fatalf("CleanupFinished: %v", err)
	}
}

// helloOf is the answer to the hello of a runner that has the workspace of the task.
func (e *schedEnv) helloOf(runner, task uuid.UUID) []engine.CleanupTask {
	e.t.Helper()
	rec, err := e.svc.Reports().RunnerConnected(e.t.Context(), runner, engine.Hello{Workspaces: []uuid.UUID{task}})
	if err != nil {
		e.t.Fatalf("RunnerConnected: %v", err)
	}
	return slices.DeleteFunc(rec.CleanupTasks, func(c engine.CleanupTask) bool { return c.TaskID != task })
}

func (f *fullRunner) wantMoved(task, to uuid.UUID) {
	f.t.Helper()
	f.wantOn(task, to, "with a free slot elsewhere")
	if start := f.hub.startOf(f.t, task); start.Resume {
		f.t.Errorf("the run on the other runner resumes a session")
	}
	if got, want := f.checked(), []cleanedWorkspace{{runner: f.first, task: task}}; !slices.Equal(got, want) {
		f.t.Errorf("checked clean-ups = %v, want %v", got, want)
	}
	if got := f.keptComments(task); len(got) != 0 {
		f.t.Errorf("comments = %q before the runner answered", got)
	}
}

func (f *fullRunner) wantWaiting(task uuid.UUID, unpushed bool) {
	f.t.Helper()
	f.wantOn(task, f.first, "while it waits")
	got := f.getTask(task)
	if got.WaitingReason == nil || *got.WaitingReason != "no_slot" || got.WaitsWithUnpushedWork != unpushed {
		f.t.Errorf("waiting reason = %v, unpushed %v, want no_slot and %v", got.WaitingReason, got.WaitsWithUnpushedWork, unpushed)
	}
	if n := len(f.checked()); n != 0 {
		f.t.Errorf("%d clean-ups", n)
	}
}

func TestATaskLeavesAFullRunnerWhenItsWorkIsPushed(t *testing.T) {
	t.Parallel()
	for name, lastRun := range map[string]string{"after a run that succeeded": "succeeded", "without a run": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFullRunner(t)
			task := f.bound(lastRun)
			second := f.idle("second", "claude-b")

			f.tick()

			f.wantMoved(task, second)
			if got := f.getTask(task); got.WaitingReason != nil || got.WaitsWithUnpushedWork {
				t.Errorf("a running task waits: %v, %v", got.WaitingReason, got.WaitsWithUnpushedWork)
			}
		})
	}
}

func TestATaskInAQueueStepLeavesAFullRunner(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "queued", "steps": []map[string]any{
		{"key": "ready", "name": "Ready", "type": "queue", "outcomes": []map[string]any{{"key": "go", "to": "next"}}},
		agentStep("build"),
	}}), http.StatusCreated)
	project := e.project("shop", w.Id)
	first := e.runnerWith("first", true, capacity{"claude", "claude-a", 1})
	e.exec("UPDATE runner_capacities SET slots = 0 WHERE runner_id = $1", first)
	task := e.boundTask(project.Id, first, "succeeded").Id
	second := e.runnerWith("second", true, capacity{"claude", "claude-b", 1})

	e.tick()
	e.tick()

	e.wantOn(task, second, "after the queue")
	if start := e.hub.startOf(t, task); start.StepKey != "build" {
		t.Errorf("step = %s", start.StepKey)
	}
}

func TestAnAccountWithoutSlotsCountsAsFull(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	first := e.runnerWith("first", true, capacity{"claude", "claude-a", 1})
	e.exec("UPDATE runner_capacities SET slots = 0 WHERE runner_id = $1", first)
	task := e.boundTask(project.Id, first, "succeeded").Id
	second := e.runnerWith("second", true, capacity{"claude", "claude-b", 1})

	e.tick()

	e.wantOn(task, second, "with a free slot elsewhere")
}

func TestATaskWithWorkThatMayNotBePushedStaysOnAFullRunner(t *testing.T) {
	t.Parallel()
	for _, lastRun := range []string{"failed", "lost"} {
		t.Run(lastRun, func(t *testing.T) {
			t.Parallel()
			f := newFullRunner(t)
			task := f.bound(lastRun)
			f.idle("second", "claude-b")

			f.tick()

			f.wantWaiting(task, true)
		})
	}
}

// Each case has a task that would move without the border it guards.
func TestATaskStaysWhenNoOtherRunnerMayTakeIt(t *testing.T) {
	t.Parallel()
	for name, border := range map[string]func(f *fullRunner){
		"wider read access": func(f *fullRunner) {
			f.exec("UPDATE runners SET read_access = false WHERE id = $1", f.first)
			f.idle("second", "claude-b")
		},
		"not allowed": func(f *fullRunner) {
			f.idle("second", "claude-b")
			f.allowRunners(f.project.Id, f.first)
		},
		"without the repository": func(f *fullRunner) { f.hub.allow(f.idle("second", "claude-b"), "other/repository") },
		"full too": func(f *fullRunner) {
			f.exec("UPDATE runner_capacities SET slots = 0 WHERE runner_id = $1", f.idle("second", "claude-b"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFullRunner(t)
			task := f.bound("succeeded")
			border(f)

			f.tick()

			f.wantWaiting(task, false)
		})
	}
}

func TestARunnerThatIsAwayOrHeldOffIsNotFull(t *testing.T) {
	t.Parallel()
	for name, border := range map[string]func(f *fullRunner){
		"disconnected": func(f *fullRunner) {
			f.hub.mu.Lock()
			defer f.hub.mu.Unlock()
			delete(f.hub.connected, f.first)
		},
		"held off": func(f *fullRunner) {
			f.exec("UPDATE runners SET refused_reason = 'r', refused_until = $1 WHERE id = $2", f.clock.Now().Add(engine.RefusalHoldOff), f.first)
		},
		"held off for the project": func(f *fullRunner) {
			f.exec("INSERT INTO runner_project_refusals (runner_id, project_id, reason, refused_until) VALUES ($1, $2, 'r', $3)",
				f.first, f.project.Id, f.clock.Now().Add(engine.RefusalHoldOff))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFullRunner(t)
			task := f.bound("succeeded")
			f.idle("second", "claude-b")
			border(f)

			f.tick()

			f.wantOn(task, f.first, "while the runner gets no run")
		})
	}
}

func TestASessionStaysWhileAnotherAccountOfItsRunnerIsFree(t *testing.T) {
	t.Parallel()
	f := newFullRunner(t)
	f.secondAccount(f.first)
	task := f.bound("succeeded")
	f.exec("UPDATE sessions SET account = 'claude-a', model = '' WHERE task_id = $1", task)
	f.idle("second", "claude-c")

	f.tick()

	f.wantOn(task, f.first, "while it waits for the account of its session")
}

func TestATaskDoesNotReturnToARunnerThatKeepsItsOldWorkspace(t *testing.T) {
	t.Parallel()
	f := newFullRunner(t)
	task := f.bound("succeeded")
	second := f.idle("second", "claude-b")
	f.exec("INSERT INTO kept_workspaces (task_id, runner_id) VALUES ($1, $2)", task, second)

	f.tick()
	f.wantWaiting(task, false)

	third := f.idle("third", "claude-c")
	f.tick()
	f.wantMoved(task, third)
}

func TestAMoveOffAFullRunnerThatIsNotSentLeavesTheWorkspace(t *testing.T) {
	t.Parallel()
	f := newFullRunner(t)
	task := f.bound("succeeded")
	f.idle("second", "claude-b")
	f.hub.failStart = engine.ErrRunnerGone

	f.tick()

	f.wantOn(task, f.first, "after the frame was not sent")
	if all, _ := f.keptRowsOf(task); all != 0 || len(f.checked()) != 0 {
		t.Errorf("kept rows = %d, clean-ups = %v", all, f.checked())
	}
}

// moved is a task that left a full runner, which has not answered its clean-up.
func moved(t *testing.T) (*fullRunner, uuid.UUID) {
	t.Helper()
	f := newFullRunner(t)
	task := f.bound("succeeded")
	f.idle("second", "claude-b")
	f.tick()
	if all, toCheck := f.keptRowsOf(task); all != 1 || toCheck != 1 {
		t.Fatalf("kept rows = %d, to check %d, want 1 and 1", all, toCheck)
	}
	return f, task
}

func TestARunnerThatRemovedAWorkspaceKeepsNothing(t *testing.T) {
	t.Parallel()
	f, task := moved(t)

	f.answerCleanup(f.first, task, false)

	if all, _ := f.keptRowsOf(task); all != 0 {
		t.Errorf("kept rows = %d", all)
	}
	if got := f.keptComments(task); len(got) != 0 {
		t.Errorf("comments = %q", got)
	}
}

func TestATaskThatReturnedToAKeptWorkspaceHasItCheckedWhenItLeaves(t *testing.T) {
	t.Parallel()
	f := newFullRunner(t)
	task := f.bound("succeeded")
	f.exec("INSERT INTO kept_workspaces (task_id, runner_id) VALUES ($1, $2)", task, f.first)
	second := f.idle("second", "claude-b")

	f.tick()

	f.wantMoved(task, second)
	f.answerCleanup(f.first, task, false)
	if all, _ := f.keptRowsOf(task); all != 0 {
		t.Errorf("kept rows = %d after the runner removed the workspace", all)
	}
}

func TestARunnerThatFindsUnpushedWorkKeepsTheWorkspaceAndTheTaskSaysSo(t *testing.T) {
	t.Parallel()
	f, task := moved(t)

	f.answerCleanup(f.first, task, true)
	f.answerCleanup(f.first, task, true)

	if got := f.keptComments(task); !slices.Equal(got, []string{"first"}) {
		t.Errorf("comments = %q, want the first runner once", got)
	}
	if all, toCheck := f.keptRowsOf(task); all != 1 || toCheck != 0 {
		t.Errorf("kept rows = %d, to check %d, want a kept workspace", all, toCheck)
	}
	if got := f.helloOf(f.first, task); len(got) != 0 {
		t.Errorf("the hello of the runner gets %+v", got)
	}
	decode[gen.Task](t, f.do(http.MethodPost, "/tasks/"+task.String()+"/cancel", nil), http.StatusOK)
	if got := f.helloOf(f.first, task); len(got) != 1 || got[0].KeepUnpushed {
		t.Errorf("the hello after the end gets %+v, want a plain clean-up", got)
	}
}

// The check can answer late, for example after a slow fetch.
func TestATaskThatIsBackOnItsRunnerGetsNoCommentFromALateCheck(t *testing.T) {
	t.Parallel()
	f, task := moved(t)
	f.exec("UPDATE tasks SET runner_id = $1 WHERE id = $2", f.first, task)

	f.answerCleanup(f.first, task, true)

	if got := f.keptComments(task); len(got) != 0 {
		t.Errorf("comments = %q about the runner of the task", got)
	}
	if all, _ := f.keptRowsOf(task); all != 0 {
		t.Errorf("kept rows = %d", all)
	}
}

func TestARunnerThatDidNotAnswerIsAskedAgainWithTheCheck(t *testing.T) {
	t.Parallel()
	f, task := moved(t)

	if got := f.helloOf(f.first, task); len(got) != 1 || !got[0].KeepUnpushed {
		t.Errorf("the hello gets %+v, want a checked clean-up", got)
	}
	rec, err := f.svc.Reports().RunnerConnected(t.Context(), f.first, engine.Hello{PendingCleanups: []uuid.UUID{task}})
	if err != nil || slices.Contains(rec.SkipCleanups, task) {
		t.Errorf("the pending clean-up is skipped: %v, %v", rec.SkipCleanups, err)
	}
}

func TestARunnerThatCannotCheckKeepsTheWorkspace(t *testing.T) {
	t.Parallel()
	f := newFullRunner(t)
	f.hub.cannotCheck = map[uuid.UUID]bool{f.first: true}
	task := f.bound("succeeded")
	second := f.idle("second", "claude-b")

	f.tick()

	f.wantOn(task, second, "with a free slot elsewhere")
	if got := f.keptComments(task); !slices.Equal(got, []string{"first"}) {
		t.Errorf("comments = %q", got)
	}
	if all, toCheck := f.keptRowsOf(task); all != 1 || toCheck != 0 || len(f.checked()) != 0 {
		t.Errorf("kept rows = %d, to check %d, clean-ups %v", all, toCheck, f.checked())
	}
}

func TestTheReasonOfAWaitingTaskReachesOpenPages(t *testing.T) {
	t.Parallel()
	f := newFullRunner(t)
	task := f.bound("failed")
	stream := f.bus.Subscribe(t.Context())
	// The event without an ID tells the open pages to read their tasks again.
	reasonEvents := func() (n int) {
		for {
			select {
			case ev := <-stream:
				if ev.Kind == events.KindTask && ev.ID == uuid.Nil {
					n++
				}
			default:
				return n
			}
		}
	}

	f.tick()
	if n := reasonEvents(); n != 1 {
		t.Errorf("%d events for a new reason, want 1", n)
	}
	f.tick()
	if n := reasonEvents(); n != 0 {
		t.Errorf("%d events for a pass without a change", n)
	}
	f.exec("UPDATE runners SET refused_reason = 'r', refused_until = $1 WHERE id = $2", f.clock.Now().Add(engine.RefusalHoldOff), f.first)
	f.tick()
	if got := f.getTask(task); got.WaitingReason == nil || *got.WaitingReason != "runner_refused" || got.WaitsWithUnpushedWork {
		t.Errorf("waiting reason = %v, unpushed %v", got.WaitingReason, got.WaitsWithUnpushedWork)
	}
	if n := reasonEvents(); n != 1 {
		t.Errorf("%d events for a changed reason, want 1", n)
	}
	decode[gen.Task](t, f.do(http.MethodPost, "/tasks/"+task.String()+"/cancel", nil), http.StatusOK)
	if got := f.getTask(task); got.WaitingReason != nil {
		t.Errorf("a task that is over waits: %v", *got.WaitingReason)
	}
}
