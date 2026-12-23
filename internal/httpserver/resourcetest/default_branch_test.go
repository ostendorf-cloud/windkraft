// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// holdFlow is a workflow with a triage and a plan approval, an agent step and a merge.
func (e *schedEnv) holdFlow() gen.Workflow {
	e.t.Helper()
	human := func(key string, skip bool) map[string]any {
		return map[string]any{
			"key": key, "name": key, "type": "human", "human": map[string]any{"kind": "approval"}, "skip_for_user_tasks": skip,
			"outcomes": []map[string]any{{"key": "approve", "to": "next"}, {"key": "reject", "to": "canceled"}},
		}
	}
	steps := []map[string]any{
		human("triage", true), agentStep("build"), human("approval", false),
		{
			"key": "merge", "name": "Merge", "type": "check",
			"check":    map[string]any{"action": "merge_pull_request", "timeout_seconds": 600},
			"outcomes": []map[string]any{{"key": "ok", "to": "next"}, {"key": "failed", "to": "build"}},
		},
	}
	return decode[gen.Workflow](e.t, e.do(http.MethodPost, "/workflows", map[string]any{"name": uuid.NewString(), "steps": steps}), http.StatusCreated)
}

// toMerge brings a started task to its merge step.
func (e *schedEnv) toMerge(task uuid.UUID) {
	e.t.Helper()
	e.tick()
	e.finishRun(e.hub.lastStart(e.t).RunID, `{"outcome":"ok","comment":"Done.","pull_request_url":"https://github.com/example/shop/pull/7"}`)
	e.approve(task)
}

func (e *schedEnv) approve(task uuid.UUID) {
	e.t.Helper()
	decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks/"+task.String()+"/respond", map[string]any{"outcome": "approve", "request_id": e.getTask(task).PendingRequest.Id}), http.StatusOK)
}

func (e *schedEnv) look(p gen.Project, head string, conclusion string) {
	e.t.Helper()
	runs := []engine.BranchCheckRun{{Name: "test", Status: "completed", Conclusion: conclusion, URL: "https://github.com/example/shop/runs/1"}}
	if err := e.svc.DefaultBranchSeen(e.t.Context(), p.Id, engine.BranchLook{RepositoryURL: p.RepositoryUrl, Branch: p.DefaultBranch, HeadSHA: head, Runs: runs}); err != nil {
		e.t.Fatalf("DefaultBranchSeen: %v", err)
	}
}

func (e *schedEnv) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), query, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *schedEnv) mergeChecks(task uuid.UUID, state string) int {
	e.t.Helper()
	return e.count(`SELECT count(*) FROM checks WHERE task_id = $1 AND state = $2`, task, state)
}

func (e *schedEnv) repairTaskID(p gen.Project) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(e.t.Context(), `SELECT repair_task_id FROM default_branch_checks WHERE project_id = $1`, p.Id).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func TestRedDefaultBranchHoldsTheMerges(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.holdFlow().Id)
	runner := e.runnerOf("r1", "a", 3, true)

	first := e.started(project.Id)
	e.toMerge(first.Id)
	e.tick()
	if e.mergeChecks(first.Id, "pending") != 1 || len(e.hub.checks) != 1 {
		t.Fatalf("no merge check: %d sent", len(e.hub.checks))
	}

	e.look(project, "aaaaaaa", "failure")
	e.look(project, "aaaaaaa", "failure")
	if e.mergeChecks(first.Id, "canceled") != 1 || e.mergeChecks(first.Id, "pending") != 0 || len(e.hub.cancels) != 1 {
		t.Fatalf("the running merge check is not canceled: %v", e.hub.cancels)
	}
	if n := e.count(`SELECT count(*) FROM tasks WHERE created_by = 'system'`); n != 1 {
		t.Fatalf("repair tasks = %d, want 1", n)
	}
	if n := e.count(`SELECT count(*) FROM notifications WHERE reason = 'default_branch_red'`); n != 1 {
		t.Errorf("notifications = %d, want 1", n)
	}
	repair := e.getTask(e.repairTaskID(project))
	if repair.Priority != "urgent" || repair.CreatedBy != "system" || repair.Title != "Repair the default branch main: test is red" ||
		!strings.Contains(repair.Description, "`aaaaaaa`") || !strings.Contains(repair.Description, "<https://github.com/example/shop/runs/1>") {
		t.Errorf("repair task = %+v", repair)
	}

	// A task that reaches its merge step during the hold gets no check, also
	// after the timeout of the step.
	second := e.started(project.Id)
	e.toMerge(second.Id)
	e.tick()
	e.clock.Advance(time.Hour)
	e.tick()
	if got := e.mergeChecks(second.Id, "pending"); got != 0 {
		t.Fatalf("a held task has %d pending checks", got)
	}
	for _, c := range e.hub.checks[1:] {
		if c.TaskID != repair.Id {
			t.Fatalf("a held merge check was sent: %+v", c)
		}
	}
	for _, task := range []uuid.UUID{first.Id, second.Id} {
		got := e.getTask(task)
		if _, status := e.state(task); status != "checking" || got.MergeHeldSince == nil {
			t.Errorf("held task: %s, held since %v", status, got.MergeHeldSince)
		}
	}
	// A runner that connects again gets no held check.
	again, err := e.svc.Reports().RunnerConnected(t.Context(), runner, engine.Hello{})
	if err != nil || len(again.ResendChecks) != 0 {
		t.Errorf("resent = %+v, %v", again.ResendChecks, err)
	}

	// Green: each held merge gets a fresh check.
	e.look(project, "bbbbbbb", "success")
	e.tick()
	for _, task := range []uuid.UUID{first.Id, second.Id} {
		if e.mergeChecks(task, "pending") != 1 || e.getTask(task).MergeHeldSince != nil {
			t.Errorf("task %s: no fresh check after green", task)
		}
	}
}

