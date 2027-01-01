// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// withToken sends a request as an API token of the person.
func (e *env) withToken(method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	inner := e.h
	token := uuid.New()
	e.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inner.ServeHTTP(w, r.WithContext(auth.WithAPIToken(r.Context(), auth.APIToken{ID: token, Access: "full"})))
	})
	defer func() { e.h = inner }()
	return e.do(method, path, body)
}

// taskIn creates a task that names a workflow.
func (e *env) taskIn(project, workflow uuid.UUID, title string) gen.Task {
	e.t.Helper()
	return decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks", map[string]any{
		"project_id": project, "workflow_id": workflow, "title": title, "description": "An idea.",
	}), http.StatusCreated)
}

func respondPath(t gen.Task) string { return "/tasks/" + t.Id.String() + "/respond" }

func answer(t gen.Task, outcome string) map[string]any {
	return map[string]any{"request_id": t.PendingRequest.Id, "outcome": outcome, "comment": "A comment."}
}

func TestATaskThatNamesAWorkflow(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	own := e.workflow("own", "write")
	usual := e.workflow("usual", "build")
	other := e.workflow("other", "test")
	project := e.project("shop", usual.Id)

	t.Run("an unknown or deleted workflow is refused", func(t *testing.T) {
		gone := e.workflow("gone", "build")
		if rec := e.do(http.MethodDelete, "/workflows/"+gone.Id.String(), nil); rec.Code != http.StatusNoContent {
			t.Fatalf("delete = %d: %s", rec.Code, rec.Body)
		}
		for _, id := range []uuid.UUID{uuid.New(), gone.Id} {
			p := expectProblem(t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "workflow_id": id, "title": "x"}), http.StatusBadRequest, gen.ValidationFailed)
			expectField(t, p, "workflow_id", gen.UnknownWorkflow)
		}
	})

	named := e.taskIn(project.Id, own.Id, "named")
	plain := e.newTask(project.Id, "plain")
	if named.WorkflowId != own.Id || plain.WorkflowId != usual.Id {
		t.Fatalf("workflows = %s and %s, want %s and %s", named.WorkflowId, plain.WorkflowId, own.Id, usual.Id)
	}

	// The project switches: only the task without a workflow of its own follows.
	decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"workflow_id": other.Id}), http.StatusOK)
	if got := e.getTask(named.Id).WorkflowId; got != own.Id {
		t.Errorf("the named task walks %s after the switch, want %s", got, own.Id)
	}
	if got := e.getTask(plain.Id).WorkflowId; got != other.Id {
		t.Errorf("the plain task walks %s after the switch, want %s", got, other.Id)
	}

	t.Run("it cannot be deleted while such a task is open", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodDelete, "/workflows/"+own.Id.String(), nil), http.StatusConflict, gen.Conflict)
	})

	e.apply(named.Id, engine.Command{Kind: engine.CmdStart})
	t.Run("the board has a column for its step before the first run", func(t *testing.T) {
		board := decode[gen.Board](t, e.do(http.MethodGet, "/projects/"+project.Id.String()+"/board", nil), http.StatusOK)
		i := slices.IndexFunc(board.Columns, func(c gen.BoardColumn) bool { return c.Key == "write" })
		if i < 0 || board.Columns[i].Count != 1 {
			t.Errorf("columns = %+v, want one task in the column write", board.Columns)
		}
	})

	t.Run("the first run pins it to its workflow", func(t *testing.T) {
		e.runnerOf("r1", "personal", 3, true)
		e.tick()
		if n := e.count(`SELECT count(*) FROM tasks t JOIN workflow_revisions r ON r.id = t.workflow_revision_id
			WHERE t.id = $1 AND r.workflow_id = $2`, named.Id, own.Id); n != 1 {
			t.Errorf("the task is not pinned to its workflow")
		}
		if step := e.hub.startOf(t, named.Id).StepKey; step != "write" {
			t.Errorf("started step = %s, want write", step)
		}
	})
}

