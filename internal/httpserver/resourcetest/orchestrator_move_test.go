// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// stopRun stops the run of the current step with the token and reports, as the
// runner does, that it stopped. The task then needs attention, and can be moved.
func (w *walker) stopRun(token string) {
	w.t.Helper()
	w.settle()
	id := w.e.hub.lastStart(w.t).RunID
	decode[gen.Run](w.t, w.e.asToken(token, http.MethodPost, "/runs/"+id.String()+"/stop", "why", nil), http.StatusOK)
	if err := w.e.run(engine.RunFinished{Stopped: true}, id); err != nil {
		w.t.Fatalf("RunFinished: %v", err)
	}
}

func (w *walker) move(token, step string) *httptest.ResponseRecorder {
	w.t.Helper()
	return w.e.asToken(token, http.MethodPost, "/tasks/"+w.task.String()+"/move", "why", map[string]any{"step_key": step})
}

func (w *walker) workflowOf(name string, steps ...map[string]any) {
	w.t.Helper()
	flow := decode[gen.Workflow](w.t, w.e.do(http.MethodPost, "/workflows", map[string]any{"name": name, "steps": steps}), http.StatusCreated)
	w.project = w.e.project(name, flow.Id)
	w.task = w.e.newTask(w.project.Id, "Add cursor pagination").Id
}

func personStep(key, kind, outcome string) map[string]any {
	outcomes := []map[string]any{{"key": outcome, "to": "next"}}
	if kind == "approval" {
		outcomes = append(outcomes, map[string]any{"key": "reject", "to": "canceled"})
	}
	return map[string]any{
		"key": key, "name": key, "type": "human", "human": map[string]any{"kind": kind, "instruction": "Look at it."}, "outcomes": outcomes,
	}
}

// A move is a run action. It never does what a person decides under another key,
// whatever that key is set to.
func TestAMoveDoesNotGetPastAPerson(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		setup func(t *testing.T) (*walker, string)
		to    string
	}{
		{name: "plan", to: "implement", setup: func(t *testing.T) (*walker, string) {
			w := newWalker(t, false)
			token := w.e.orchestratorToken()
			w.e.authorityOf(gen.KeyPlan, gen.AuthorityNever)
			return w, token
		}},
		{name: "confirm_action", to: "build", setup: func(t *testing.T) (*walker, string) {
			w := newWalker(t, false)
			w.e.exec("UPDATE tasks SET state = 'canceled' WHERE id = $1", w.task)
			// The agent step comes first: a run that can be stopped.
			first := agentStep("prepare")
			w.workflowOf("deploy", first, personStep("deploy", "action", "done"), agentStep("build"))
			return w, w.e.orchestratorToken()
		}},
		{name: "triage", to: "research", setup: func(t *testing.T) (*walker, string) {
			w := newWalker(t, true)
			token := w.e.orchestratorToken()
			w.e.authorityOf(gen.KeyTriage, gen.AuthorityNever)
			return w, token
		}},
		{name: "answers", to: "build", setup: func(t *testing.T) (*walker, string) {
			w := newWalker(t, false)
			w.e.exec("UPDATE tasks SET state = 'canceled' WHERE id = $1", w.task)
			w.workflowOf("ask", agentStep("prepare"), personStep("answers", "answers", "answered"), agentStep("build"))
			token := w.e.orchestratorToken()
			w.e.authorityOf(gen.KeyAnswers, gen.AuthorityNever)
			return w, token
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w, token := c.setup(t)
			w.stopRun(token)
			starts := len(w.e.hub.starts)
			expectProblem(t, w.move(token, c.to), http.StatusForbidden, gen.Forbidden)
			w.settle()
			if got := w.e.getTask(w.task); got.State != gen.TaskState("needs_attention") || len(w.e.hub.starts) != starts {
				t.Errorf("the task went on: %s on %s", got.State, stepOf(got))
			}
			if got := w.e.newest(); got.Operation != "stopRun" {
				t.Errorf("the refused move wrote an entry: %+v", got)
			}
		})
	}
}

func TestAMoveWithoutAPersonInBetween(t *testing.T) {
	t.Parallel()
	w := newWalker(t, false)
	token := w.e.orchestratorToken()
	w.stopRun(token)

	// Research to plan, with no question to answer.
	decode[gen.Task](t, w.move(token, "plan"), http.StatusOK)
	w.agentStep("plan", `{"outcome":"planned","branch":"feat/cursor","comment":"Plan ready.","description":"## Plan"}`)
	w.respond(map[string]any{"outcome": "approve"})
	w.settle()
	w.at("implement", "running")

	// Back to the plan. The older approval does not count for the way forward.
	w.stopRun(token)
	decode[gen.Task](t, w.move(token, "plan"), http.StatusOK)
	w.stopRun(token)
	expectProblem(t, w.move(token, "implement"), http.StatusForbidden, gen.Forbidden)
}

