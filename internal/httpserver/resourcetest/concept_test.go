// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// atApproval walks a new concept task to the approval.
func (e *env) atApproval(project, concept uuid.UUID) gen.Task {
	e.t.Helper()
	task := e.taskIn(project, concept, "concept")
	e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
	e.outcome(task.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "no_questions"})
	e.outcome(task.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "written"})
	task = e.getTask(task.Id)
	if stepOf(task) != "concept_approval" || task.PendingRequest == nil {
		e.t.Fatalf("task = %+v, want it to wait at the concept approval", task)
	}
	return task
}

func TestOnlyAPersonApprovesAConcept(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	concept := e.builtins()["Concept"]
	project := e.project("shop", e.workflows()["Default"].Id)

	t.Run("a token neither approves nor rejects", func(t *testing.T) {
		task := e.atApproval(project.Id, concept.Id)
		for _, outcome := range []string{"approve", "reject"} {
			expectProblem(t, e.withToken(http.MethodPost, respondPath(task), answer(task, outcome)), http.StatusForbidden, gen.SessionRequired)
		}
		now := e.getTask(task.Id)
		if stepOf(now) != "concept_approval" || now.PendingRequest == nil || now.PendingRequest.Id != task.PendingRequest.Id {
			t.Errorf("task = %+v, want the request still open", now)
		}
	})

	t.Run("a session approves and the task is done without branch or pull request", func(t *testing.T) {
		task := e.atApproval(project.Id, concept.Id)
		done := decode[gen.Task](t, e.do(http.MethodPost, respondPath(task), answer(task, "approve")), http.StatusOK)
		if done.State != gen.TaskState("done") || done.BranchPushed || done.PullRequestUrl != nil || done.DescriptionLocked {
			t.Errorf("done = %+v", done)
		}
	})

	t.Run("a rejection leads to a new request", func(t *testing.T) {
		task := e.atApproval(project.Id, concept.Id)
		back := decode[gen.Task](t, e.do(http.MethodPost, respondPath(task), answer(task, "reject")), http.StatusOK)
		if stepOf(back) != "concept" || back.DescriptionLocked {
			t.Fatalf("rejected = %+v", back)
		}
		// The helper opens a new session for every run of a step.
		e.exec("UPDATE sessions SET ended = true WHERE task_id = $1", task.Id)
		e.outcome(task.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "written"})
		again := e.getTask(task.Id)
		if again.PendingRequest == nil || again.PendingRequest.Id == task.PendingRequest.Id {
			t.Fatalf("again = %+v, want a new request", again)
		}
		expectProblem(t, e.do(http.MethodPost, respondPath(task), answer(task, "approve")), http.StatusConflict, gen.Conflict)
	})
}

func TestTheDescriptionIsLockedWhileAConceptWaits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	concept := e.builtins()["Concept"]
	project := e.project("shop", e.workflows()["Default"].Id)
	task := e.atApproval(project.Id, concept.Id)
	path := "/tasks/" + task.Id.String()

	locked := func(t *testing.T) {
		t.Helper()
		if !e.getTask(task.Id).DescriptionLocked {
			t.Error("description_locked = false")
		}
		body := map[string]any{"description": "Another text."}
		expectProblem(t, e.do(http.MethodPatch, path, body), http.StatusConflict, gen.InvalidState)
		expectProblem(t, e.withToken(http.MethodPatch, path, body), http.StatusConflict, gen.InvalidState)
		got := decode[gen.Task](t, e.do(http.MethodPatch, path, map[string]any{"description": "An idea.", "title": "A new title"}), http.StatusOK)
		if got.Title != "A new title" || got.Description != "An idea." {
			t.Errorf("task = %+v", got)
		}
	}
	t.Run("while it waits", locked)
	decode[gen.Task](t, e.do(http.MethodPost, path+"/defer", nil), http.StatusOK)
	t.Run("after a defer", locked)

	decode[gen.Task](t, e.do(http.MethodPost, path+"/activate", nil), http.StatusOK)
	task = e.getTask(task.Id)
	decode[gen.Task](t, e.do(http.MethodPost, respondPath(task), answer(task, "reject")), http.StatusOK)
	decode[gen.Task](t, e.do(http.MethodPatch, path, map[string]any{"description": "Another text."}), http.StatusOK)
}
