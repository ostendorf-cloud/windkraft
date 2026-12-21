// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// planEnv is a server with a fake hub, two projects on one workflow and an
// initiative whose approved concept names both.
type planEnv struct {
	*schedEnv
	a, b       gen.Project
	initiative gen.Initiative
}

// planFlow is research, answers, a queue and a writing step.
func (e *schedEnv) planFlow() gen.Workflow {
	e.t.Helper()
	e.profile("claude-sonnet")
	steps := []map[string]any{
		{
			"key": "research", "name": "Research", "type": "agent",
			"agent":    map[string]any{"agent_profile": "claude-sonnet", "prompt": "p"},
			"outcomes": []map[string]any{{"key": "questions", "to": "answers"}, {"key": "no_questions", "to": "ready"}},
		},
		{
			"key": "answers", "name": "Answers", "type": "human",
			"human":    map[string]any{"kind": "answers", "skip_without_questions": true},
			"outcomes": []map[string]any{{"key": "answered", "to": "next"}},
		},
		{"key": "ready", "name": "Ready", "type": "queue", "outcomes": []map[string]any{{"key": "go", "to": "next"}}},
		{
			"key": "build", "name": "Build", "type": "agent",
			"agent":    map[string]any{"agent_profile": "claude-sonnet", "prompt": "p", "writes": true},
			"outcomes": []map[string]any{{"key": "built", "to": "next"}},
		},
	}
	return decode[gen.Workflow](e.t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "flow", "steps": steps}), http.StatusCreated)
}

func newPlanEnv(t *testing.T) *planEnv {
	t.Helper()
	e := &planEnv{schedEnv: newSchedEnv(t)}
	w := e.planFlow()
	e.a, e.b = e.project("shop-a", w.Id), e.project("shop-b", w.Id)
	e.initiative = e.approved(e.a.Id, e.b.Id)
	return e
}

// approved creates an initiative with a concept for the projects and approves it.
func (e *planEnv) approved(projects ...uuid.UUID) gen.Initiative {
	e.t.Helper()
	i := decode[gen.Initiative](e.t, e.do(http.MethodPost, "/initiatives", map[string]any{"title": "Invoices", "idea": "Let people pay by invoice."}), http.StatusCreated)
	concept := map[string]any{"concept": map[string]any{
		"concept": "Version one.", "acceptance_criteria": []string{"An invoice can be chosen."}, "out_of_scope": []string{},
		"cost_frame": map[string]any{"text": "Small."}, "project_ids": projects,
	}}
	i = decode[gen.Initiative](e.t, e.do(http.MethodPost, "/initiatives/"+i.Id.String()+"/rounds", concept), http.StatusOK)
	return decode[gen.Initiative](e.t, e.do(http.MethodPost, "/initiatives/"+i.Id.String()+"/approve",
		map[string]any{"version": i.Concept.Version, "sha256": i.Concept.Sha256}), http.StatusOK)
}

func (e *planEnv) plan(id uuid.UUID, tasks ...map[string]any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(http.MethodPost, "/initiatives/"+id.String()+"/plan", map[string]any{"tasks": tasks})
}

func (e *planEnv) get(id uuid.UUID) gen.Initiative {
	e.t.Helper()
	return decode[gen.Initiative](e.t, e.do(http.MethodGet, "/initiatives/"+id.String(), nil), http.StatusOK)
}

func (e *planEnv) count(sql string) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), sql).Scan(&n); err != nil {
		e.t.Fatalf("count: %v", err)
	}
	return n
}

func planned(key string, project uuid.UUID, conditions ...map[string]any) map[string]any {
	t := map[string]any{"key": key, "project_id": project, "title": "Task " + key, "description": "Do " + key + "."}
	if len(conditions) > 0 {
		t["conditions"] = conditions
	}
	return t
}

func taskDone(key string) map[string]any { return map[string]any{"kind": "task_done", "task_key": key} }

func versionIs(version string) map[string]any {
	return map[string]any{"kind": "http_version", "target": "http://127.0.0.1:9/version", "expect": version}
}

// twoTasks is the plan of the example in the task: b-ui waits for a-api and for a version.
func (e *planEnv) twoTasks() []map[string]any {
	return []map[string]any{
		planned("a-api", e.a.Id),
		planned("b-ui", e.b.Id, taskDone("a-api"), versionIs("1.2.3")),
	}
}

