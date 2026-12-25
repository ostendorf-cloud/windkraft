// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// taskFlow creates a workflow with an agent step that can ask questions, an
// answers step, an approval, a queue and an agent step.
func (e *env) taskFlow() (gen.Workflow, gen.Project) {
	e.t.Helper()
	steps := []map[string]any{
		{
			"key": "research", "name": "Research", "type": "agent",
			"agent":    map[string]any{"instruction": "Plan it."},
			"outcomes": []map[string]any{{"key": "questions", "to": "answers"}, {"key": "no_questions", "to": "approve"}},
		},
		{
			"key": "answers", "name": "Answers", "type": "human",
			"human":    map[string]any{"kind": "answers", "skip_without_questions": true},
			"outcomes": []map[string]any{{"key": "answered", "to": "next"}},
		},
		{
			"key": "approve", "name": "Approve", "type": "human",
			"human":    map[string]any{"kind": "approval", "instruction": "Read it."},
			"outcomes": []map[string]any{{"key": "approve", "to": "next"}, {"key": "reject", "to": "research"}},
		},
		{"key": "ready", "name": "Ready", "type": "queue", "outcomes": []map[string]any{{"key": "go", "to": "next"}}},
		{
			"key": "build", "name": "Build", "type": "agent",
			"agent":    map[string]any{"instruction": "Plan it."},
			"outcomes": []map[string]any{{"key": "built", "to": "next"}},
		},
	}
	w := decode[gen.Workflow](e.t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "flow", "steps": steps}), http.StatusCreated)
	return w, e.project("shop", w.Id)
}

func (e *env) newTask(project uuid.UUID, title string) gen.Task {
	e.t.Helper()
	return decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project, "title": title}), http.StatusCreated)
}

func (e *env) apply(id uuid.UUID, c engine.Command) {
	e.t.Helper()
	if _, err := e.svc.Apply(e.t.Context(), id, c); err != nil {
		e.t.Fatalf("apply %s: %v", c.Kind, err)
	}
}

func (e *env) getTask(id uuid.UUID) gen.Task {
	e.t.Helper()
	return decode[gen.Task](e.t, e.do(http.MethodGet, "/tasks/"+id.String(), nil), http.StatusOK)
}

// started returns a task of the person that the scheduler started.
func (e *env) started(project uuid.UUID) gen.Task {
	e.t.Helper()
	task := e.newTask(project, "task")
	e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
	return e.getTask(task.Id)
}

func stepOf(t gen.Task) string {
	if t.StepKey == nil {
		return ""
	}
	return *t.StepKey
}

func TestCreateTask(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()

	created := decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{
		"project_id": project.Id, "title": "Add paging", "description": "Please.", "priority": "high",
	}), http.StatusCreated)
	if created.State != gen.TaskState("new") || created.Priority != gen.PriorityHigh || created.Description != "Please." ||
		created.CreatedBy != gen.TaskCreator("user") || created.Number < 1 || len(created.Actions) != 2 {
		t.Errorf("created = %+v", created)
	}
	var by *uuid.UUID
	if err := e.pool.QueryRow(t.Context(), "SELECT created_by_user_id FROM tasks WHERE id = $1", created.Id).Scan(&by); err != nil || by == nil || *by != e.user.ID {
		t.Errorf("created_by_user_id = %v, %v", by, err)
	}

	second := e.newTask(project.Id, "Second")
	if second.Number != created.Number+1 {
		t.Errorf("numbers = %d, %d", created.Number, second.Number)
	}

	parked := decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "title": "Later", "state": "backlog"}), http.StatusCreated)
	if parked.State != gen.TaskState("backlog") || !slices.Equal(parked.Actions, []gen.TaskAction{gen.Activate, gen.Cancel, gen.Hold}) {
		t.Errorf("parked = %+v", parked)
	}

	entry := decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "title": "At the queue", "entry_step_key": "ready"}), http.StatusCreated)
	if entry.EntryStepKey == nil || *entry.EntryStepKey != "ready" {
		t.Errorf("entry = %+v", entry)
	}
}