func TestRepairTaskMergesDuringTheHold(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.holdFlow().Id)
	e.runnerOf("r1", "a", 3, true)
	e.look(project, "aaaaaaa", "failure")
	id := e.repairTaskID(project)

	e.tick()
	// It skips the triage and stops at the plan approval.
	if got := e.getTask(id); got.StepKey == nil || *got.StepKey != "build" {
		t.Fatalf("repair task = %+v", got)
	}
	e.tick()
	e.finishRun(e.hub.lastStart(t).RunID, `{"outcome":"ok","comment":"Done.","pull_request_url":"https://github.com/example/shop/pull/8"}`)
	if got := e.getTask(id); *got.StepKey != "approval" {
		t.Fatalf("step = %s, want approval", *got.StepKey)
	}
	e.approve(id)
	e.tick()
	if e.mergeChecks(id, "pending") != 1 || e.getTask(id).MergeHeldSince != nil {
		t.Fatal("the repair task is held")
	}
	if !slices.ContainsFunc(e.hub.checks, func(c engine.CheckStart) bool { return c.TaskID == id }) {
		t.Fatal("the merge check of the repair task was not sent")
	}
}

func TestRepairTaskIsSharedAndFiledAgain(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	flow := e.holdFlow()
	shop := e.project("shop", flow.Id)
	other := decode[gen.Project](t, e.do(http.MethodPost, "/projects", map[string]any{
		"name": "shop-docs", "repository_url": "git@github.com:Example/Shop.git", "workflow_id": flow.Id, "private": true,
	}), http.StatusCreated)
	repairs := func() int { return e.count(`SELECT count(*) FROM tasks WHERE created_by = 'system'`) }

	e.look(shop, "aaaaaaa", "failure")
	e.look(other, "aaaaaaa", "failure")
	if repairs() != 1 || e.repairTaskID(shop) != e.repairTaskID(other) {
		t.Fatalf("repair tasks = %d", repairs())
	}

	// A canceled repair task does not come back for the same commit.
	first := e.repairTaskID(shop)
	e.apply(first, engine.Command{Kind: engine.CmdCancel, UserID: &e.user.ID})
	e.look(shop, "aaaaaaa", "failure")
	if repairs() != 1 {
		t.Fatalf("repair tasks = %d after the same commit", repairs())
	}
	// A repair that did not help is followed by a new one, shared again.
	e.look(shop, "bbbbbbb", "failure")
	e.look(other, "bbbbbbb", "failure")
	if repairs() != 2 || e.repairTaskID(shop) == first || e.repairTaskID(shop) != e.repairTaskID(other) {
		t.Fatalf("repair tasks = %d", repairs())
	}
	if n := e.count(`SELECT count(*) FROM notifications WHERE reason = 'default_branch_red'`); n != 3 {
		t.Errorf("notifications = %d, want one for each hold and one for the new task", n)
	}
}

