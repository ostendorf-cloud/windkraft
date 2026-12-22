// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func (e *schedEnv) leaseOfTask(task uuid.UUID) int64 {
	e.t.Helper()
	var lease int64
	if err := e.pool.QueryRow(e.t.Context(), "SELECT lease FROM tasks WHERE id = $1", task).Scan(&lease); err != nil {
		e.t.Fatalf("lease of the task: %v", err)
	}
	return lease
}

func TestStartOfARunCarriesTheLeaseOfTheTask(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	if start.Lease < 1 || start.Lease != e.leaseOfTask(task.Id) {
		t.Errorf("lease of the start = %d, of the task = %d", start.Lease, e.leaseOfTask(task.Id))
	}
	if !start.Push {
		t.Error("a step of the default shape does not push")
	}
	if start.PushRule.RequireSignoff || start.PushRule.RequireSignature || len(start.PushRule.BlockedPaths) != 0 {
		t.Errorf("push rule = %+v", start.PushRule)
	}
}

func TestStartOfARunCarriesThePushRuleOfTheProject(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	body := map[string]any{"push_rule": map[string]any{"require_signoff": true, "require_signature": false, "blocked_paths": []string{"secrets/", "*.pem"}}}
	got := decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), body), http.StatusOK)
	if !got.PushRule.RequireSignoff || len(got.PushRule.BlockedPaths) != 2 {
		t.Fatalf("project = %+v", got.PushRule)
	}
	_, start := e.running(project.Id)
	if !start.PushRule.RequireSignoff || start.PushRule.RequireSignature || strings.Join(start.PushRule.BlockedPaths, ",") != "secrets/,*.pem" {
		t.Errorf("push rule of the start = %+v", start.PushRule)
	}
}

func TestStaleStartedFrameIsDropped(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	// The fake hub reports the start at once. Put the run back to starting, and let the lease of the task rise.
	e.exec("UPDATE runs SET state = 'starting' WHERE id = $1", start.RunID)
	e.exec("UPDATE tasks SET lease = lease + 1 WHERE id = $1", task.Id)
	start.Lease++
	if err := e.svc.Reports().RunStarted(t.Context(), start.RunID, start.Lease-1); err != nil {
		t.Fatalf("RunStarted: %v", err)
	}
	var state string
	if err := e.pool.QueryRow(t.Context(), "SELECT state FROM runs WHERE id = $1", start.RunID).Scan(&state); err != nil || state != "starting" {
		t.Errorf("a stale started frame moved the run to %q, %v", state, err)
	}
	if err := e.svc.Reports().RunStarted(t.Context(), start.RunID, start.Lease); err != nil {
		t.Fatalf("RunStarted: %v", err)
	}
	if err := e.pool.QueryRow(t.Context(), "SELECT state FROM runs WHERE id = $1", start.RunID).Scan(&state); err != nil || state != "running" {
		t.Errorf("run = %q, %v", state, err)
	}
}

func TestFinishedFrameOfAnOldLeaseStopsTheRunAndLeavesTheTask(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	// The task moved on: its lease is higher than the one of the run, and the run is no longer its own.
	e.exec("UPDATE tasks SET lease = lease + 1, current_run_id = NULL, step_status = 'waiting' WHERE id = $1", task.Id)
	before := e.getTask(task.Id)

	zero := 0
	if err := e.svc.Reports().RunFinished(t.Context(), start.RunID, engine.RunFinished{
		Lease: start.Lease, ExitCode: &zero, Result: ptr(okResult("no_questions")),
	}); err != nil {
		t.Fatalf("RunFinished: %v", err)
	}
	var state string
	if err := e.pool.QueryRow(t.Context(), "SELECT state FROM runs WHERE id = $1", start.RunID).Scan(&state); err != nil || state != "stopped" {
		t.Errorf("run = %q, %v", state, err)
	}
	after := e.getTask(task.Id)
	if stepOf(after) != stepOf(before) || after.State != before.State {
		t.Errorf("the task moved: before %+v, after %+v", before, after)
	}
}

// A runner that lost the data of its run reports it with lease 0. The task must not stay running.
func TestStaleReportOfTheCurrentRunCountsAsAnInterruption(t *testing.T) {
	t.Parallel()
	for name, stopped := range map[string]bool{"finished": false, "stopped": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, project, _ := reportsEnv(t)
			task, start := e.running(project.Id)

			zero := 0
			if err := e.svc.Reports().RunFinished(t.Context(), start.RunID, engine.RunFinished{
				Lease: 0, ExitCode: &zero, Stopped: stopped, Result: ptr(okResult("no_questions")),
			}); err != nil {
				t.Fatalf("RunFinished: %v", err)
			}
			var state string
			var outcome *string
			if err := e.pool.QueryRow(t.Context(), "SELECT state, outcome FROM runs WHERE id = $1", start.RunID).Scan(&state, &outcome); err != nil || state != "lost" || outcome != nil {
				t.Errorf("run = %q, outcome %v, %v", state, outcome, err)
			}
			if got := e.getTask(task.Id); stepOf(got) != stepOf(task) || got.State != gen.TaskState("active") {
				t.Fatalf("the task = %+v", got)
			}
			e.tick()
			if next := e.hub.lastStart(t); next.TaskID != task.Id || next.RunID == start.RunID {
				t.Errorf("the step did not run again: %+v", next)
			}
		})
	}
}