func TestTaskAskLevel(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w, project := e.taskFlow()
	owner := decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"default_ask_level": "owner_decisions"}), http.StatusOK)

	t.Run("a task takes the default of its project", func(t *testing.T) {
		if got := e.newTask(project.Id, "Takes the default"); got.AskLevel != gen.OwnerDecisions {
			t.Errorf("ask_level = %q", got.AskLevel)
		}
	})
	t.Run("a given level wins", func(t *testing.T) {
		got := decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": owner.Id, "title": "Own level", "ask_level": "everything"}), http.StatusCreated)
		if got.AskLevel != gen.Everything {
			t.Errorf("ask_level = %q", got.AskLevel)
		}
	})
	t.Run("a task of a project at everything", func(t *testing.T) {
		p := e.project("plain", w.Id)
		if got := e.newTask(p.Id, "Plain"); got.AskLevel != gen.Everything {
			t.Errorf("ask_level = %q", got.AskLevel)
		}
	})
	t.Run("an unknown level is refused", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": owner.Id, "title": "x", "ask_level": "sometimes"}), http.StatusBadRequest, gen.ValidationFailed)
	})
	t.Run("a change of the project default leaves the task as it was", func(t *testing.T) {
		task := e.newTask(project.Id, "Stays")
		e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"default_ask_level": "everything"})
		if got := e.getTask(task.Id); got.AskLevel != gen.OwnerDecisions {
			t.Errorf("ask_level = %q", got.AskLevel)
		}
	})
	t.Run("an update changes the level", func(t *testing.T) {
		task := e.newTask(project.Id, "Changes")
		updated := decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"ask_level": "owner_decisions"}), http.StatusOK)
		if updated.AskLevel != gen.OwnerDecisions || updated.Title != "Changes" {
			t.Errorf("updated = %+v", updated)
		}
		back := decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"title": "Renamed"}), http.StatusOK)
		if back.AskLevel != gen.OwnerDecisions {
			t.Errorf("a patch without the level changed it: %+v", back)
		}
		expectProblem(t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"ask_level": "never"}), http.StatusBadRequest, gen.ValidationFailed)
	})
}

func TestCreateTaskErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w, project := e.taskFlow()
	archived := e.project("old", w.Id)
	decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+archived.Id.String(), map[string]any{"archived": true}), http.StatusOK)

	post := func(body map[string]any) gen.Problem {
		t.Helper()
		return expectProblem(t, e.do(http.MethodPost, "/tasks", body), http.StatusBadRequest, gen.ValidationFailed)
	}
	t.Run("unknown project", func(t *testing.T) {
		expectField(t, post(map[string]any{"project_id": uuid.New(), "title": "x"}), "project_id", gen.UnknownProject)
	})
	t.Run("archived project", func(t *testing.T) {
		expectField(t, post(map[string]any{"project_id": archived.Id, "title": "x"}), "project_id", gen.ArchivedProject)
	})
	t.Run("entry step must be a queue step", func(t *testing.T) {
		expectField(t, post(map[string]any{"project_id": project.Id, "title": "x", "entry_step_key": "build"}), "entry_step_key", gen.NotAQueueStep)
	})
	t.Run("unknown entry step", func(t *testing.T) {
		expectField(t, post(map[string]any{"project_id": project.Id, "title": "x", "entry_step_key": "nowhere"}), "entry_step_key", gen.UnknownStep)
	})
	t.Run("missing title", func(t *testing.T) {
		expectField(t, post(map[string]any{"project_id": project.Id}), "title", gen.Required)
	})
	t.Run("a state a person cannot ask for", func(t *testing.T) {
		expectField(t, post(map[string]any{"project_id": project.Id, "title": "x", "state": "done"}), "state", gen.InvalidFormat)
	})
}

