// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// walker drives a task through the default workflow. It uses only the
// handlers, the fake hub and the reports of the engine.
type walker struct {
	t       *testing.T
	e       *schedEnv
	task    uuid.UUID
	project gen.Project
}

func newWalker(t *testing.T, createdByAgent bool) *walker {
	t.Helper()
	return walkerOn(t, newSchedEnv(t), createdByAgent)
}

// walkerOn is newWalker on an environment the test has made.
func walkerOn(t *testing.T, e *schedEnv, createdByAgent bool) *walker {
	t.Helper()
	if err := workflow.Install(t.Context(), e.pool, nopLogger(), "dev"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	list := decode[gen.WorkflowList](t, e.do(http.MethodGet, "/workflows", nil), http.StatusOK)
	var defaultID uuid.UUID
	for _, w := range list.Items {
		if w.Name == workflow.DefaultWorkflowName {
			defaultID = w.Id
		}
	}
	if defaultID == uuid.Nil {
		t.Fatal("no default workflow")
	}
	project := e.project("shop", defaultID)
	e.runnerOf("r1", "personal", 2, true)
	task := e.newTask(project.Id, "Add cursor pagination")
	if createdByAgent {
		e.exec("UPDATE tasks SET created_by = 'agent', created_by_user_id = NULL WHERE id = $1", task.Id)
	}
	return &walker{t: t, e: e, task: task.Id, project: project}
}

// settle lets the scheduler place the task: it ticks until nothing changes.
func (w *walker) settle() {
	w.t.Helper()
	for range 4 {
		w.e.tick()
	}
}

// at checks where the task stands.
func (w *walker) at(step, status string) gen.Task {
	w.t.Helper()
	got := w.e.getTask(w.task)
	gotStatus := ""
	if got.StepStatus != nil {
		gotStatus = string(*got.StepStatus)
	}
	if stepOf(got) != step || gotStatus != status || got.State != gen.TaskState("active") {
		w.t.Fatalf("the task is %s on %q (%s), want active on %q (%s)", got.State, stepOf(got), gotStatus, step, status)
	}
	return got
}

// agentStep waits for the run of a step, checks the brief and ends the run
// with the result.
func (w *walker) agentStep(step, result string) {
	w.t.Helper()
	w.settle()
	start := w.e.hub.lastStart(w.t)
	if start.StepKey != step || start.TaskID != w.task {
		w.t.Fatalf("the last run is of step %q, want %q", start.StepKey, step)
	}
	w.at(step, "running")
	for _, want := range []string{"# Task ", "$WINDKRAFT_RESULT_FILE", "`blocked`", "Add cursor pagination"} {
		if !contains2(start.Brief, want) {
			w.t.Errorf("the brief of %s lacks %q", step, want)
		}
	}
	w.e.finishWith(start.RunID, result, &start.Push)
}

func contains2(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func (w *walker) respond(body map[string]any) {
	w.t.Helper()
	task := w.e.getTask(w.task)
	if task.PendingRequest == nil {
		w.t.Fatalf("the task waits on no request: %+v", task)
	}
	body["request_id"] = task.PendingRequest.Id
	decode[gen.Task](w.t, w.e.do(http.MethodPost, "/tasks/"+w.task.String()+"/respond", body), http.StatusOK)
}

func (w *walker) check(step, action, outcome string) {
	w.t.Helper()
	w.settle()
	w.at(step, "checking")
	hub := w.e.hub
	hub.mu.Lock()
	last := hub.checks[len(hub.checks)-1]
	hub.mu.Unlock()
	if last.Action != action || last.TaskID != w.task {
		w.t.Fatalf("the last check = %+v, want %s", last, action)
	}
	if err := w.e.checkFinished(last.CheckID, outcome, "All green."); err != nil {
		w.t.Fatalf("CheckFinished: %v", err)
	}
}

// fromResearch walks the steps every task shares, from research to done.
func (w *walker) fromResearch() {
	w.t.Helper()
	w.agentStep("research", `{"outcome":"questions","comment":"One question.","questions":[{"id":"q1","title":"Paging","body":"Which kind?","recommended":"cursor"}]}`)
	task := w.at("answers", "waiting_for_person")
	if task.PendingRequest == nil || task.PendingRequest.Questions == nil || len(*task.PendingRequest.Questions) != 1 {
		w.t.Fatalf("the answers step has no questions: %+v", task.PendingRequest)
	}
	w.respond(map[string]any{"outcome": "answered", "answers": []map[string]any{{"question_id": "q1", "answer": "cursor"}}})

	w.agentStep("plan", `{"outcome":"planned","branch":"feat/cursor","comment":"Plan ready.","description":"## Plan\n\n1. Add the cursor."}`)
	if got := w.at("plan_approval", "waiting_for_person"); got.Description != "## Plan\n\n1. Add the cursor." {
		w.t.Errorf("the plan did not replace the description: %q", got.Description)
	}
	// A reject sends the task back to the plan, and the brief of the next run holds the reason.
	w.respond(map[string]any{"outcome": "reject", "comment": "Use the id as the cursor."})
	w.agentStep("plan", `{"outcome":"planned","branch":"feat/cursor","comment":"New plan.","description":"## Plan 2"}`)
	if start := w.e.hub.lastStart(w.t); !start.Resume || !contains2(start.Brief, "Use the id as the cursor.") {
		w.t.Errorf("the second plan run resumes=%v and its brief lacks the reason", start.Resume)
	}
	w.at("plan_approval", "waiting_for_person")
	w.respond(map[string]any{"outcome": "approve"})

	// The queue releases the task when a slot is free, then it implements.
	w.settle()
	w.agentStep("implement", okResult("implemented"))
	w.agentStep("review", `{"outcome":"changes_requested","comment":"Fix the cursor.","return_reason":"finding"}`)
	w.agentStep("implement", okResult("implemented"))
	w.agentStep("review", okResult("approved"))
	w.agentStep("security", okResult("approved"))
	w.agentStep("open_pr", `{"outcome":"opened","comment":"Opened.","pull_request_url":"https://github.com/example/shop/pull/12"}`)
	if got := w.e.getTask(w.task); got.PullRequestUrl == nil || *got.PullRequestUrl != "https://github.com/example/shop/pull/12" {
		w.t.Errorf("pull request = %v", got.PullRequestUrl)
	}
	w.check("ci", "wait_for_ci", "ok")
	w.check("merge", "merge_pull_request", "ok")

	done := w.e.getTask(w.task)
	if done.State != gen.TaskState("done") || len(done.Actions) != 0 {
		w.t.Fatalf("the task is %s, want done", done.State)
	}
	var alive int
	if err := w.e.pool.QueryRow(w.t.Context(), "SELECT count(*) FROM sessions WHERE task_id = $1 AND NOT ended", w.task).Scan(&alive); err != nil || alive != 0 {
		w.t.Errorf("%d sessions still alive, %v", alive, err)
	}
	w.e.hub.mu.Lock()
	cleanups := len(w.e.hub.cleanups)
	w.e.hub.mu.Unlock()
	if cleanups == 0 {
		w.t.Error("the runner was not asked to remove the workspace")
	}
	// One session per task and step: the implement step ran twice in one session.
	var sessions int
	if err := w.e.pool.QueryRow(w.t.Context(), "SELECT count(*) FROM sessions WHERE task_id = $1 AND step_key = 'implement'", w.task).Scan(&sessions); err != nil || sessions != 1 {
		w.t.Errorf("implement sessions = %d, %v", sessions, err)
	}
}

func TestWalkOfADefaultWorkflowForATaskOfAPerson(t *testing.T) {
	t.Parallel()
	w := newWalker(t, false)

	// A task of a person never enters the triage steps.
	w.settle()
	w.fromResearch()

	for _, c := range w.e.hub.starts {
		if c.StepKey == "triage" {
			t.Fatal("a task of a person entered the triage step")
		}
	}
}

func TestWalkOfADefaultWorkflowForATaskOfAnAgent(t *testing.T) {
	t.Parallel()
	w := newWalker(t, true)

	w.agentStep("triage", `{"outcome":"judged","comment":"A real need.","new_tasks":[{"title":"ignored"}]}`)
	task := w.at("triage_approval", "waiting_for_person")
	if task.PendingRequest == nil || task.PendingRequest.Kind != gen.Approval {
		t.Fatalf("pending = %+v", task.PendingRequest)
	}
	inbox := decode[gen.InboxList](t, w.e.do(http.MethodGet, "/inbox", nil), http.StatusOK)
	if inbox.Total != 1 || inbox.Items[0].Reason != gen.InboxReasonHumanStep {
		t.Errorf("inbox = %+v", inbox)
	}
	w.respond(map[string]any{"outcome": "approve"})
	w.fromResearch()
}

func TestAgentTaskRejectedInTriageIsCanceled(t *testing.T) {
	t.Parallel()
	w := newWalker(t, true)

	w.agentStep("triage", okResult("judged"))
	w.at("triage_approval", "waiting_for_person")
	w.respond(map[string]any{"outcome": "reject", "comment": "Not needed."})
	got := w.e.getTask(w.task)
	if got.State != gen.TaskState("canceled") {
		t.Fatalf("task = %+v", got)
	}
	if len(w.e.hub.cleanups) == 0 {
		t.Error("no cleanup after the cancel")
	}
}

func TestBlockedAgentNeedsAttentionAndCanRetry(t *testing.T) {
	t.Parallel()
	w := newWalker(t, false)

	w.settle()
	w.agentStep("research", `{"outcome":"blocked","comment":"The repository is empty."}`)
	got := w.e.getTask(w.task)
	if got.State != gen.TaskState("needs_attention") || got.AttentionDetail == nil || *got.AttentionDetail != "The repository is empty." {
		t.Fatalf("task = %+v", got)
	}
	inbox := decode[gen.InboxList](t, w.e.do(http.MethodGet, "/inbox", nil), http.StatusOK)
	if inbox.Total != 1 || inbox.Items[0].Reason != gen.InboxReasonNeedsAttention {
		t.Errorf("inbox = %+v", inbox)
	}
	decode[gen.Task](t, w.e.do(http.MethodPost, "/tasks/"+w.task.String()+"/retry", nil), http.StatusOK)
	w.settle()
	if start := w.e.hub.lastStart(t); !start.Resume {
		t.Error("a retry resumes the session of the step")
	}
}

func TestPlanSplitEndsTheParentAsDone(t *testing.T) {
	t.Parallel()
	w := newWalker(t, false)
	other := w.e.project("api", w.project.WorkflowId)
	w.agentStep("research", `{"outcome":"no_questions","comment":"Nothing to ask."}`)
	w.agentStep("plan", `{"outcome":"split","comment":"Two repositories.","description":"Overview","new_tasks":[
		{"title":"Add cursor pagination","description":"Plan 1."},
		{"title":"Api part","description":"Plan 2.","project":"`+other.RepositoryUrl+`"}]}`)
	got := w.e.getTask(w.task)
	if got.State != gen.TaskState("done") {
		t.Fatalf("the parent is %s on %q", got.State, stepOf(got))
	}
	list := decode[gen.TaskList](t, w.e.do(http.MethodGet, "/tasks", nil), http.StatusOK)
	children := map[string]uuid.UUID{}
	for _, it := range list.Items {
		if it.Id != w.task {
			children[it.Title] = it.ProjectId
		}
	}
	if len(children) != 2 || children["Add cursor pagination"] != w.project.Id || children["Api part"] != other.Id {
		t.Errorf("children = %v", children)
	}
	// The parent ends, so the part with its title is no likely duplicate of it.
	for _, it := range list.Items {
		if it.Id == w.task {
			continue
		}
		comments := decode[gen.CommentList](t, w.e.do(http.MethodGet, "/tasks/"+it.Id.String()+"/comments", nil), http.StatusOK)
		for _, c := range comments.Items {
			if c.Code != nil && *c.Code == engine.CodeLikelyDuplicate {
				t.Errorf("%s is noted as a duplicate: %s", it.Title, c.Body)
			}
		}
	}
}