func TestTheEntryStepIsCheckedAgainstTheNamedWorkflow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	flow, _ := e.taskFlow()
	usual := e.workflow("usual", "build")
	project := e.project("other", usual.Id)
	body := map[string]any{"project_id": project.Id, "title": "x", "entry_step_key": "ready"}
	p := expectProblem(t, e.do(http.MethodPost, "/tasks", body), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "entry_step_key", gen.UnknownStep)
	body["workflow_id"] = flow.Id
	decode[gen.Task](t, e.do(http.MethodPost, "/tasks", body), http.StatusCreated)
}

func TestAPlanApprovalStillAcceptsAToken(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	task := e.started(project.Id)
	e.outcome(task.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "no_questions"})
	task = e.getTask(task.Id)
	if task.DescriptionLocked {
		t.Error("a plan approval locks the description")
	}
	decode[gen.Task](t, e.withToken(http.MethodPost, respondPath(task), answer(task, "approve")), http.StatusOK)
}

func TestATokenCannotMovePastAPersonOnlyStep(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	steps := []map[string]any{
		agentStep("write"),
		{
			"key": "sign", "name": "Sign", "type": "human",
			"human":    map[string]any{"kind": "approval", "person_only": true},
			"outcomes": []map[string]any{{"key": "approve", "to": "next"}, {"key": "reject", "to": "write"}},
		},
		agentStep("ship"),
	}
	flow := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "signed", "steps": steps}), http.StatusCreated)
	project := e.project("shop", flow.Id)
	task := e.started(project.Id)
	e.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: engine.ReasonStopped})
	path := "/tasks/" + task.Id.String() + "/move"

	expectProblem(t, e.withToken(http.MethodPost, path, map[string]any{"step_key": "ship"}), http.StatusForbidden, gen.SessionRequired)
	onto := decode[gen.Task](t, e.withToken(http.MethodPost, path, map[string]any{"step_key": "sign"}), http.StatusOK)
	if stepOf(onto) != "sign" || !onto.DescriptionLocked {
		t.Fatalf("moved = %+v", onto)
	}
	e.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: engine.ReasonStopped})
	t.Run("the lock holds in needs_attention", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"description": "Another."}), http.StatusConflict, gen.InvalidState)
	})
	expectProblem(t, e.withToken(http.MethodPost, path, map[string]any{"step_key": "ship"}), http.StatusForbidden, gen.SessionRequired)
	moved := decode[gen.Task](t, e.do(http.MethodPost, path, map[string]any{"step_key": "ship"}), http.StatusOK)
	if stepOf(moved) != "ship" {
		t.Errorf("a session moved to %s", stepOf(moved))
	}
}

func TestATokenCannotMovePastAPersonOnlyStepListedLast(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	draft, build := agentStep("draft"), agentStep("build")
	draft["outcomes"] = []map[string]any{{"key": "done", "to": "sign"}}
	build["outcomes"] = []map[string]any{{"key": "done", "to": "done"}}
	steps := []map[string]any{draft, build, {
		"key": "sign", "name": "Sign", "type": "human",
		"human":    map[string]any{"kind": "approval", "person_only": true},
		"outcomes": []map[string]any{{"key": "approve", "to": "build"}, {"key": "reject", "to": "draft"}},
	}}
	flow := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "signed", "steps": steps}), http.StatusCreated)
	project := e.project("shop", flow.Id)
	task := e.started(project.Id)
	path := "/tasks/" + task.Id.String() + "/move"
	stop := func() { e.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: engine.ReasonStopped}) }
	toBuild := map[string]any{"step_key": "build"}

	stop()
	expectProblem(t, e.withToken(http.MethodPost, path, toBuild), http.StatusForbidden, gen.SessionRequired)
	e.outcome(task.Id, engine.Command{Kind: engine.CmdMove, StepKey: "sign"})
	stop()
	expectProblem(t, e.withToken(http.MethodPost, path, toBuild), http.StatusForbidden, gen.SessionRequired)
	back := decode[gen.Task](t, e.withToken(http.MethodPost, path, map[string]any{"step_key": "draft"}), http.StatusOK)
	if stepOf(back) != "draft" {
		t.Errorf("a token moved back to %s", stepOf(back))
	}
	stop()
	moved := decode[gen.Task](t, e.do(http.MethodPost, path, toBuild), http.StatusOK)
	if stepOf(moved) != "build" {
		t.Errorf("a session moved to %s", stepOf(moved))
	}
}