func TestListAndGetTasks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w, project := e.taskFlow()
	other := e.project("other", w.Id)
	var ids []uuid.UUID
	for i := range 5 {
		task := e.newTask(project.Id, "t"+string(rune('a'+i)))
		ids = append(ids, task.Id)
	}
	e.newTask(other.Id, "elsewhere")
	e.do(http.MethodPost, "/tasks/"+ids[0].String()+"/cancel", nil)
	decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+ids[1].String(), map[string]any{"priority": "urgent"}), http.StatusOK)

	t.Run("newest first across pages", func(t *testing.T) {
		var seen []uuid.UUID
		cursor := ""
		for range 10 {
			target := "/tasks?limit=2&project_id=" + project.Id.String()
			if cursor != "" {
				target += "&cursor=" + cursor
			}
			list := decode[gen.TaskList](t, e.do(http.MethodGet, target, nil), http.StatusOK)
			for _, it := range list.Items {
				seen = append(seen, it.Id)
			}
			if list.NextCursor == nil {
				break
			}
			cursor = *list.NextCursor
		}
		slices.Reverse(ids)
		if !slices.Equal(seen, ids) {
			t.Errorf("order = %v, want %v", seen, ids)
		}
	})
	t.Run("filters combine", func(t *testing.T) {
		count := func(query string) int {
			return len(decode[gen.TaskList](t, e.do(http.MethodGet, "/tasks?"+query, nil), http.StatusOK).Items)
		}
		if n := count("project_id=" + project.Id.String() + "&state=canceled"); n != 1 {
			t.Errorf("canceled = %d", n)
		}
		if n := count("project_id=" + project.Id.String() + "&state=new,canceled"); n != 5 {
			t.Errorf("new or canceled = %d", n)
		}
		if n := count("project_id=" + project.Id.String() + "&priority=urgent"); n != 1 {
			t.Errorf("urgent = %d", n)
		}
		if n := count("state=active"); n != 0 {
			t.Errorf("active = %d", n)
		}
		if n := count("state=new"); n != 5 {
			t.Errorf("new = %d", n)
		}
	})
	t.Run("a bad filter", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodGet, "/tasks?state=bogus", nil), http.StatusBadRequest, gen.ValidationFailed)
		expectProblem(t, e.do(http.MethodGet, "/tasks?cursor=nope", nil), http.StatusBadRequest, gen.ValidationFailed)
	})
	t.Run("get and not found", func(t *testing.T) {
		got := e.getTask(ids[2])
		if got.Id != ids[2] {
			t.Errorf("get = %+v", got)
		}
		expectProblem(t, e.do(http.MethodGet, "/tasks/"+uuid.NewString(), nil), http.StatusNotFound, gen.NotFound)
	})
}

func TestUpdateTask(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	task := e.newTask(project.Id, "Old")

	updated := decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"title": "New", "description": "Text"}), http.StatusOK)
	if updated.Title != "New" || updated.Description != "Text" || updated.Priority != gen.PriorityNormal {
		t.Errorf("updated = %+v", updated)
	}
	expectProblem(t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"title": ""}), http.StatusBadRequest, gen.ValidationFailed)
	expectProblem(t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"state": "done"}), http.StatusBadRequest, gen.ValidationFailed)
	expectProblem(t, e.do(http.MethodPatch, "/tasks/"+uuid.NewString(), map[string]any{"title": "x"}), http.StatusNotFound, gen.NotFound)

	e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/cancel", nil)
	expectProblem(t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"title": "late"}), http.StatusConflict, gen.InvalidState)
}

func TestActionsOnTasks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()

	t.Run("defer, activate and cancel", func(t *testing.T) {
		task := e.newTask(project.Id, "a")
		deferred := decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/defer", nil), http.StatusOK)
		if deferred.State != gen.TaskState("backlog") {
			t.Fatalf("deferred = %+v", deferred)
		}
		back := decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/activate", nil), http.StatusOK)
		if back.State != gen.TaskState("new") {
			t.Errorf("activated = %+v", back)
		}
		canceled := decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/cancel", nil), http.StatusOK)
		if canceled.State != gen.TaskState("canceled") || !slices.Equal(canceled.Actions, []gen.TaskAction{gen.Reopen}) {
			t.Errorf("canceled = %+v", canceled)
		}
	})
	t.Run("an action in another state is invalid_state", func(t *testing.T) {
		task := e.newTask(project.Id, "b")
		for _, action := range []string{"activate", "retry"} {
			expectProblem(t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/"+action, nil), http.StatusConflict, gen.InvalidState)
		}
		expectProblem(t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/rebind", map[string]any{}), http.StatusConflict, gen.InvalidState)
		expectProblem(t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/move", map[string]any{"step_key": "build"}), http.StatusConflict, gen.InvalidState)
		e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/cancel", nil)
		for _, action := range []string{"defer", "cancel"} {
			expectProblem(t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/"+action, nil), http.StatusConflict, gen.InvalidState)
		}
	})
	t.Run("not found", func(t *testing.T) {
		for _, action := range []string{"defer", "activate", "retry", "cancel"} {
			expectProblem(t, e.do(http.MethodPost, "/tasks/"+uuid.NewString()+"/"+action, nil), http.StatusNotFound, gen.NotFound)
		}
	})
	t.Run("retry, move and rebind from needs_attention", func(t *testing.T) {
		task := e.started(project.Id)
		if stepOf(task) != "research" || task.State != gen.TaskState("active") {
			t.Fatalf("started = %+v", task)
		}
		reason := "run_failed"
		e.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: reason, Detail: "boom"})
		got := e.getTask(task.Id)
		if got.State != gen.TaskState("needs_attention") || got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReason(reason) ||
			got.AttentionDetail == nil || *got.AttentionDetail != "boom" {
			t.Fatalf("needs attention = %+v", got)
		}

		retried := decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/retry", nil), http.StatusOK)
		if retried.State != gen.TaskState("active") || stepOf(retried) != "research" || retried.AttentionReason != nil {
			t.Errorf("retried = %+v", retried)
		}

		e.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: "stopped"})
		moved := decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/move", map[string]any{"step_key": "build"}), http.StatusOK)
		if stepOf(moved) != "build" || moved.State != gen.TaskState("active") {
			t.Errorf("moved = %+v", moved)
		}
		expectProblem(t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/move", map[string]any{"step_key": "build"}), http.StatusConflict, gen.InvalidState)

		e.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: "stopped"})
		bad := expectProblem(t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/move", map[string]any{"step_key": "nowhere"}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, bad, "step_key", gen.UnknownStep)

		runner := e.runner("r1")
		rebound := decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/rebind", map[string]any{"runner_id": runner}), http.StatusOK)
		if rebound.RunnerId == nil || *rebound.RunnerId != runner || rebound.State != gen.TaskState("active") {
			t.Errorf("rebound = %+v", rebound)
		}
	})
	t.Run("rebind to a runner the project does not allow", func(t *testing.T) {
		task := e.started(project.Id)
		e.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: "stopped"})
		allowed, stranger := e.runner("allowed"), e.runner("stranger")
		decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"runner_ids": []uuid.UUID{allowed}}), http.StatusOK)
		p := expectProblem(t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/rebind", map[string]any{"runner_id": stranger}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "runner_id", gen.UnknownRunner)
		p = expectProblem(t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/rebind", map[string]any{"runner_id": uuid.New()}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "runner_id", gen.UnknownRunner)
		decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/rebind", map[string]any{"runner_id": allowed}), http.StatusOK)
	})
}

