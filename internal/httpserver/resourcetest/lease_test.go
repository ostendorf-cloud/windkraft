// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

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

func pushIntent(start engine.RunStart) engine.PushIntent {
	return engine.PushIntent{RunID: &start.RunID, Branch: start.Branch, Commit: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
}

func (e *schedEnv) confirmPush(runner uuid.UUID, start engine.RunStart) {
	e.t.Helper()
	ok, reason, err := e.svc.Reports().Confirm(e.t.Context(), runner, start.TaskID, start.Lease, engine.EffectPush, pushIntent(start))
	if err != nil || !ok {
		e.t.Fatalf("Confirm: %v %q %v", ok, reason, err)
	}
}

func TestAConfirmedPushThatDidNotHappenIsForgotten(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	task, start := e.running(project.Id)
	e.confirmPush(runner, start)
	if err := e.run(engine.RunFinished{Error: ptr("push failed"), FailedPushes: []string{pushIntent(start).Commit}, Pushed: new(false)}, start.RunID); err != nil {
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

func TestFailedCorrectionSettlesTheEarlierConfirmation(t *testing.T) {
	t.Parallel()
	for _, verified := range []string{"", "cccccccccccccccccccccccccccccccccccccccc"} {
		t.Run("verified-"+verified, func(t *testing.T) {
			t.Parallel()
			e, project, runner := reportsEnv(t)
			task, start := e.running(project.Id)
			fin := engine.RunFinished{Error: ptr("confirmation timed out"), VerifiedPush: verified, FailedPushes: []string{pushIntent(start).Commit, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}}
			if verified == "" {
				e.exec("UPDATE tasks SET branch_pushed = true WHERE id = $1", task.Id)
			} else {
				fin.PushedCommit = &verified
			}
			e.confirmPush(runner, start)
			if err := e.run(fin, start.RunID); err != nil {
				t.Fatal(err)
			}
			e.tick()
			if next := e.hub.lastStart(t); next.RunID == start.RunID || !next.BranchPushed || next.PendingPushCommit != "" {
				t.Fatalf("next run after a refused correction: %+v", next)
			}
		})
	}
}

func TestLostConfirmationAnswerKeepsTheOwnedBranchUsable(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	task, start := e.running(project.Id)
	e.exec("UPDATE tasks SET branch_pushed = true WHERE id = $1", task.Id)
	e.confirmPush(runner, start)
	if err := e.run(engine.RunFinished{Error: ptr("confirmation timed out"), FailedPushes: []string{pushIntent(start).Commit}}, start.RunID); err != nil {
		t.Fatal(err)
	}
	e.tick()
	if next := e.hub.lastStart(t); next.RunID == start.RunID || !next.BranchPushed || next.PendingPushCommit != "" {
		t.Fatalf("next run after a lost reply: %+v", next)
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
	if second.RunID == first.RunID || second.BranchPushed || second.PendingPushCommit != pushIntent(first).Commit {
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
		ok, reason, err := reports.Confirm(t.Context(), runnerID, taskID, lease, effect, pushIntent(start))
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

func (e *schedEnv) ask(runner, task uuid.UUID, lease int64, effect string) (bool, string) {
	e.t.Helper()
	ok, reason, err := e.svc.Reports().Confirm(e.t.Context(), runner, task, lease, effect, engine.PushIntent{})
	if err != nil {
		e.t.Fatalf("Confirm: %v", err)
	}
	return ok, reason
}

// deferredRunning is a task that was deferred and activated again, so a second
// run is live on the same runner while the frames of the first may still come.
func (e *schedEnv) deferredRunning(project uuid.UUID) (first, second engine.RunStart) {
	e.t.Helper()
	task, first := e.running(project)
	decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/defer", nil), http.StatusOK)
	decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/activate", nil), http.StatusOK)
	e.tick()
	second = e.hub.startOf(e.t, task.Id)
	if second.RunID == first.RunID {
		e.t.Fatal("no second run started")
	}
	return first, second
}

func TestConfirmRefusesAStaleRunOnTheSameRunner(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	first, second := e.deferredRunning(project.Id)

	if ok, _ := e.ask(runner, first.TaskID, first.Lease, engine.EffectPush); ok {
		t.Error("the push of the first run was confirmed")
	}
	if got := e.confirmedPush(first.TaskID); got != nil {
		t.Errorf("a refused push was noted for %v", got)
	}
	e.confirmPush(runner, second)
	if got := e.confirmedPush(second.TaskID); got == nil || *got != second.RunID {
		t.Errorf("confirmed push = %v, want the one of %v", got, second.RunID)
	}
}

func TestConfirmAllowsAMergeOnlyToTheMergeCheck(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	check := func(key, action string) map[string]any {
		return map[string]any{
			"key": key, "name": key, "type": "check", "check": map[string]any{"action": action},
			"outcomes": []map[string]any{{"key": "ok", "to": "next"}, {"key": "failed", "to": "build"}},
		}
	}
	steps := []map[string]any{agentStep("build"), check("ci", "wait_for_ci"), check("merge", "merge_pull_request")}
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "c", "steps": steps}), http.StatusCreated)
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r1", "a", 1, true)
	task := e.started(project.Id)
	e.tick()
	e.finishRun(e.hub.lastStart(t).RunID, `{"outcome":"ok","comment":"Done.","pull_request_url":"https://github.com/example/shop/pull/7"}`)
	e.tick()
	if len(e.hub.checks) != 1 {
		t.Fatalf("checks = %d", len(e.hub.checks))
	}
	ci := e.hub.checks[0]

	if ok, _ := e.ask(runner, task.Id, ci.Lease, engine.EffectMerge); ok {
		t.Error("a merge was confirmed to the check that waits for CI")
	}

	if err := e.checkFinished(ci.CheckID, "ok", "All green."); err != nil {
		t.Fatalf("CheckFinished: %v", err)
	}
	e.tick()
	if len(e.hub.checks) != 2 {
		t.Fatalf("checks = %d", len(e.hub.checks))
	}
	merge := e.hub.checks[1]
	if ok, _ := e.ask(runner, task.Id, ci.Lease, engine.EffectMerge); ok {
		t.Error("a merge was confirmed with the lease of the finished check")
	}
	if ok, reason := e.ask(runner, task.Id, merge.Lease, engine.EffectMerge); !ok {
		t.Errorf("the merge check was refused: %q", reason)
	}
}

func TestConfirmAnswersUnderTheLockOfTheTask(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	task, start := e.running(project.Id)

	ctx := t.Context()
	other, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = other.Rollback(ctx) }()
	if _, err := other.Exec(ctx, "UPDATE tasks SET lease = lease + 1 WHERE id = $1", task.Id); err != nil {
		t.Fatalf("raise the lease: %v", err)
	}

	type answer struct {
		ok  bool
		err error
	}
	done := make(chan answer, 1)
	go func() {
		ok, _, err := e.svc.Reports().Confirm(ctx, runner, task.Id, start.Lease, engine.EffectPush, pushIntent(start))
		done <- answer{ok, err}
	}()
	// Confirm now waits for the lock of the task.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var waiting int
		if err := e.pool.QueryRow(ctx,
			"SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'",
		).Scan(&waiting); err != nil {
			t.Fatalf("count the waiting: %v", err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Confirm does not wait for the task")
		}
	}
	if err := other.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
	got := <-done
	if got.err != nil || got.ok {
		t.Errorf("Confirm = %v, %v, want a refusal", got.ok, got.err)
	}
}

func TestFinishedFrameOfAReplacedRunOnTheSameRunner(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		stopped bool
		detail  string
	}{
		"stopped": {true, ""},
		"ended":   {false, "The task moved on while the run was alive."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, project, _ := reportsEnv(t)
			first, second := e.deferredRunning(project.Id)
			// The first run is still live for the server, as before its finished frame.
			e.exec("UPDATE runs SET state = 'running', ended_at = NULL, failure_detail = NULL WHERE id = $1", first.RunID)
			before := e.getTask(first.TaskID)

			zero := 0
			if err := e.svc.Reports().RunFinished(t.Context(), first.RunID, engine.RunFinished{
				Lease: first.Lease, ExitCode: &zero, Stopped: c.stopped, Pushed: new(true), Result: ptr(okResult("no_questions")),
			}); err != nil {
				t.Fatalf("RunFinished: %v", err)
			}
			var state, detail string
			if err := e.pool.QueryRow(t.Context(), "SELECT state, coalesce(failure_detail, '') FROM runs WHERE id = $1", first.RunID).Scan(&state, &detail); err != nil || state != "stopped" || detail != c.detail {
				t.Errorf("first run = %q %q, %v", state, detail, err)
			}
			if err := e.pool.QueryRow(t.Context(), "SELECT state FROM runs WHERE id = $1", second.RunID).Scan(&state); err != nil || state != "running" {
				t.Errorf("second run = %q, %v", state, err)
			}
			after := e.getTask(first.TaskID)
			if stepOf(after) != stepOf(before) || after.State != before.State || after.CurrentRunId == nil || *after.CurrentRunId != second.RunID {
				t.Errorf("the task moved: before %+v, after %+v", before, after)
			}
			var pushed bool
			if err := e.pool.QueryRow(t.Context(), "SELECT branch_pushed FROM tasks WHERE id = $1", first.TaskID).Scan(&pushed); err != nil || !pushed {
				t.Errorf("branch pushed = %v, %v", pushed, err)
			}
		})
	}
}