// A task a person started behind the approval needs one once it is back before it.
func TestAMoveOfATaskWithAnEntryStep(t *testing.T) {
	t.Parallel()
	w := newWalker(t, false)
	w.e.exec("UPDATE tasks SET state = 'canceled' WHERE id = $1", w.task)
	queue := map[string]any{"key": "ready", "name": "ready", "type": "queue", "outcomes": []map[string]any{{"key": "ready", "to": "next"}}}
	flow := decode[gen.Workflow](t, w.e.do(http.MethodPost, "/workflows", map[string]any{"name": "entry", "steps": []map[string]any{
		agentStep("plan"), personStep("plan_approval", "approval", "approve"), queue, agentStep("build"),
	}}), http.StatusCreated)
	w.project = w.e.project("entry", flow.Id)
	w.task = decode[gen.Task](t, w.e.do(http.MethodPost, "/tasks", map[string]any{
		"project_id": w.project.Id, "title": "Planned elsewhere", "entry_step_key": "ready",
	}), http.StatusCreated).Id
	token := w.e.orchestratorToken()
	w.e.authorityOf(gen.KeyPlan, gen.AuthorityNever)

	w.settle()
	w.at("build", "running")
	id := w.e.hub.lastStart(t).RunID
	if err := w.e.svc.StopRunByUser(t.Context(), id); err != nil {
		t.Fatalf("StopRunByUser: %v", err)
	}
	if err := w.e.run(engine.RunFinished{Stopped: true}, id); err != nil {
		t.Fatalf("RunFinished: %v", err)
	}
	decode[gen.Task](t, w.e.do(http.MethodPost, "/tasks/"+w.task.String()+"/move", map[string]any{"step_key": "plan"}), http.StatusOK)

	w.stopRun(token)
	expectProblem(t, w.move(token, "build"), http.StatusForbidden, gen.Forbidden)
}

// A proposal to move is checked again when a person accepts it.
func TestAProposedMoveIsCheckedOnAccept(t *testing.T) {
	t.Parallel()
	w := toPlanApproval(t)
	token := w.e.orchestratorToken()
	w.respond(map[string]any{"outcome": "approve"})
	w.stopRun(token)
	w.e.authorityOf(gen.KeyRuns, gen.AuthorityAsk)
	entry := decode[gen.OrchestratorLogEntry](t, w.move(token, "review"), http.StatusAccepted)

	// A person moves the task back before the plan was approved.
	path := "/tasks/" + w.task.String()
	decode[gen.Task](t, w.e.do(http.MethodPost, path+"/move", map[string]any{"step_key": "research"}), http.StatusOK)
	w.settle()
	id := w.e.hub.lastStart(t).RunID
	if err := w.e.svc.StopRunByUser(t.Context(), id); err != nil {
		t.Fatalf("StopRunByUser: %v", err)
	}
	if err := w.e.run(engine.RunFinished{Stopped: true}, id); err != nil {
		t.Fatalf("RunFinished: %v", err)
	}
	expectProblem(t, w.e.decide(entry.Id, "accept", nil), http.StatusConflict, gen.InvalidState)
	if got := w.e.newest(); got.State != gen.EntryProposed {
		t.Errorf("state = %s", got.State)
	}
}

// A person is named with their login in the brief of the run after a move or a
// Retry. The orchestrator is named too, with what it wrote about it.
func TestTheBriefNamesAMoveOfTheOrchestrator(t *testing.T) {
	t.Parallel()
	w := newWalker(t, false)
	token := w.e.orchestratorToken()
	w.stopRun(token)
	decode[gen.Comment](t, w.e.asToken(token, http.MethodPost, "/tasks/"+w.task.String()+"/comments", "why",
		map[string]any{"body": "Look at the cursor first."}), http.StatusCreated)
	decode[gen.Task](t, w.move(token, "plan"), http.StatusOK)
	w.settle()

	brief := w.e.hub.lastStart(t).Brief
	for _, want := range []string{"The orchestrator moved the task to the step", "Comments of the orchestrator since", "Look at the cursor first."} {
		if !strings.Contains(brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, brief)
		}
	}
}