func TestPlanCreatesTheTasksInOneCall(t *testing.T) {
	t.Parallel()
	e := newPlanEnv(t)
	res := decode[gen.InitiativePlanResult](t, e.plan(e.initiative.Id, e.twoTasks()...), http.StatusOK)
	if len(res.Tasks) != 2 || res.Tasks[0].Key != "a-api" || res.Tasks[1].Key != "b-ui" || res.Tasks[0].Reused || res.Tasks[1].Reused {
		t.Fatalf("result = %+v", res)
	}
	a, b := res.Tasks[0].Task, res.Tasks[1].Task
	if a.ProjectId != e.a.Id || b.ProjectId != e.b.Id || a.InitiativeId == nil || *a.InitiativeId != e.initiative.Id ||
		a.CreatedBy != gen.TaskCreator("agent") || a.State != gen.TaskState("new") || a.OpenConditions != 0 || b.OpenConditions != 2 {
		t.Errorf("tasks = %+v %+v", a, b)
	}
	if got := e.get(e.initiative.Id); got.State != gen.InitiativeState("building") {
		t.Errorf("initiative is %s, want building", got.State)
	}

	full := e.getTask(b.Id)
	if full.AimKey == nil || *full.AimKey != "b-ui" || len(full.Conditions) != 2 {
		t.Fatalf("task = %+v", full)
	}
	c := full.Conditions[0]
	if c.Kind != gen.ConditionKind("task_done") || c.State != gen.ConditionStateOpen || c.DependsOn == nil || c.DependsOn.Id != a.Id || c.DependsOn.Number != a.Number {
		t.Errorf("first condition = %+v", c)
	}
	if c := full.Conditions[1]; c.Kind != gen.ConditionKind("http_version") || c.Target == nil || c.Expect == nil || *c.Expect != "1.2.3" {
		t.Errorf("second condition = %+v", c)
	}
	// The board and the list say how many conditions a task waits for.
	list := decode[gen.TaskList](t, e.do(http.MethodGet, "/tasks?project_id="+e.b.Id.String(), nil), http.StatusOK)
	if len(list.Items) != 1 || list.Items[0].OpenConditions != 2 {
		t.Errorf("list = %+v", list.Items)
	}
}

func TestPlanReusesTheOpenTaskOfTheSameAim(t *testing.T) {
	t.Parallel()
	e := newPlanEnv(t)
	first := decode[gen.InitiativePlanResult](t, e.plan(e.initiative.Id, e.twoTasks()...), http.StatusOK)

	// The words differ, the keys are the same.
	again := e.twoTasks()
	again[0]["title"], again[1]["title"] = "Another wording", "And another"
	second := decode[gen.InitiativePlanResult](t, e.plan(e.initiative.Id, again...), http.StatusOK)
	for i := range second.Tasks {
		if !second.Tasks[i].Reused || second.Tasks[i].Task.Id != first.Tasks[i].Task.Id || second.Tasks[i].Task.Title != first.Tasks[i].Task.Title {
			t.Errorf("task %d = %+v, want the first one reused with its title", i, second.Tasks[i])
		}
	}
	if n := e.count("SELECT count(*) FROM tasks"); n != 2 {
		t.Errorf("%d tasks after the second plan, want 2", n)
	}
	if n := e.count("SELECT count(*) FROM task_conditions"); n != 2 {
		t.Errorf("%d conditions after the second plan, want 2: a repeated plan adds no copy", n)
	}
}

func TestPlanNeverReusesAFinishedTask(t *testing.T) {
	t.Parallel()
	e := newPlanEnv(t)
	first := decode[gen.InitiativePlanResult](t, e.plan(e.initiative.Id, e.twoTasks()...), http.StatusOK)
	e.finish(first.Tasks[0].Task.Id, "done")

	second := decode[gen.InitiativePlanResult](t, e.plan(e.initiative.Id, planned("a-api", e.a.Id)), http.StatusOK)
	if second.Tasks[0].Reused || second.Tasks[0].Task.Id == first.Tasks[0].Task.Id {
		t.Errorf("a finished task was reused: %+v", second.Tasks[0])
	}
	if n := e.count("SELECT count(*) FROM tasks WHERE aim_key = 'a-api'"); n != 2 {
		t.Errorf("%d tasks with the key, want the finished one and a new one", n)
	}
}