func TestPushConfirmationIsBoundToCurrentRunBranchAndCommit(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	task, start := e.running(project.Id)
	e.confirmPush(runner, start)
	for _, mutate := range []func(*engine.PushIntent){
		func(p *engine.PushIntent) { p.RunID = new(uuid.New()) },
		func(p *engine.PushIntent) { p.Branch = "another" },
		func(p *engine.PushIntent) { p.Commit = "0000000000000000000000000000000000000000" },
	} {
		p := pushIntent(start)
		p.Commit = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		mutate(&p)
		ok, reason, err := e.svc.Reports().Confirm(t.Context(), runner, task.Id, start.Lease, engine.EffectPush, p)
		if err != nil || ok || reason == "" {
			t.Fatalf("confirm %+v: %v %q %v", p, ok, reason, err)
		}
	}
	var pending string
	var pushed *string
	if err := e.pool.QueryRow(t.Context(), "SELECT push_confirmed_commit,pushed_commit FROM tasks WHERE id=$1", task.Id).Scan(&pending, &pushed); err != nil || pending != pushIntent(start).Commit || pushed != nil || e.getTask(task.Id).BranchPushed {
		t.Fatalf("pending %s, pushed %v, %v", pending, pushed, err)
	}
	if err := e.run(engine.RunFinished{Error: ptr("interrupted"), Pushed: new(true), VerifiedPush: pending, PushedCommit: &pending}, start.RunID); err != nil {
		t.Fatal(err)
	}
	if e.confirmedPush(task.Id) != nil || !e.getTask(task.Id).BranchPushed {
		t.Fatal("verified push did not settle the confirmation")
	}
}

func TestGenericAndStaleReportsLeaveTheConfirmedCommitUnresolved(t *testing.T) {
	t.Parallel()
	for _, stale := range []bool{false, true} {
		t.Run(fmt.Sprintf("stale=%t", stale), func(t *testing.T) {
			e, project, runner := reportsEnv(t)
			task, start := e.running(project.Id)
			e.confirmPush(runner, start)
			commit := pushIntent(start).Commit
			fin := engine.RunFinished{Error: ptr("interrupted"), Pushed: new(false), PushedCommit: &commit, Lease: start.Lease}
			if stale {
				fin.Lease--
				fin.VerifiedPush = commit
				fin.Pushed = new(true)
			}
			if err := e.svc.Reports().RunFinished(t.Context(), start.RunID, fin); err != nil {
				t.Fatal(err)
			}
			if got := e.confirmedPush(task.Id); got == nil || *got != start.RunID || e.getTask(task.Id).BranchPushed {
				t.Fatal("unresolved push changed")
			}
		})
	}
}