func TestRespondToTask(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	// research -> questions -> answers
	task := e.started(project.Id)
	e.outcome(task.Id, engine.Command{
		Kind: engine.CmdOutcome, Outcome: "questions", Comment: "I have questions",
		Questions: []gen.Question{{Id: "q1", Title: "Paging", Body: "Which?", Recommended: sp("cursor")}, {Id: "q2", Title: "Limit", Body: "How many?"}},
	})
	waiting := e.getTask(task.Id)
	pending := waiting.PendingRequest
	if waiting.State != gen.TaskState("active") || stepOf(waiting) != "answers" || pending == nil || pending.Kind != gen.Answers ||
		pending.Questions == nil || len(*pending.Questions) != 2 || (*pending.Questions)[0].Recommended == nil ||
		!slices.Equal(waiting.Actions, []gen.TaskAction{gen.Respond, gen.Defer, gen.Cancel, gen.Hold}) {
		t.Fatalf("waiting = %+v", waiting)
	}
	path := "/tasks/" + task.Id.String() + "/respond"

	t.Run("a wrong request ID is a conflict", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodPost, path, map[string]any{"request_id": uuid.New(), "outcome": "answered", "answers": []map[string]any{{"question_id": "q1", "answer": "a"}, {"question_id": "q2", "answer": "b"}}}), http.StatusConflict, gen.Conflict)
	})
	t.Run("every question needs an answer", func(t *testing.T) {
		p := expectProblem(t, e.do(http.MethodPost, path, map[string]any{"request_id": pending.Id, "outcome": "answered", "answers": []map[string]any{{"question_id": "q1", "answer": "a"}}}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "answers", gen.Required)
	})
	t.Run("an unknown question", func(t *testing.T) {
		p := expectProblem(t, e.do(http.MethodPost, path, map[string]any{"request_id": pending.Id, "outcome": "answered", "answers": []map[string]any{{"question_id": "zz", "answer": "a"}}}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "answers[0].question_id", gen.InvalidFormat)
	})
	t.Run("an outcome the request does not have", func(t *testing.T) {
		p := expectProblem(t, e.do(http.MethodPost, path, map[string]any{"request_id": pending.Id, "outcome": "approve"}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "outcome", gen.InvalidFormat)
	})
	t.Run("the answers become a comment and the task moves on", func(t *testing.T) {
		moved := decode[gen.Task](t, e.do(http.MethodPost, path, map[string]any{
			"request_id": pending.Id, "outcome": "answered", "comment": "Thanks.",
			"answers": []map[string]any{{"question_id": "q1", "answer": "cursor"}, {"question_id": "q2", "answer": "50"}},
		}), http.StatusOK)
		if stepOf(moved) != "approve" || moved.PendingRequest == nil || moved.PendingRequest.Kind != gen.Approval || moved.PendingRequest.Id == pending.Id {
			t.Fatalf("moved = %+v", moved)
		}
		list := decode[gen.CommentList](t, e.do(http.MethodGet, "/tasks/"+task.Id.String()+"/comments", nil), http.StatusOK)
		var response *gen.Comment
		for i := range list.Items {
			if list.Items[i].Kind == gen.CommentKind("response") {
				response = &list.Items[i]
			}
		}
		if response == nil || response.User == nil || response.User.GithubLogin != "tester" || response.Outcome == nil || *response.Outcome != "answered" ||
			response.Body != "Thanks.\n\n**Paging**\nWhich?\n\nAnswer: cursor\n\n**Limit**\nHow many?\n\nAnswer: 50" {
			t.Errorf("response comment = %+v", response)
		}
	})
	t.Run("a reject needs a comment", func(t *testing.T) {
		now := e.getTask(task.Id)
		p := expectProblem(t, e.do(http.MethodPost, path, map[string]any{"request_id": now.PendingRequest.Id, "outcome": "reject"}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "comment", gen.Required)
		back := decode[gen.Task](t, e.do(http.MethodPost, path, map[string]any{"request_id": now.PendingRequest.Id, "outcome": "reject", "comment": "Not good."}), http.StatusOK)
		if stepOf(back) != "research" || back.PendingRequest != nil {
			t.Errorf("rejected = %+v", back)
		}
	})
	t.Run("a task that waits on no person", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodPost, path, map[string]any{"request_id": uuid.New(), "outcome": "approve"}), http.StatusConflict, gen.InvalidState)
	})
}