func TestPlanRefusesAProjectOutsideTheApprovedVersion(t *testing.T) {
	t.Parallel()
	e := newPlanEnv(t)
	other := e.project("shop-c", decode[gen.Project](t, e.do(http.MethodGet, "/projects/"+e.a.Id.String(), nil), http.StatusOK).WorkflowId)
	rec := e.plan(e.initiative.Id, planned("a-api", e.a.Id), planned("c-api", other.Id))
	p := expectProblem(t, rec, http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "tasks[1].project_id", gen.UnknownProject)
	if n := e.count("SELECT count(*) FROM tasks"); n != 0 {
		t.Errorf("a refused plan created %d tasks", n)
	}
}

func TestPlanRefusesACycleAndCreatesNothing(t *testing.T) {
	t.Parallel()
	e := newPlanEnv(t)
	rec := e.plan(e.initiative.Id,
		planned("a-api", e.a.Id, taskDone("b-ui")),
		planned("b-ui", e.b.Id, taskDone("a-api")),
	)
	p := expectProblem(t, rec, http.StatusBadRequest, gen.ValidationFailed)
	if p.Detail == nil || !strings.Contains(*p.Detail, "#") || !strings.Contains(*p.Detail, "→") {
		t.Errorf("detail = %v, want the cycle named", p.Detail)
	}
	if n := e.count("SELECT count(*) FROM tasks"); n != 0 {
		t.Errorf("a refused plan created %d tasks", n)
	}
	if got := e.get(e.initiative.Id); got.State != gen.InitiativeState("approved") {
		t.Errorf("a refused plan moved the initiative to %s", got.State)
	}

	self := e.plan(e.initiative.Id, planned("a-api", e.a.Id, taskDone("a-api")))
	expectProblem(t, self, http.StatusBadRequest, gen.ValidationFailed)
}

func TestPlanRefusesACycleThroughAnExistingTask(t *testing.T) {
	t.Parallel()
	e := newPlanEnv(t)
	first := decode[gen.InitiativePlanResult](t, e.plan(e.initiative.Id, e.twoTasks()...), http.StatusOK)
	// a-api now waits for the existing b-ui, which waits for a-api.
	rec := e.plan(e.initiative.Id, planned("a-api", e.a.Id, map[string]any{"kind": "task_done", "task_number": first.Tasks[1].Task.Number}))
	p := expectProblem(t, rec, http.StatusBadRequest, gen.ValidationFailed)
	if p.Detail == nil || !strings.Contains(*p.Detail, "→") {
		t.Errorf("detail = %v", p.Detail)
	}
	if n := e.count("SELECT count(*) FROM task_conditions"); n != 2 {
		t.Errorf("a refused plan left %d conditions, want the 2 of the first plan", n)
	}
}

func TestPlanRefusesConditionsThatProveNothing(t *testing.T) {
	t.Parallel()
	e := newPlanEnv(t)
	for name, c := range map[string]map[string]any{
		"reachable without a version":      {"kind": "http_version", "target": "https://x.example/health"},
		"an unknown kind":                  {"kind": "reachable", "target": "https://x.example/health", "expect": "x"},
		"a task of this plan that is none": {"kind": "task_done", "task_key": "nope"},
		"a task that does not exist":       {"kind": "task_done", "task_number": 99999},
		"a pull request of another site":   {"kind": "pull_request_merged", "target": "https://example.com/o/r/pull/1"},
		"an image without a tag":           {"kind": "image_published", "target": "ghcr.io/o/r"},
		"a task_done with a target":        {"kind": "task_done", "task_key": "a-api", "target": "https://x"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := e.plan(e.initiative.Id, planned("a-api", e.a.Id), planned("b-ui", e.b.Id, c))
			// Every one is a validation error.
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
			}
			if n := e.count("SELECT count(*) FROM tasks"); n != 0 {
				t.Errorf("a refused plan created %d tasks", n)
			}
		})
	}
}

