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
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// limitMove is a task whose first run is on the only runner there is, and a
// second runner on another account that can take over.
type limitMove struct {
	*schedEnv
	task          gen.Task
	start         engine.RunStart
	first, second uuid.UUID
}

func newLimitMove(t *testing.T) *limitMove {
	t.Helper()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	m := &limitMove{schedEnv: e, first: e.runnerWith("first", true, capacity{"claude", "claude-a", 1})}
	m.task, m.start = e.running(project.Id)
	m.second = e.runnerWith("second", true, capacity{"claude", "claude-b", 1})
	return m
}

// hitLimit ends the newest run of the task at a usage limit and lets the
// scheduler place the task again.
func (m *limitMove) hitLimit() {
	m.t.Helper()
	m.failRun(m.hub.startOf(m.t, m.task.Id).RunID, true)
	m.tick()
}

// keptNotes lists the bodies of the comments that name a runner that keeps work.
func (m *limitMove) keptNotes() []string {
	m.t.Helper()
	list := decode[gen.CommentList](m.t, m.do(http.MethodGet, "/tasks/"+m.task.Id.String()+"/comments", nil), http.StatusOK)
	var out []string
	for _, c := range list.Items {
		if c.Code != nil && *c.Code == "work_kept_on_runner" {
			out = append(out, c.Body)
		}
	}
	return out
}

// cleanedRunners lists the runners that were asked to remove the workspace of
// the task, one entry for each time.
func (m *limitMove) cleanedRunners() []uuid.UUID {
	m.hub.mu.Lock()
	defer m.hub.mu.Unlock()
	var out []uuid.UUID
	for _, c := range m.hub.cleanedOn {
		if c.task == m.task.Id {
			out = append(out, c.runner)
		}
	}
	return out
}

func (m *limitMove) wantCleaned(when string, want ...uuid.UUID) {
	m.t.Helper()
	got := m.cleanedRunners()
	byID := func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) }
	slices.SortFunc(got, byID)
	slices.SortFunc(want, byID)
	if !slices.Equal(got, want) {
		m.t.Errorf("%s: clean-ups for %v, want %v", when, got, want)
	}
}

// helloCleans reports whether the hello of a runner that still has the
// workspace of the task is answered with its clean-up.
func (m *limitMove) helloCleans(runner uuid.UUID) bool {
	m.t.Helper()
	rec, err := m.svc.Reports().RunnerConnected(m.t.Context(), runner, engine.Hello{Workspaces: []uuid.UUID{m.task.Id}})
	if err != nil {
		m.t.Fatalf("RunnerConnected: %v", err)
	}
	return slices.ContainsFunc(rec.CleanupTasks, func(c engine.CleanupTask) bool { return c.TaskID == m.task.Id })
}

func (m *limitMove) finish() {
	m.t.Helper()
	m.finishRun(m.hub.startOf(m.t, m.task.Id).RunID, `{"outcome":"ok","comment":"Done."}`)
	if state, _ := m.state(m.task.Id); state != "done" {
		m.t.Fatalf("task = %s, want done", state)
	}
}

func (m *limitMove) cancel() {
	m.t.Helper()
	decode[gen.Task](m.t, m.do(http.MethodPost, "/tasks/"+m.task.Id.String()+"/cancel", nil), http.StatusOK)
}

func (m *limitMove) keptRows() int {
	m.t.Helper()
	var n int
	if err := m.pool.QueryRow(m.t.Context(), "SELECT count(*) FROM kept_workspaces WHERE task_id = $1", m.task.Id).Scan(&n); err != nil {
		m.t.Fatalf("count kept workspaces: %v", err)
	}
	return n
}

func TestAUsageLimitMovesAReadyTaskAndNamesTheRunnerThatKeepsTheWork(t *testing.T) {
	t.Parallel()
	m := newLimitMove(t)
	m.exec("UPDATE task_step_counters SET visits = 2, failures = 1 WHERE task_id = $1 AND step_key = 'build'", m.task.Id)

	m.hitLimit()

	start := m.hub.startOf(t, m.task.Id)
	if start.RunID == m.start.RunID || start.Resume {
		t.Fatalf("start = %+v", start)
	}
	m.wantOn(m.task.Id, m.second, "after the limit")
	var visits, failures int
	if err := m.pool.QueryRow(t.Context(), "SELECT visits, failures FROM task_step_counters WHERE task_id = $1 AND step_key = 'build'", m.task.Id).Scan(&visits, &failures); err != nil ||
		visits != 2 || failures != 1 {
		t.Errorf("visits = %d, failures = %d, %v", visits, failures, err)
	}
	if got := m.keptNotes(); !slices.Equal(got, []string{"first"}) {
		t.Errorf("kept notes = %q, want the first runner once", got)
	}
	m.wantCleaned("after the move")
}

func TestARunnerThatKeepsWorkConnectsAgainWithoutACleanup(t *testing.T) {
	t.Parallel()
	m := newLimitMove(t)
	m.hitLimit()

	if m.helloCleans(m.first) {
		t.Error("the runner that keeps the work is told to remove it")
	}
}