func sp(s string) *string { return &s }

func TestRespondToChoiceQuestions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	task := e.started(project.Id)
	single, multiple := gen.Single, gen.Multiple
	options := []gen.QuestionOption{{Label: "Cursor", Description: sp("Opaque tokens")}, {Label: "Offset"}, {Label: "Page"}}
	e.outcome(task.Id, engine.Command{
		Kind: engine.CmdOutcome, Outcome: "questions", Comment: "I have questions",
		Questions: []gen.Question{
			{Id: "q1", Title: "Paging", Body: "Which?", Kind: &single, Options: &options, RecommendedOptions: &[]string{"Cursor"}, Recommended: sp("Stable under inserts.")},
			{Id: "q2", Title: "Formats", Body: "Which?", Kind: &multiple, Options: &options},
			{Id: "q3", Title: "Limit", Body: "How many?"},
		},
	})
	pending := e.getTask(task.Id).PendingRequest
	if pending == nil || pending.Questions == nil || len(*pending.Questions) != 3 {
		t.Fatalf("pending = %+v", pending)
	}
	got := *pending.Questions
	if got[0].Kind == nil || *got[0].Kind != gen.Single || got[0].Options == nil || len(*got[0].Options) != 3 || (*got[0].Options)[0].Description == nil ||
		got[0].RecommendedOptions == nil || !slices.Equal(*got[0].RecommendedOptions, []string{"Cursor"}) || got[0].Recommended == nil {
		t.Errorf("single question = %+v", got[0])
	}
	if got[1].Kind == nil || *got[1].Kind != gen.Multiple || got[1].RecommendedOptions != nil {
		t.Errorf("multiple question = %+v", got[1])
	}
	if got[2].Kind != nil || got[2].Options != nil || got[2].RecommendedOptions != nil {
		t.Errorf("text question = %+v", got[2])
	}
	path := "/tasks/" + task.Id.String() + "/respond"
	respond := func(answers ...map[string]any) *httptest.ResponseRecorder {
		return e.do(http.MethodPost, path, map[string]any{"request_id": pending.Id, "outcome": "answered", "answers": answers})
	}
	text := map[string]any{"question_id": "q3", "answer": "50"}
	one := map[string]any{"question_id": "q1", "selected": []string{"Cursor"}}
	many := map[string]any{"question_id": "q2", "selected": []string{"Offset", "Page"}}

	for _, tt := range []struct {
		name  string
		first map[string]any
		field string
		code  gen.FieldErrorCode
	}{
		{"single without a choice", map[string]any{"question_id": "q1", "answer": "only a note"}, "answers[0].selected", gen.Required},
		{"single with two choices", map[string]any{"question_id": "q1", "selected": []string{"Cursor", "Page"}}, "answers[0].selected", gen.InvalidFormat},
		{"single with an unknown label", map[string]any{"question_id": "q1", "selected": []string{"Keyset"}}, "answers[0].selected", gen.InvalidFormat},
		{"multiple without a choice", map[string]any{"question_id": "q2", "selected": []string{}}, "answers[0].selected", gen.Required},
		{"multiple with a label twice", map[string]any{"question_id": "q2", "selected": []string{"Page", "Page"}}, "answers[0].selected", gen.NotUnique},
		{"multiple with an unknown label", map[string]any{"question_id": "q2", "selected": []string{"Page", "Keyset"}}, "answers[0].selected", gen.InvalidFormat},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := expectProblem(t, respond(tt.first, many, text), http.StatusBadRequest, gen.ValidationFailed)
			expectField(t, p, tt.field, tt.code)
		})
	}
	t.Run("a text question needs an answer and takes no choice", func(t *testing.T) {
		p := expectProblem(t, respond(one, many, map[string]any{"question_id": "q3", "selected": []string{"Cursor"}}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "answers[2].answer", gen.TooShort)
		p = expectProblem(t, respond(one, many, map[string]any{"question_id": "q3", "answer": "50", "selected": []string{"Cursor"}}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "answers[2].selected", gen.InvalidFormat)
	})
	t.Run("the chosen labels become the comment", func(t *testing.T) {
		one["answer"] = "Because of the feed."
		moved := decode[gen.Task](t, respond(one, many, text), http.StatusOK)
		if stepOf(moved) != "approve" {
			t.Fatalf("moved = %+v", moved)
		}
		list := decode[gen.CommentList](t, e.do(http.MethodGet, "/tasks/"+task.Id.String()+"/comments", nil), http.StatusOK)
		want := "**Paging**\nWhich?\n\nAnswer: Cursor\nNote: Because of the feed.\n\n**Formats**\nWhich?\n\nAnswer:\n- Offset\n- Page\n\n**Limit**\nHow many?\n\nAnswer: 50"
		for _, c := range list.Items {
			if c.Kind == gen.CommentKind("response") && c.Body == want {
				return
			}
		}
		t.Errorf("no response comment %q in %+v", want, list.Items)
	})
}

// A multiple choice takes "none", said with the field or with a note alone.
func TestRespondWithNoneSelected(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	one := map[string]any{"question_id": "q1", "selected": []string{"Cursor"}}
	text := map[string]any{"question_id": "q3", "answer": "50"}
	for _, tt := range []struct {
		name string
		many map[string]any
		want string
	}{
		{"the field", map[string]any{"question_id": "q2", "none_selected": true}, "Answer: none selected"},
		{"a note alone", map[string]any{"question_id": "q2", "selected": []string{}, "answer": "None of them"}, "Answer: none selected\nNote: None of them"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			task, pending := e.askThree(project.Id)
			path := "/tasks/" + task.Id.String() + "/respond"
			respond := func(answers ...map[string]any) *httptest.ResponseRecorder {
				return e.do(http.MethodPost, path, map[string]any{"request_id": pending.Id, "outcome": "answered", "answers": answers})
			}
			for _, refused := range []struct {
				answers []map[string]any
				field   string
			}{
				{[]map[string]any{one, {"question_id": "q2", "none_selected": true, "selected": []string{"Page"}}, text}, "answers[1].none_selected"},
				{[]map[string]any{{"question_id": "q1", "none_selected": true}, tt.many, text}, "answers[0].none_selected"},
				{[]map[string]any{one, tt.many, {"question_id": "q3", "answer": "50", "none_selected": true}}, "answers[2].none_selected"},
				{[]map[string]any{one, {"question_id": "q2", "decide_yourself": true, "none_selected": true}, text}, "answers[1].none_selected"},
			} {
				p := expectProblem(t, respond(refused.answers...), http.StatusBadRequest, gen.ValidationFailed)
				expectField(t, p, refused.field, gen.InvalidFormat)
			}
			moved := decode[gen.Task](t, respond(one, tt.many, text), http.StatusOK)
			if stepOf(moved) != "approve" {
				t.Fatalf("moved = %+v", moved)
			}
			list := decode[gen.CommentList](t, e.do(http.MethodGet, "/tasks/"+task.Id.String()+"/comments", nil), http.StatusOK)
			want := "**Formats**\nWhich?\n\n" + tt.want + "\n\n**Limit**"
			for _, c := range list.Items {
				if c.Kind == gen.CommentKind("response") && strings.Contains(c.Body, want) {
					return
				}
			}
			t.Errorf("no response comment with %q in %+v", want, list.Items)
		})
	}
}