func TestOneOpenRepairTaskAfterTheStateIsForgotten(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.holdFlow().Id)
	repairs := func() int { return e.count(`SELECT count(*) FROM tasks WHERE created_by = 'system'`) }
	patch := func(branch string) gen.Project {
		return decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"default_branch": branch}), http.StatusOK)
	}
	e.look(project, "aaaaaaa", "failure")
	first := e.repairTaskID(project)

	// Another default branch and back.
	patch("develop")
	project = patch("main")
	e.look(project, "bbbbbbb", "failure")
	if repairs() != 1 || e.repairTaskID(project) != first {
		t.Fatalf("repair tasks = %d after the branch changed and back", repairs())
	}
	// A start without the App.
	if err := e.svc.ForgetDefaultBranches(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.look(project, "ccccccc", "failure")
	if repairs() != 1 || e.repairTaskID(project) != first {
		t.Fatalf("repair tasks = %d after the state was forgotten", repairs())
	}
	// The task filed for main is not taken for another branch.
	project = patch("develop")
	e.look(project, "ddddddd", "failure")
	if repairs() != 2 || e.repairTaskID(project) == first {
		t.Fatalf("repair tasks = %d, want one of its own for develop", repairs())
	}
}

func TestLiftedHoldFilesNoFurtherRepairTask(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.holdFlow().Id)
	e.look(project, "aaaaaaa", "failure")
	decode[gen.Project](t, e.do(http.MethodPost, "/projects/"+project.Id.String()+"/lift-merge-hold", nil), http.StatusOK)
	e.apply(e.repairTaskID(project), engine.Command{Kind: engine.CmdCancel, UserID: &e.user.ID})
	for _, head := range []string{"bbbbbbb", "ccccccc", "ddddddd"} {
		e.look(project, head, "failure")
	}
	if n := e.count(`SELECT count(*) FROM tasks WHERE created_by = 'system'`); n != 1 {
		t.Errorf("repair tasks = %d, want 1", n)
	}
	if n := e.count(`SELECT count(*) FROM notifications WHERE reason = 'default_branch_red'`); n != 1 {
		t.Errorf("notifications = %d, want 1", n)
	}
}

func TestLiftMergeHold(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.holdFlow().Id)
	e.runnerOf("r1", "a", 3, true)
	lift := "/projects/" + project.Id.String() + "/lift-merge-hold"
	expectProblem(t, e.do(http.MethodPost, lift, nil), http.StatusConflict, gen.InvalidState)

	task := e.started(project.Id)
	e.toMerge(task.Id)
	e.look(project, "aaaaaaa", "failure")
	e.tick()
	if e.mergeChecks(task.Id, "pending") != 0 {
		t.Fatal("not held")
	}

	got := decode[gen.Project](t, e.do(http.MethodPost, lift, nil), http.StatusOK)
	d := got.DefaultBranchChecks
	if d == nil || d.State != "red" || d.MergeHold == nil || d.MergeHold.LiftedAt == nil || d.MergeHold.RepairTaskNumber == nil ||
		len(d.RedChecks) != 1 || d.RedChecks[0].Name != "test" {
		t.Fatalf("checks = %+v", d)
	}
	expectProblem(t, e.do(http.MethodPost, lift, nil), http.StatusConflict, gen.InvalidState)
	e.tick()
	if e.mergeChecks(task.Id, "pending") != 1 {
		t.Fatal("no check after the lift")
	}
	// The same red check does not hold again.
	e.look(project, "bbbbbbb", "failure")
	if e.mergeChecks(task.Id, "pending") != 1 {
		t.Fatal("held again by the same check")
	}
	expectProblem(t, e.do(http.MethodPost, "/projects/"+uuid.NewString()+"/lift-merge-hold", nil), http.StatusNotFound, gen.NotFound)

	// A new default branch forgets the hold.
	changed := decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"default_branch": "develop"}), http.StatusOK)
	if changed.DefaultBranchChecks != nil {
		t.Errorf("checks = %+v", changed.DefaultBranchChecks)
	}
}

func TestProjectWithoutALookHasNoDefaultBranchChecks(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.holdFlow().Id)
	e.runnerOf("r1", "a", 1, true)
	task := e.started(project.Id)
	e.toMerge(task.Id)
	e.tick()
	got := decode[gen.Project](t, e.do(http.MethodGet, "/projects/"+project.Id.String(), nil), http.StatusOK)
	if got.DefaultBranchChecks != nil || e.mergeChecks(task.Id, "pending") != 1 || e.getTask(task.Id).MergeHeldSince != nil {
		t.Errorf("without a look merges run as before: %+v", got.DefaultBranchChecks)
	}
	if err := e.svc.ForgetDefaultBranches(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestLiftWakesNothingWithoutAHold(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.holdFlow().Id)
	e.look(project, "aaaaaaa", "success")
	expectProblem(t, e.do(http.MethodPost, "/projects/"+project.Id.String()+"/lift-merge-hold", nil), http.StatusConflict, gen.InvalidState)
}