// pendingCleanupSkipped reports whether a clean-up the runner has not confirmed
// is left out when it connects.
func (m *limitMove) pendingCleanupSkipped(runner uuid.UUID) bool {
	m.t.Helper()
	rec, err := m.svc.Reports().RunnerConnected(m.t.Context(), runner, engine.Hello{PendingCleanups: []uuid.UUID{m.task.Id}})
	if err != nil {
		m.t.Fatalf("RunnerConnected: %v", err)
	}
	return slices.Contains(rec.SkipCleanups, m.task.Id)
}

func TestAPendingCleanupLeavesAKeptWorkspaceUntilTheTaskIsOver(t *testing.T) {
	t.Parallel()
	m := newLimitMove(t)
	m.hitLimit()

	if !m.pendingCleanupSkipped(m.first) {
		t.Error("a clean-up from before removes the work the runner keeps")
	}

	m.cancel()
	if m.pendingCleanupSkipped(m.first) {
		t.Error("the clean-up of a task that is over is skipped")
	}
}

func TestTheEndOfATaskCleansUpEveryRunnerThatKeptWork(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*limitMove){"done": (*limitMove).finish, "canceled": (*limitMove).cancel} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newLimitMove(t)
			m.hitLimit()

			end(m)

			m.wantCleaned("at the end", m.first, m.second)
			if !m.helloCleans(m.first) {
				t.Error("the hello of the runner gets no clean-up for the task that is over")
			}
			if n := m.keptRows(); n != 0 {
				t.Errorf("kept rows = %d after the end", n)
			}
		})
	}
}

func TestATaskThatMovesTwiceKeepsItsWorkOnBothRunners(t *testing.T) {
	t.Parallel()
	m := newLimitMove(t)
	m.hitLimit()
	third := m.runnerWith("third", true, capacity{"claude", "claude-c", 1})
	m.hitLimit()

	m.wantOn(m.task.Id, third, "after the second limit")
	if got := m.keptNotes(); !slices.Equal(got, []string{"first", "second"}) {
		t.Errorf("kept notes = %q", got)
	}
	m.wantCleaned("after the moves")
	if m.helloCleans(m.first) || m.helloCleans(m.second) {
		t.Error("a runner that keeps work is told to remove it")
	}

	m.finish()
	m.wantCleaned("at the end", m.first, m.second, third)
}

func TestAMoveThatIsNotSentKeepsNoWorkspace(t *testing.T) {
	t.Parallel()
	m := newLimitMove(t)
	m.hub.failStart = engine.ErrRunnerGone
	m.hitLimit()

	m.wantOn(m.task.Id, m.first, "after the frame was not sent")
	if got := m.keptNotes(); len(got) != 0 {
		t.Errorf("kept notes = %q after a start that was not sent", got)
	}
	if n := m.keptRows(); n != 0 {
		t.Errorf("kept rows = %d after a start that was not sent", n)
	}

	m.hub.failStart = nil
	m.tick()
	m.wantOn(m.task.Id, m.second, "with its run")
	if got := m.keptNotes(); !slices.Equal(got, []string{"first"}) {
		t.Errorf("kept notes = %q, want one", got)
	}
}

func TestAMoveWithAStartFrameAboveTheLimitKeepsNoWorkspace(t *testing.T) {
	t.Parallel()
	m := newLimitMove(t)
	m.hub.failStart = &wire.FrameTooLargeError{Size: wire.MaxTextFrame + 1, Limit: wire.MaxTextFrame}
	m.hitLimit()

	m.wantOn(m.task.Id, m.first, "after the frame was too large")
	got := m.getTask(m.task.Id)
	if got.State != gen.TaskStateNeedsAttention || got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReasonBriefTooLarge {
		t.Errorf("task = %s %v, want needs_attention brief_too_large", got.State, got.AttentionReason)
	}
	if got := m.keptNotes(); len(got) != 0 {
		t.Errorf("kept notes = %q after a start that was not sent", got)
	}
	if n := m.keptRows(); n != 0 {
		t.Errorf("kept rows = %d after a start that was not sent", n)
	}
	m.wantCleaned("after the frame was too large")
}

func TestAPersonWhoMovesATaskOffARunnerItReturnedToRemovesItsWork(t *testing.T) {
	t.Parallel()
	m := newLimitMove(t)
	m.hitLimit()
	// The pause of the first account is over, the second one hits its limit.
	m.clock.Advance(24 * time.Hour)
	m.hitLimit()
	m.wantOn(m.task.Id, m.first, "after the return")
	m.wantCleaned("after the return")

	m.failRun(m.hub.startOf(t, m.task.Id).RunID, false)
	m.switchRunner(m.first, false)
	decode[gen.Task](t, m.rebind(m.task.Id, m.second), http.StatusOK)

	m.wantCleaned("after the move of a person", m.first)
	if !m.helloCleans(m.first) {
		t.Error("the runner a person moved the task away from still keeps its work")
	}
	if m.helloCleans(m.second) {
		t.Error("the runner of the task is told to remove its work")
	}
}

func TestARunnerAPersonMovedATaskAwayFromIsCleanedUpWhenItConnects(t *testing.T) {
	t.Parallel()
	m := newLimitMove(t)
	m.failRun(m.start.RunID, false)
	m.switchRunner(m.first, false)
	decode[gen.Task](t, m.rebind(m.task.Id, m.second), http.StatusOK)

	m.wantCleaned("after the move", m.first)
	if !m.helloCleans(m.first) {
		t.Error("the hello of the old runner gets no clean-up")
	}
}