// askThree makes the task wait on one question of each kind.
func (e *env) askThree(project uuid.UUID) (gen.Task, *gen.HumanRequest) {
	e.t.Helper()
	task := e.started(project)
	single, multiple := gen.Single, gen.Multiple
	options := []gen.QuestionOption{{Label: "Cursor"}, {Label: "Offset"}, {Label: "Page"}}
	e.outcome(task.Id, engine.Command{
		Kind: engine.CmdOutcome, Outcome: "questions", Comment: "I have questions",
		Questions: []gen.Question{
			{Id: "q1", Title: "Paging", Body: "Which?", Kind: &single, Options: &options, RecommendedOptions: &[]string{"Cursor"}, Recommended: sp("Stable under inserts.")},
			{Id: "q2", Title: "Formats", Body: "Which?", Kind: &multiple, Options: &options},
			{Id: "q3", Title: "Limit", Body: "How many?", Recommended: sp("50")},
		},
	})
	return task, e.getTask(task.Id).PendingRequest
}

func TestRespondWithDecideYourself(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	task, pending := e.askThree(project.Id)
	path := "/tasks/" + task.Id.String() + "/respond"
	respond := func(extra map[string]any, answers ...map[string]any) *httptest.ResponseRecorder {
		body := map[string]any{"request_id": pending.Id, "outcome": "answered", "answers": answers}
		maps.Copy(body, extra)
		return e.do(http.MethodPost, path, body)
	}
	yes := func(id string) map[string]any { return map[string]any{"question_id": id, "decide_yourself": true} }
	text := map[string]any{"question_id": "q3", "answer": "50"}

	for _, tt := range []struct {
		name   string
		answer map[string]any
		field  string
	}{
		{"text with an answer", map[string]any{"question_id": "q3", "decide_yourself": true, "answer": "50"}, "answers[2].answer"},
		{"single with a choice", map[string]any{"question_id": "q1", "decide_yourself": true, "selected": []string{"Cursor"}}, "answers[0].selected"},
		{"multiple with a choice", map[string]any{"question_id": "q2", "decide_yourself": true, "selected": []string{"Page"}}, "answers[1].selected"},
		{"single with a note", map[string]any{"question_id": "q1", "decide_yourself": true, "answer": "note"}, "answers[0].answer"},
	} {
		t.Run("a mix is refused: "+tt.name, func(t *testing.T) {
			answers := map[string]map[string]any{"q1": yes("q1"), "q2": yes("q2"), "q3": yes("q3")}
			answers[tt.answer["question_id"].(string)] = tt.answer
			p := expectProblem(t, respond(nil, answers["q1"], answers["q2"], answers["q3"]), http.StatusBadRequest, gen.ValidationFailed)
			expectField(t, p, tt.field, gen.InvalidFormat)
		})
	}
	t.Run("a missing answer is still required", func(t *testing.T) {
		p := expectProblem(t, respond(nil, yes("q1"), text), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "answers", gen.Required)
		p = expectProblem(t, respond(map[string]any{"decide_all_open": false}, yes("q1"), text), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "answers", gen.Required)
	})
	t.Run("decide_all_open does not excuse a wrong answer", func(t *testing.T) {
		p := expectProblem(t, respond(map[string]any{"decide_all_open": true}, map[string]any{"question_id": "q1", "selected": []string{"Keyset"}}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "answers[0].selected", gen.InvalidFormat)
	})
	t.Run("one by flag, one by choice and the rest by decide_all_open", func(t *testing.T) {
		moved := decode[gen.Task](t, respond(map[string]any{"decide_all_open": true}, yes("q1"), map[string]any{"question_id": "q2", "selected": []string{"Offset"}}), http.StatusOK)
		if stepOf(moved) != "approve" {
			t.Fatalf("moved = %+v", moved)
		}
		list := decode[gen.CommentList](t, e.do(http.MethodGet, "/tasks/"+task.Id.String()+"/comments", nil), http.StatusOK)
		want := "**Paging**\nWhich?\n\nAnswer: The person left this decision to you.\nRecommendation: Cursor (Stable under inserts.)" +
			"\n\n**Formats**\nWhich?\n\nAnswer:\n- Offset" +
			"\n\n**Limit**\nHow many?\n\nAnswer: The person left this decision to you.\nRecommendation: 50"
		for _, c := range list.Items {
			if c.Kind == gen.CommentKind("response") && c.Body == want {
				return
			}
		}
		t.Errorf("no response comment %q in %+v", want, list.Items)
	})
}

func TestRespondWithDecideAllOpenAlone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	task, pending := e.askThree(project.Id)
	moved := decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/respond",
		map[string]any{"request_id": pending.Id, "outcome": "answered", "decide_all_open": true}), http.StatusOK)
	if stepOf(moved) != "approve" {
		t.Fatalf("moved = %+v", moved)
	}
	list := decode[gen.CommentList](t, e.do(http.MethodGet, "/tasks/"+task.Id.String()+"/comments", nil), http.StatusOK)
	n := 0
	for _, c := range list.Items {
		if c.Kind == gen.CommentKind("response") {
			n = strings.Count(c.Body, "The person left this decision to you.")
		}
	}
	if n != 3 {
		t.Errorf("%d questions were left to the agent, want 3: %+v", n, list.Items)
	}
}