func (e *schedEnv) confirmedPush(task uuid.UUID) *uuid.UUID {
	e.t.Helper()
	var run *uuid.UUID
	if err := e.pool.QueryRow(e.t.Context(), "SELECT push_confirmed_run FROM tasks WHERE id = $1", task).Scan(&run); err != nil {
		e.t.Fatalf("confirmed push of the task: %v", err)
	}
	return run
}

func (e *schedEnv) confirmPush(runner uuid.UUID, start engine.RunStart) {
	e.t.Helper()
	ok, reason, err := e.svc.Reports().Confirm(e.t.Context(), runner, start.TaskID, start.Lease, engine.EffectPush)
	if err != nil || !ok {
		e.t.Fatalf("Confirm: %v %q %v", ok, reason, err)
	}
}

func TestAConfirmedPushThatDidNotHappenIsForgotten(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	task, start := e.running(project.Id)
	e.confirmPush(runner, start)
	if err := e.run(engine.RunFinished{Error: ptr("push failed"), Pushed: new(false)}, start.RunID); err != nil {
		t.Fatalf("RunFinished: %v", err)
	}
	if got := e.confirmedPush(task.Id); got != nil {
		t.Errorf("the confirmed push is still noted: %v", got)
	}
	e.tick()
	if next := e.hub.lastStart(t); next.RunID == start.RunID || next.BranchPushed {
		t.Errorf("the next run takes the branch for pushed: %+v", next)
	}
}

func TestAConfirmedPushOfALostRunnerIsKeptUntilARename(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	task, first := e.running(project.Id)
	e.confirmPush(runner, first)
	lose := func(run uuid.UUID) {
		t.Helper()
		if err := e.svc.LoseRun(t.Context(), run, "gone", engine.LossNotReported); err != nil {
			t.Fatalf("LoseRun: %v", err)
		}
	}
	lose(first.RunID)
	e.tick()
	second := e.hub.lastStart(t)
	if second.RunID == first.RunID || !second.BranchPushed {
		t.Fatalf("the next run does not take the branch: %+v", second)
	}
	// Another run that did not push, such as a review, says nothing about the push of the first.
	if err := e.run(engine.RunFinished{Error: ptr("broken"), Pushed: new(false)}, second.RunID); err != nil {
		t.Fatalf("RunFinished: %v", err)
	}
	if got := e.confirmedPush(task.Id); got == nil || *got != first.RunID {
		t.Fatalf("confirmed push = %v, want the one of %v", got, first.RunID)
	}

	// A rename leaves no run in between: the new name was never pushed.
	e.exec("UPDATE tasks SET current_run_id = NULL, step_status = 'waiting' WHERE id = $1", task.Id)
	decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"branch": "feat/of-somebody-else"}), http.StatusOK)
	if got := e.confirmedPush(task.Id); got != nil {
		t.Errorf("the confirmed push survived the rename: %v", got)
	}
}

func TestConfirm(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	task, start := e.running(project.Id)
	reports := e.svc.Reports()
	ask := func(runnerID uuid.UUID, taskID uuid.UUID, lease int64, effect string) (bool, string) {
		t.Helper()
		ok, reason, err := reports.Confirm(t.Context(), runnerID, taskID, lease, effect)
		if err != nil {
			t.Fatalf("Confirm: %v", err)
		}
		return ok, reason
	}

	if ok, reason := ask(runner, task.Id, start.Lease, engine.EffectPush); !ok {
		t.Errorf("the run is live and the lease is current: %q", reason)
	}
	if ok, _ := ask(runner, task.Id, start.Lease-1, engine.EffectPush); ok {
		t.Error("an old lease was confirmed")
	}
	if ok, _ := ask(runner, task.Id, start.Lease+1, engine.EffectPush); ok {
		t.Error("a lease from the future was confirmed")
	}
	if ok, _ := ask(uuid.New(), task.Id, start.Lease, engine.EffectPush); ok {
		t.Error("another runner was confirmed")
	}
	if ok, _ := ask(runner, uuid.New(), start.Lease, engine.EffectPush); ok {
		t.Error("an unknown task was confirmed")
	}
	if ok, _ := ask(runner, task.Id, start.Lease, "delete"); ok {
		t.Error("an unknown effect was confirmed")
	}
	if ok, _ := ask(runner, task.Id, start.Lease, engine.EffectMerge); ok {
		t.Error("a merge was confirmed without a check")
	}

	// After the run ended there is nothing left to push.
	e.finishRun(start.RunID, okResult("questions"))
	if ok, _ := ask(runner, task.Id, start.Lease, engine.EffectPush); ok {
		t.Error("a push was confirmed after the run ended")
	}
}