func TestPlanNeedsAnApprovedInitiativeAndNotARunToken(t *testing.T) {
	t.Parallel()
	e := newPlanEnv(t)
	ready := decode[gen.Initiative](t, e.do(http.MethodPost, "/initiatives", map[string]any{"title": "Draft", "idea": "An idea."}), http.StatusCreated)
	expectProblem(t, e.plan(ready.Id, planned("a-api", e.a.Id)), http.StatusConflict, gen.InvalidState)

	h := e.withTokens()
	path := "/initiatives/" + e.initiative.Id.String() + "/plan"
	body := map[string]any{"tasks": []map[string]any{planned("a-api", e.a.Id)}}
	expectProblem(t, doWith(h, readToken, http.MethodPost, path, body), http.StatusForbidden, gen.Forbidden)
	if n := e.count("SELECT count(*) FROM tasks"); n != 0 {
		t.Errorf("a refused plan created %d tasks", n)
	}
	// A personal token may plan: it is a client of the agent, as for the rounds.
	decode[gen.InitiativePlanResult](t, doWith(h, personalToken, http.MethodPost, path, body), http.StatusOK)

	decode[gen.Initiative](t, e.do(http.MethodPost, "/initiatives/"+e.initiative.Id.String()+"/cancel", nil), http.StatusOK)
	expectProblem(t, e.plan(e.initiative.Id, planned("b-ui", e.b.Id)), http.StatusConflict, gen.InvalidState)
}

func TestDeleteConditionRemovesIt(t *testing.T) {
	t.Parallel()
	e := newPlanEnv(t)
	res := decode[gen.InitiativePlanResult](t, e.plan(e.initiative.Id, e.twoTasks()...), http.StatusOK)
	b := e.getTask(res.Tasks[1].Task.Id)
	path := "/tasks/" + b.Id.String() + "/conditions/" + b.Conditions[0].Id.String()
	if rec := e.do(http.MethodDelete, path, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	if got := e.getTask(b.Id); len(got.Conditions) != 1 || got.OpenConditions != 1 {
		t.Errorf("task = %+v", got)
	}
	expectProblem(t, e.do(http.MethodDelete, path, nil), http.StatusNotFound, gen.NotFound)
	// A condition of another task is not found through this task.
	a := res.Tasks[0].Task
	expectProblem(t, e.do(http.MethodDelete, "/tasks/"+a.Id.String()+"/conditions/"+b.Conditions[1].Id.String(), nil), http.StatusNotFound, gen.NotFound)
}

// onReady puts a planned task on the queue step, like the research step does.
func (e *planEnv) onReady(id uuid.UUID) {
	e.t.Helper()
	e.exec(`UPDATE tasks SET state = 'active', step_key = 'ready', step_status = 'waiting' WHERE id = $1`, id)
}

// finish ends a task without a run.
func (e *planEnv) finish(id uuid.UUID, state string) {
	e.t.Helper()
	e.exec(`UPDATE tasks SET state = $2, step_key = NULL, step_status = NULL WHERE id = $1`, id, state)
}

func (e *planEnv) stepOf(id uuid.UUID) string {
	e.t.Helper()
	return stepOf(e.getTask(id))
}

func TestSchedulerHoldsATaskOnReadyUntilItsConditionsHold(t *testing.T) {
	t.Parallel()
	e := newPlanEnv(t)
	e.runnerOf("r1", "personal", 4, true)
	res := decode[gen.InitiativePlanResult](t, e.plan(e.initiative.Id,
		planned("a-api", e.a.Id), planned("b-ui", e.b.Id, taskDone("a-api"))), http.StatusOK)
	a, b := res.Tasks[0].Task, res.Tasks[1].Task
	e.onReady(b.Id)

	e.tick()
	if st, status := e.state(b.Id); st != "active" || status != "waiting" || e.stepOf(b.Id) != "ready" || has(e.hub.started(), int64(b.Number)) {
		t.Fatalf("the task left the queue while its condition was open: %s/%s at %s", st, status, e.stepOf(b.Id))
	}

	e.finish(a.Id, "done")
	e.tick()
	e.tick()
	if got := e.stepOf(b.Id); got != "build" {
		t.Fatalf("after the referenced task is done b is at %s, want build", got)
	}
	if !has(e.hub.started(), int64(b.Number)) {
		t.Errorf("started = %v, want #%d", e.hub.started(), b.Number)
	}
	if got := e.getTask(b.Id); got.Conditions[0].State != gen.ConditionStateSatisfied || got.OpenConditions != 0 {
		t.Errorf("condition = %+v", got.Conditions[0])
	}
}

func TestSchedulerFailsAConditionOfACanceledTask(t *testing.T) {
	t.Parallel()
	e := newPlanEnv(t)
	e.runnerOf("r1", "personal", 4, true)
	res := decode[gen.InitiativePlanResult](t, e.plan(e.initiative.Id,
		planned("a-api", e.a.Id), planned("b-ui", e.b.Id, taskDone("a-api"))), http.StatusOK)
	a, b := res.Tasks[0].Task, res.Tasks[1].Task
	e.onReady(b.Id)

	e.finish(a.Id, "canceled")
	e.tick()
	got := e.getTask(b.Id)
	if got.State != gen.TaskState("needs_attention") || got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReason("condition_failed") {
		t.Fatalf("task = %s %v, want needs_attention condition_failed", got.State, got.AttentionReason)
	}
	if got.Conditions[0].State != gen.ConditionStateFailed {
		t.Errorf("condition = %+v", got.Conditions[0])
	}
	// A person removes the condition and retries: the task goes on.
	if rec := e.do(http.MethodDelete, "/tasks/"+b.Id.String()+"/conditions/"+got.Conditions[0].Id.String(), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", rec.Code)
	}
	decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+b.Id.String()+"/retry", map[string]any{}), http.StatusOK)
	e.tick()
	if got := e.stepOf(b.Id); got != "build" {
		t.Errorf("after removing the condition b is at %s, want build", got)
	}
}