func TestAnswersStepIsSkippedWithoutQuestions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()

	task := e.started(project.Id)
	e.outcome(task.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "questions", Comment: "none after all"})
	got := e.getTask(task.Id)
	if stepOf(got) != "approve" || got.PendingRequest == nil || got.PendingRequest.Kind != gen.Approval {
		t.Errorf("task = %+v", got)
	}
}

func TestDeferAndActivateKeepTheRequestOpenForThePerson(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()

	task := e.started(project.Id)
	e.outcome(task.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "no_questions"})
	waiting := e.getTask(task.Id)
	if waiting.PendingRequest == nil {
		t.Fatalf("task = %+v", waiting)
	}
	deferred := decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/defer", nil), http.StatusOK)
	if deferred.State != gen.TaskState("backlog") || deferred.PendingRequest != nil {
		t.Errorf("deferred = %+v", deferred)
	}
	back := decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/activate", nil), http.StatusOK)
	if back.State != gen.TaskState("active") || back.PendingRequest == nil || back.PendingRequest.Kind != gen.Approval || stepOf(back) != "approve" {
		t.Errorf("activated = %+v", back)
	}
}

// outcome ends the step of a task with an outcome. An agent step that only
// waits gets a run first, like the scheduler would start one: a result belongs
// to its run.
func (e *env) outcome(id uuid.UUID, c engine.Command) {
	e.t.Helper()
	task := e.getTask(id)
	if task.StepStatus != nil && *task.StepStatus == gen.StepStatus("waiting") {
		var runner uuid.UUID
		if err := e.pool.QueryRow(e.t.Context(), "SELECT id FROM runners ORDER BY id LIMIT 1").Scan(&runner); err != nil {
			runner = e.runner("run-" + id.String()[:8])
		}
		var session, run uuid.UUID
		if err := e.pool.QueryRow(e.t.Context(),
			`INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model)
			 VALUES ($1, $2, 'step', $3, 'claude-sonnet', 'claude', 'sonnet') RETURNING id`,
			id, stepOf(task), runner).Scan(&session); err != nil {
			e.t.Fatalf("insert session: %v", err)
		}
		if err := e.pool.QueryRow(e.t.Context(), `INSERT INTO runs (session_id, attempt, state) VALUES ($1, 1, 'running') RETURNING id`, session).Scan(&run); err != nil {
			e.t.Fatalf("insert run: %v", err)
		}
		e.apply(id, engine.Command{Kind: engine.CmdRunStarting, RunID: &run, RunnerID: &runner})
		c.RunID = &run
	} else if task.CurrentRunId != nil {
		c.RunID = task.CurrentRunId
	}
	e.apply(id, c)
}

