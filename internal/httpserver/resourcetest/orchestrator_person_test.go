// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// onlyAPerson is a workflow whose approval no authority reaches.
func onlyAPerson(t *testing.T) *walker {
	t.Helper()
	w := newWalker(t, false)
	w.e.exec("UPDATE tasks SET state = 'canceled' WHERE id = $1", w.task)
	approve := personStep("approve", "approval", "approve", "next")
	approve["human"].(map[string]any)["person_only"] = true
	w.workflowOf("concepts", agentStep("write"), approve, agentStep("build"))
	return w
}

func TestOnlyAPersonWinsOverTheAuthority(t *testing.T) {
	t.Parallel()
	w := onlyAPerson(t)
	token := w.e.orchestratorToken()
	w.stopRun(token)
	expectProblem(t, w.move(token, "build"), http.StatusForbidden, gen.SessionRequired)

	decode[gen.Task](t, w.e.do(http.MethodPost, "/tasks/"+w.task.String()+"/retry", nil), http.StatusOK)
	w.agentStep("write", okResult("ok"))
	w.at("approve", "waiting_for_person")
	for _, outcome := range []string{"approve", "reject"} {
		expectProblem(t, w.orchestratorRespond(token, map[string]any{"outcome": outcome, "comment": "No."}), http.StatusForbidden, gen.SessionRequired)
	}
	expectProblem(t, w.e.asToken(token, http.MethodPatch, "/tasks/"+w.task.String(), "why", map[string]any{"description": "Another text."}), http.StatusConflict, gen.InvalidState)
	w.at("approve", "waiting_for_person")
	if got := w.e.newest(); got.Operation != "stopRun" {
		t.Errorf("a refused request wrote an entry: %+v", got)
	}
}

// Another workflow could have no approval, so the orchestrator names none, and a
// task it takes back keeps the one it had.
func TestTheWorkflowOfATask(t *testing.T) {
	t.Parallel()
	w := onlyAPerson(t)
	token := w.e.orchestratorToken()
	flow := w.e.getTask(w.task).WorkflowId
	expectProblem(t, w.e.asToken(token, http.MethodPost, "/tasks", "why",
		map[string]any{"project_id": w.project.Id, "title": "x", "workflow_id": flow}), http.StatusForbidden, gen.Forbidden)

	other := w.e.workflow("own", "build")
	task := decode[gen.Task](t, w.e.do(http.MethodPost, "/tasks",
		map[string]any{"project_id": w.project.Id, "title": "Mine", "state": "backlog", "workflow_id": other.Id}), http.StatusCreated)
	decode[gen.Task](t, w.e.asToken(token, http.MethodPost, "/tasks/"+task.Id.String()+"/cancel", "why", nil), http.StatusOK)
	got := decode[gen.OrchestratorLogEntry](t, w.e.decide(w.e.newest().Id, "take-back", nil), http.StatusOK)
	id, err := uuid.Parse((*got.Result)["new_task_id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if restored := w.e.getTask(id); restored.WorkflowId != other.Id {
		t.Errorf("workflow = %s, want %s", restored.WorkflowId, other.Id)
	}
}