func TestSchedulerFailsAConditionPastItsDeadline(t *testing.T) {
	t.Parallel()
	e := newPlanEnv(t)
	res := decode[gen.InitiativePlanResult](t, e.plan(e.initiative.Id,
		planned("a-api", e.a.Id), planned("b-ui", e.b.Id, taskDone("a-api"))), http.StatusOK)
	b := res.Tasks[1].Task
	e.onReady(b.Id)

	e.tick()
	if st, _ := e.state(b.Id); st != "active" {
		t.Fatalf("before the deadline the task is %s", st)
	}
	e.clock.Advance(8 * 24 * time.Hour)
	e.tick()
	got := e.getTask(b.Id)
	if got.State != gen.TaskState("needs_attention") || got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReason("condition_failed") {
		t.Errorf("task = %s %v, want needs_attention condition_failed", got.State, got.AttentionReason)
	}
}

func TestSchedulerFailsAnExpiredConditionBehindManyFailedOnes(t *testing.T) {
	t.Parallel()
	e := newPlanEnv(t)
	res := decode[gen.InitiativePlanResult](t, e.plan(e.initiative.Id,
		planned("a-api", e.a.Id), planned("b-ui", e.b.Id, taskDone("a-api"))), http.StatusOK)
	a, b := res.Tasks[0].Task, res.Tasks[1].Task
	e.onReady(b.Id)
	// More failed, expired conditions than one page, all with ids before the one of b.
	e.exec(`INSERT INTO task_conditions (id, task_id, kind, target, deadline_at, failed_at)
		SELECT ('00000000-0000-7000-8000-' || lpad(n::text, 12, '0'))::uuid, $1, 'pull_request_merged',
		       'https://github.com/example/repo/pull/' || n, now() - interval '1 day', now() - interval '1 day'
		FROM generate_series(1, 600) n`, a.Id)

	e.clock.Advance(8 * 24 * time.Hour)
	e.tick()
	got := e.getTask(b.Id)
	if got.State != gen.TaskState("needs_attention") || got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReason("condition_failed") {
		t.Errorf("task = %s %v, want needs_attention condition_failed", got.State, got.AttentionReason)
	}
}

