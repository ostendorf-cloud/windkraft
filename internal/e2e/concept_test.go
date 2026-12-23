// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// respondWithToken answers the open request of a task with an API token and returns the status and the body.
func (w *world) respondWithToken(task gen.Task, secret, outcome string) (int, string) {
	w.t.Helper()
	body := `{"request_id":"` + task.PendingRequest.Id.String() + `","outcome":"` + outcome + `","comment":"From a script."}`
	req, err := http.NewRequestWithContext(w.t.Context(), http.MethodPost, w.base()+"/tasks/"+task.Id.String()+"/respond", strings.NewReader(body))
	if err != nil {
		w.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		w.t.Fatal(err)
	}
	return resp.StatusCode, string(data)
}

func TestAConceptTaskIsDoneOnlyAfterAPersonApprovesIt(t *testing.T) {
	w := newWorld(t, 1)
	w.script(
		agentEntry{Mode: "ok_no_commit", Result: `{"outcome":"no_questions","comment":"Nothing to ask."}`},
		agentEntry{Mode: "ok_no_commit", Result: `{"outcome":"written","comment":"Written.","description":"## Goal\n\nPage the list."}`},
	)
	var concept gen.Workflow
	for _, item := range get[gen.WorkflowList](w, "/workflows").Items {
		if item.Name == workflow.ConceptWorkflowName {
			concept = item
		}
	}
	created := post[gen.Task](w, "/tasks", map[string]any{
		"project_id": w.project.Id, "workflow_id": concept.Id, "title": "Page the list", "description": "An idea.",
	}, http.StatusCreated)

	task := w.waitAt(created.Id, "concept_approval", "waiting_for_person")
	if !task.DescriptionLocked || task.Description != "## Goal\n\nPage the list." || task.PendingRequest == nil {
		t.Fatalf("task = %+v", task)
	}
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "script", nil)
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	if status, body := w.respondWithToken(task, secret, "approve"); status != http.StatusForbidden || !strings.Contains(body, string(gen.SessionRequired)) {
		t.Fatalf("approval with a token = %d: %s", status, body)
	}

	post[gen.Task](w, "/tasks/"+task.Id.String()+"/respond", map[string]any{"request_id": task.PendingRequest.Id, "outcome": "approve"}, http.StatusOK)
	done := w.waitState(task.Id, "done")
	if done.BranchPushed || done.PullRequestUrl != nil || len(w.remoteBranches()) != 0 {
		t.Errorf("done = %+v, branches = %v", done, w.remoteBranches())
	}
	if w.starts() != 2 {
		t.Errorf("the agent started %d times, want 2", w.starts())
	}
}