func TestTaskAnswersNameTheWebAddress(t *testing.T) {
	t.Parallel()
	for name, appURL := range map[string]string{"with an app address": "https://app.example.com/app", "without one": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnvOptions(t, nil, nil, nil, func(o *engine.Options) { o.AppURL = appURL })
			_, p := e.taskFlow()
			var id uuid.UUID
			check := func(call string, rec *httptest.ResponseRecorder, status int) {
				t.Helper()
				got := decode[map[string]any](t, rec, status)
				if raw, ok := got["id"].(string); ok {
					id = uuid.MustParse(raw)
				}
				value, ok := got["web_url"]
				switch {
				case appURL == "" && ok:
					t.Errorf("%s: web_url = %v, want no key", call, value)
				case appURL != "" && value != appURL+"/tasks/"+id.String():
					t.Errorf("%s: web_url = %v", call, value)
				}
			}
			check("create", e.do(http.MethodPost, "/tasks", map[string]any{"project_id": p.Id, "title": "Link"}), http.StatusCreated)
			check("get", e.do(http.MethodGet, "/tasks/"+id.String(), nil), http.StatusOK)
			check("update", e.do(http.MethodPatch, "/tasks/"+id.String(), map[string]any{"title": "Linked"}), http.StatusOK)
			check("cancel", e.do(http.MethodPost, "/tasks/"+id.String()+"/cancel", nil), http.StatusOK)
			check("reopen", e.do(http.MethodPost, "/tasks/"+id.String()+"/reopen", nil), http.StatusOK)
		})
	}
}