func TestATokenCannotMovePastARejectedPersonOnlyStep(t *testing.T) {
	t.Parallel()
	for name, order := range map[string][]string{
		"fix listed before the approval": {"draft", "fix", "sign", "build"},
		"fix listed behind the approval": {"draft", "sign", "fix", "build"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			draft, fix, build := agentStep("draft"), agentStep("fix"), agentStep("build")
			draft["outcomes"] = []map[string]any{{"key": "done", "to": "sign"}}
			fix["outcomes"] = []map[string]any{{"key": "done", "to": "sign"}}
			build["outcomes"] = []map[string]any{{"key": "done", "to": "done"}}
			byKey := map[string]map[string]any{"draft": draft, "fix": fix, "build": build, "sign": {
				"key": "sign", "name": "Sign", "type": "human",
				"human":    map[string]any{"kind": "approval", "person_only": true},
				"outcomes": []map[string]any{{"key": "approve", "to": "build"}, {"key": "reject", "to": "fix"}},
			}}
			steps := make([]map[string]any, len(order))
			for i, key := range order {
				steps[i] = byKey[key]
			}
			flow := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "signed", "steps": steps}), http.StatusCreated)
			project := e.project("shop", flow.Id)
			task := e.started(project.Id)
			e.outcome(task.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "done"})
			task = e.getTask(task.Id)
			rejected := decode[gen.Task](t, e.do(http.MethodPost, respondPath(task), answer(task, "reject")), http.StatusOK)
			if stepOf(rejected) != "fix" {
				t.Fatalf("rejected to %s", stepOf(rejected))
			}
			e.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: engine.ReasonStopped})
			path := "/tasks/" + task.Id.String() + "/move"
			expectProblem(t, e.withToken(http.MethodPost, path, map[string]any{"step_key": "build"}), http.StatusForbidden, gen.SessionRequired)
		})
	}
}

func TestPublicationSettingsAtPersonalCreation(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	const line = `PR settings: {"labels":["docs"],"draft":true}`
	create := func(title, body string) gen.Task {
		return decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "title": title, "description": body}), http.StatusCreated)
	}
	original := create("original", "Publish.\n"+line)
	quoted := create("quoted", "> "+line)
	decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+quoted.Id.String(), map[string]any{"description": line}), http.StatusOK)
	for _, task := range []gen.Task{original, quoted} {
		var captured bool
		err := e.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM task_publications WHERE task_id=$1 AND evidence->'Creator' @> '{"Labels":["docs"],"Draft":true}')`, task.Id).Scan(&captured)
		if err != nil || captured != (task.Id == original.Id) || e.pinned(task.Id) != 0 {
			t.Fatalf("settings for %s before pinning: %t, %v", task.Title, captured, err)
		}
	}
}

func TestOrchestratorCannotSupplyPublicationSettings(t *testing.T) {
	t.Parallel()
	e, project, token := actingEnv(t)
	task := decode[gen.Task](t, e.asToken(token, http.MethodPost, "/tasks", "why", map[string]any{"project_id": project.Id, "title": "Filed", "state": "backlog", "description": `PR settings: {"labels":[],"draft":true}`}), http.StatusCreated)
	var captured bool
	if err := e.pool.QueryRow(t.Context(), "SELECT EXISTS (SELECT 1 FROM task_publications WHERE task_id=$1)", task.Id).Scan(&captured); err != nil || captured {
		t.Fatalf("orchestrator supplied settings = %t, %v", captured, err)
	}
}