func TestSchedulerRunsOneWritingStepPerRepository(t *testing.T) {
	t.Parallel()
	e := newPlanEnv(t)
	e.runnerOf("r1", "personal", 4, true)
	// Two tasks of one repository and one of another.
	res := decode[gen.InitiativePlanResult](t, e.plan(e.initiative.Id,
		planned("a-one", e.a.Id), planned("a-two", e.a.Id), planned("b-one", e.b.Id)), http.StatusOK)
	for _, r := range res.Tasks {
		e.onReady(r.Task.Id)
	}

	// The first tick moves the tasks off the queue, the second one places them.
	e.tick()
	e.tick()
	started := e.hub.started()
	if len(started) != 2 || !has(started, int64(res.Tasks[0].Task.Number)) || !has(started, int64(res.Tasks[2].Task.Number)) {
		t.Fatalf("started = %v, want the first task of each repository (#%d, #%d)", started, res.Tasks[0].Task.Number, res.Tasks[2].Task.Number)
	}
	if st, status := e.state(res.Tasks[1].Task.Id); st != "active" || status != "waiting" {
		t.Errorf("the second task of a repository is %s/%s", st, status)
	}
	// While the first runs, nothing more starts. After it finished, the second one does.
	e.tick()
	if len(e.hub.started()) != 2 {
		t.Fatalf("started = %v", e.hub.started())
	}
	first := e.hub.starts[0]
	if first.TaskID != res.Tasks[0].Task.Id {
		first = e.hub.starts[1]
	}
	e.finishRun(first.RunID, okResult("built"))
	e.tick()
	e.tick()
	if !has(e.hub.started(), int64(res.Tasks[1].Task.Number)) {
		t.Errorf("started = %v, want #%d after the first run ended", e.hub.started(), res.Tasks[1].Task.Number)
	}
}

func TestInitiativeFollowsItsTasks(t *testing.T) {
	t.Parallel()
	e := newPlanEnv(t)
	res := decode[gen.InitiativePlanResult](t, e.plan(e.initiative.Id, planned("a-api", e.a.Id)), http.StatusOK)
	a := res.Tasks[0].Task
	if got := e.get(e.initiative.Id).State; got != gen.InitiativeState("building") {
		t.Fatalf("initiative is %s", got)
	}

	// A task waits for a person: the initiative waits for its owner.
	e.exec(`UPDATE tasks SET state = 'needs_attention', attention_reason = 'run_failed' WHERE id = $1`, a.Id)
	e.tick()
	got := e.get(e.initiative.Id)
	if got.State != gen.InitiativeState("waiting_for_owner") || len(got.WaitingTasks) != 1 || got.WaitingTasks[0].Id != a.Id {
		t.Fatalf("initiative = %s, waiting tasks %+v", got.State, got.WaitingTasks)
	}

	e.exec(`UPDATE tasks SET state = 'active', attention_reason = NULL, step_key = 'ready', step_status = 'waiting' WHERE id = $1`, a.Id)
	e.tick()
	if got := e.get(e.initiative.Id); got.State != gen.InitiativeState("building") || len(got.WaitingTasks) != 0 {
		t.Errorf("initiative = %s, waiting tasks %+v", got.State, got.WaitingTasks)
	}
}

func TestNewTasksOfAnInitiativeTaskAreProposals(t *testing.T) {
	t.Parallel()
	e := newPlanEnv(t)
	e.runnerOf("r1", "personal", 4, true)
	res := decode[gen.InitiativePlanResult](t, e.plan(e.initiative.Id, planned("a-api", e.a.Id)), http.StatusOK)
	a := res.Tasks[0].Task
	e.exec(`UPDATE tasks SET state = 'active', step_key = 'build', step_status = 'waiting' WHERE id = $1`, a.Id)
	e.tick()
	start := e.hub.lastStart(t)
	if start.TaskID != a.Id {
		t.Fatalf("started %s, want %s", start.TaskID, a.Id)
	}
	before := e.count("SELECT count(*) FROM tasks")
	e.finishRun(start.RunID, `{"outcome":"built","comment":"Done.","new_tasks":[{"title":"Clean up the cache","description":"Later.","priority":"low"}]}`)
	if n := e.count("SELECT count(*) FROM tasks"); n != before {
		t.Errorf("an initiative task created %d tasks", n-before)
	}
	comments := decode[gen.CommentList](t, e.do(http.MethodGet, "/tasks/"+a.Id.String()+"/comments", nil), http.StatusOK)
	var found bool
	for _, c := range comments.Items {
		if c.Kind == gen.CommentKind("system") && c.Code != nil && *c.Code == "follow_up_proposed" && strings.Contains(c.Body, "Clean up the cache") {
			found = true
		}
	}
	if !found {
		t.Errorf("no follow_up_proposed note in %+v", comments.Items)
	}
}
