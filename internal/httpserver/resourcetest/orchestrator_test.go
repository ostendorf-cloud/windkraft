// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/orchestrator"
)

// asToken sends a request with a bearer token and, when given, a reason.
func (e *env) asToken(value, method, path, reason string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("encode body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequestWithContext(context.Background(), method, "/v1"+path, reader)
	req.Host = host
	req.Header.Set("Authorization", "Bearer "+value)
	if reason != "" {
		req.Header.Set("Windkraft-Log-Reason", reason)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

// orchestratorToken sets the mode to external and makes a token.
func (e *env) orchestratorToken() string {
	e.t.Helper()
	decode[gen.Orchestrator](e.t, e.do(http.MethodPatch, "/orchestrator", map[string]any{"mode": "external"}), http.StatusOK)
	return decode[gen.OrchestratorTokenCreated](e.t, e.do(http.MethodPost, "/orchestrator/token", nil), http.StatusCreated).Token
}

func (e *env) planAuthority(mode string) {
	e.t.Helper()
	decode[gen.Orchestrator](e.t, e.do(http.MethodPatch, "/orchestrator", map[string]any{
		"authority": []map[string]any{{"key": "plan", "mode": mode}},
	}), http.StatusOK)
}

func (e *env) entries(query string) []gen.OrchestratorLogEntry {
	e.t.Helper()
	return decode[gen.OrchestratorLogList](e.t, e.do(http.MethodGet, "/orchestrator/log"+query, nil), http.StatusOK).Items
}

func (e *env) newest() gen.OrchestratorLogEntry {
	e.t.Helper()
	items := e.entries("?limit=1")
	if len(items) != 1 {
		e.t.Fatal("the log is empty")
	}
	return items[0]
}

func (e *env) decide(id uuid.UUID, what string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(http.MethodPost, "/orchestrator/log/"+id.String()+"/"+what, body)
}

// toPlanApproval walks a task of a person to the approval of its plan.
func toPlanApproval(t *testing.T) *walker {
	t.Helper()
	w := newWalker(t, false)
	w.agentStep("research", okResult("no_questions"))
	w.agentStep("plan", `{"outcome":"planned","branch":"feat/cursor","comment":"Plan ready.","description":"## Plan"}`)
	w.at("plan_approval", "waiting_for_person")
	return w
}

func (w *walker) orchestratorRespond(token string, body map[string]any) *httptest.ResponseRecorder {
	w.t.Helper()
	task := w.e.getTask(w.task)
	if task.PendingRequest == nil {
		w.t.Fatalf("the task waits on no request: %+v", task)
	}
	body["request_id"] = task.PendingRequest.Id
	return w.e.asToken(token, http.MethodPost, "/tasks/"+w.task.String()+"/respond", "Die Prüfung ist grün.", body)
}

func TestTheOrchestratorApprovesAPlanAndAPersonTakesItBack(t *testing.T) {
	t.Parallel()
	w := toPlanApproval(t)
	token := w.e.orchestratorToken()

	decode[gen.Task](t, w.orchestratorRespond(token, map[string]any{"outcome": "approve"}), http.StatusOK)
	w.settle()
	w.at("implement", "running")
	entry := w.e.newest()
	if entry.State != gen.EntryDone || entry.Key != gen.KeyPlan || entry.Reason != "Die Prüfung ist grün." || !entry.TakeBack.Possible || !entry.TakeBack.CommentRequired {
		t.Fatalf("entry = %+v", entry)
	}
	comments := decode[gen.CommentList](t, w.e.do(http.MethodGet, "/tasks/"+w.task.String()+"/comments", nil), http.StatusOK)
	last := comments.Items[len(comments.Items)-1]
	if last.Kind != gen.CommentKindResponse || !last.ByOrchestrator || last.User != nil {
		t.Errorf("comment = %+v", last)
	}
	if start := w.e.hub.lastStart(t); !strings.Contains(start.Brief, "Answer of the orchestrator") {
		t.Errorf("the brief takes the orchestrator for a person:\n%s", start.Brief)
	}

	expectProblem(t, w.e.decide(entry.Id, "take-back", nil), http.StatusBadRequest, gen.ValidationFailed)

	// Two people at the same time: one takes it back.
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = w.e.decide(entry.Id, "take-back", map[string]any{"comment": "The plan misses the docs."}).Code
		}()
	}
	wg.Wait()
	if codes[0]+codes[1] != http.StatusOK+http.StatusConflict {
		t.Fatalf("codes = %v, want one 200 and one 409", codes)
	}
	if len(w.e.hub.stops) != 1 {
		t.Errorf("stopped runs = %d, want 1", len(w.e.hub.stops))
	}
	w.settle()
	w.at("plan", "running")
	if start := w.e.hub.lastStart(t); !strings.Contains(start.Brief, "The plan misses the docs.") {
		t.Errorf("the brief lacks the comment of the person:\n%s", start.Brief)
	}
	got := w.e.newest()
	if got.State != gen.EntryTakenBack || got.TakeBack.Possible || got.DecidedBy == nil || *got.Comment != "The plan misses the docs." {
		t.Errorf("entry = %+v", got)
	}
}

func TestNoWayBackAfterAMerge(t *testing.T) {
	t.Parallel()
	w := toPlanApproval(t)
	token := w.e.orchestratorToken()
	decode[gen.Task](t, w.orchestratorRespond(token, map[string]any{"outcome": "approve"}), http.StatusOK)
	var runner uuid.UUID
	if err := w.e.pool.QueryRow(t.Context(), "SELECT runner_id FROM tasks WHERE id = $1", w.task).Scan(&runner); err != nil {
		t.Fatal(err)
	}
	w.e.exec(`INSERT INTO checks (task_id, runner_id, step_key, action, state, timeout_seconds, outcome, finished_at)
		VALUES ($1, $2, 'merge', 'merge_pull_request', 'finished', 60, 'ok', now())`, w.task, runner)

	entry := w.e.newest()
	if entry.TakeBack.Possible || entry.TakeBack.Reason == nil || *entry.TakeBack.Reason != gen.TakeBackMerged {
		t.Errorf("take_back = %+v", entry.TakeBack)
	}
	expectProblem(t, w.e.decide(entry.Id, "take-back", map[string]any{"comment": "x"}), http.StatusConflict, gen.InvalidState)
}

func TestAProposalWaitsForAPerson(t *testing.T) {
	t.Parallel()
	w := toPlanApproval(t)
	token := w.e.orchestratorToken()
	w.e.planAuthority("ask")

	first := decode[gen.OrchestratorLogEntry](t, w.orchestratorRespond(token, map[string]any{"outcome": "approve"}), http.StatusAccepted)
	again := decode[gen.OrchestratorLogEntry](t, w.orchestratorRespond(token, map[string]any{"outcome": "approve"}), http.StatusAccepted)
	if first.Id != again.Id || first.State != gen.EntryProposed {
		t.Fatalf("proposals = %+v and %+v", first, again)
	}
	if got := decode[gen.Orchestrator](t, w.e.do(http.MethodGet, "/orchestrator", nil), http.StatusOK); got.OpenProposals != 1 {
		t.Errorf("open proposals = %d", got.OpenProposals)
	}
	w.at("plan_approval", "waiting_for_person")

	// never refuses the acceptance and leaves the proposal open.
	w.e.planAuthority("never")
	expectProblem(t, w.e.decide(first.Id, "accept", nil), http.StatusForbidden, gen.Forbidden)
	w.e.planAuthority("ask")

	got := decode[gen.OrchestratorLogEntry](t, w.e.decide(first.Id, "accept", nil), http.StatusOK)
	if got.State != gen.EntryDone || got.DecidedBy == nil || got.DecidedBy.GithubLogin != "tester" || !got.TakeBack.Possible {
		t.Errorf("accepted = %+v", got)
	}
	w.settle()
	w.at("implement", "running")
	expectProblem(t, w.e.decide(first.Id, "accept", nil), http.StatusConflict, gen.InvalidState)
}

func TestARefusedProposalStaysOpenAndCanBeDeclined(t *testing.T) {
	t.Parallel()
	w := toPlanApproval(t)
	token := w.e.orchestratorToken()
	w.e.planAuthority("ask")
	entry := decode[gen.OrchestratorLogEntry](t, w.orchestratorRespond(token, map[string]any{"outcome": "approve"}), http.StatusAccepted)
	w.respond(map[string]any{"outcome": "approve"})

	expectProblem(t, w.e.decide(entry.Id, "accept", nil), http.StatusConflict, gen.InvalidState)
	if got := w.e.newest(); got.State != gen.EntryProposed {
		t.Fatalf("state = %s", got.State)
	}
	got := decode[gen.OrchestratorLogEntry](t, w.e.decide(entry.Id, "decline", map[string]any{"comment": "Done already."}), http.StatusOK)
	if got.State != gen.EntryDeclined || *got.Comment != "Done already." {
		t.Errorf("declined = %+v", got)
	}
}

func TestNeverIsRefusedAndLogged(t *testing.T) {
	t.Parallel()
	w := toPlanApproval(t)
	token := w.e.orchestratorToken()
	w.e.planAuthority("never")

	expectProblem(t, w.orchestratorRespond(token, map[string]any{"outcome": "approve"}), http.StatusForbidden, gen.Forbidden)
	w.at("plan_approval", "waiting_for_person")
	if got := w.e.newest(); got.State != gen.EntryRefused || got.Detail == nil {
		t.Errorf("entry = %+v", got)
	}
}

func TestAFailingLogRollsTheActionBack(t *testing.T) {
	t.Parallel()
	w := toPlanApproval(t)
	token := w.e.orchestratorToken()
	w.e.exec(`CREATE FUNCTION refuse_log() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no log'; END $$`)
	w.e.exec(`CREATE TRIGGER refuse_log BEFORE INSERT ON orchestrator_log FOR EACH ROW EXECUTE FUNCTION refuse_log()`)

	expectProblem(t, w.orchestratorRespond(token, map[string]any{"outcome": "approve"}), http.StatusInternalServerError, gen.Internal)
	w.at("plan_approval", "waiting_for_person")
}

func TestATaskRejectedAtTriageComesBackAsANewOne(t *testing.T) {
	t.Parallel()
	w := newWalker(t, true)
	token := w.e.orchestratorToken()
	w.agentStep("triage", okResult("judged"))
	decode[gen.Task](t, w.orchestratorRespond(token, map[string]any{"outcome": "reject", "comment": "Not needed."}), http.StatusOK)

	entry := w.e.newest()
	if entry.Key != gen.KeyTriage || !entry.TakeBack.Possible {
		t.Fatalf("entry = %+v", entry)
	}
	got := decode[gen.OrchestratorLogEntry](t, w.e.decide(entry.Id, "take-back", nil), http.StatusOK)
	id, err := uuid.Parse((*got.Result)["new_task_id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	old, restored := w.e.getTask(w.task), w.e.getTask(id)
	if restored.State != gen.TaskState("backlog") || restored.Title != old.Title || restored.ParentTaskId == nil || *restored.ParentTaskId != w.task {
		t.Errorf("restored = %+v", restored)
	}
	for _, task := range []uuid.UUID{w.task, id} {
		comments := decode[gen.CommentList](t, w.e.do(http.MethodGet, "/tasks/"+task.String()+"/comments", nil), http.StatusOK)
		if code := comments.Items[len(comments.Items)-1].Code; code == nil || !strings.HasPrefix(*code, "restored_") {
			t.Errorf("no note on %s", task)
		}
	}
}

// actingEnv is a server with one project and the token of the orchestrator.
func actingEnv(t *testing.T) (*schedEnv, gen.Project, string) {
	t.Helper()
	w := newWalker(t, false)
	return w.e, w.project, w.e.orchestratorToken()
}

func limits(runs, cost any) map[string]any {
	return map[string]any{"runs": runs, "cost_usd": cost, "run_seconds": nil}
}

func TestTheFieldsOfATask(t *testing.T) {
	t.Parallel()
	e, project, token := actingEnv(t)
	create := map[string]any{"project_id": project.Id, "title": "From the orchestrator", "state": "backlog"}
	for field, value := range map[string]any{"ask_level": "owner_decisions", "branch": "feat/x", "entry_step_key": "research"} {
		body := map[string]any{field: value}
		for k, v := range create {
			body[k] = v
		}
		expectProblem(t, e.asToken(token, http.MethodPost, "/tasks", "why", body), http.StatusForbidden, gen.Forbidden)
	}
	task := decode[gen.Task](t, e.asToken(token, http.MethodPost, "/tasks", "why", create), http.StatusCreated)
	if task.CreatedBy != gen.TaskCreator("orchestrator") {
		t.Errorf("created_by = %s", task.CreatedBy)
	}
	path := "/tasks/" + task.Id.String()

	// The default of the settings counts: raising from it is a raise, and a
	// value below it lowers, also when the task has none of its own.
	e.exec("UPDATE settings SET task_limit_runs = 10")
	for name, body := range map[string]any{
		"mixed with limits": map[string]any{"title": "x", "limits": limits(20, nil)},
		"below the default": map[string]any{"limits": limits(5, nil)},
		"no change":         map[string]any{"limits": limits(10, nil)},
		"a new limit":       map[string]any{"limits": limits(20, 1)},
		"ask_level":         map[string]any{"ask_level": "owner_decisions"},
		"branch":            map[string]any{"branch": "feat/x"},
	} {
		if rec := e.asToken(token, http.MethodPatch, path, "why", body); rec.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	if got := e.entries("?task_id=" + task.Id.String()); len(got) != 1 {
		t.Errorf("a closed request wrote an entry: %+v", got)
	}
	proposal := decode[gen.OrchestratorLogEntry](t, e.asToken(token, http.MethodPatch, path, "why", map[string]any{"limits": limits(20, nil)}), http.StatusAccepted)
	if proposal.Key != gen.KeyLimits {
		t.Errorf("key = %s", proposal.Key)
	}
	accepted := decode[gen.OrchestratorLogEntry](t, e.decide(proposal.Id, "accept", nil), http.StatusOK)
	if got := e.getTask(task.Id); got.Limits == nil || got.Limits.Runs == nil || *got.Limits.Runs != 20 {
		t.Fatalf("limits = %+v", got.Limits)
	}
	decode[gen.OrchestratorLogEntry](t, e.decide(accepted.Id, "take-back", nil), http.StatusOK)
	if got := e.getTask(task.Id); got.Limits.Runs != nil {
		t.Errorf("limits after taking back = %+v", got.Limits)
	}

	// A later change of a person is never overwritten.
	decode[gen.Task](t, e.asToken(token, http.MethodPatch, path, "why", map[string]any{"title": "Renamed", "priority": "high"}), http.StatusOK)
	renamed := e.newest()
	decode[gen.Task](t, e.do(http.MethodPatch, path, map[string]any{"title": "By a person"}), http.StatusOK)
	expectProblem(t, e.decide(renamed.Id, "take-back", nil), http.StatusConflict, gen.Conflict)
	decode[gen.Task](t, e.do(http.MethodPatch, path, map[string]any{"title": "Renamed"}), http.StatusOK)
	decode[gen.OrchestratorLogEntry](t, e.decide(renamed.Id, "take-back", nil), http.StatusOK)
	if got := e.getTask(task.Id); got.Title != "From the orchestrator" || got.Priority != gen.PriorityNormal {
		t.Errorf("task = %q %s", got.Title, got.Priority)
	}

	// Target release and comment.
	decode[gen.TargetReleaseResult](t, e.asToken(token, http.MethodPost, "/tasks/target-release", "why",
		map[string]any{"task_ids": []uuid.UUID{task.Id}, "target_release": "1.2.0"}), http.StatusOK)
	release := e.newest()
	decode[gen.OrchestratorLogEntry](t, e.decide(release.Id, "take-back", nil), http.StatusOK)
	if got := e.getTask(task.Id); got.TargetRelease != nil {
		t.Errorf("target release = %v", *got.TargetRelease)
	}
	comment := decode[gen.Comment](t, e.asToken(token, http.MethodPost, path+"/comments", "why", map[string]any{"body": "Note."}), http.StatusCreated)
	if !comment.ByOrchestrator {
		t.Errorf("comment = %+v", comment)
	}
	if got := e.newest(); got.TakeBack.Possible || *got.TakeBack.Reason != gen.TakeBackNoWayBack {
		t.Errorf("take_back = %+v", got.TakeBack)
	}

	// Cancel, and the task comes back anew.
	decode[gen.Task](t, e.asToken(token, http.MethodPost, path+"/cancel", "why", nil), http.StatusOK)
	decode[gen.OrchestratorLogEntry](t, e.decide(e.newest().Id, "take-back", nil), http.StatusOK)
}

func TestACreatedTaskIsCanceled(t *testing.T) {
	t.Parallel()
	e, project, token := actingEnv(t)
	create := func() (uuid.UUID, gen.OrchestratorLogEntry) {
		task := decode[gen.Task](t, e.asToken(token, http.MethodPost, "/tasks", "why", map[string]any{"project_id": project.Id, "title": "New"}), http.StatusCreated)
		return task.Id, e.newest()
	}
	_, entry := create()
	if entry.TakeBack.ConfirmRequired {
		t.Fatalf("take_back = %+v", entry.TakeBack)
	}
	decode[gen.OrchestratorLogEntry](t, e.decide(entry.Id, "take-back", nil), http.StatusOK)

	id, entry := create()
	// The walker has a task of its own, so both get a slot.
	for range 4 {
		e.tick()
	}
	if got := e.newest(); !got.TakeBack.ConfirmRequired {
		t.Fatalf("take_back = %+v", got.TakeBack)
	}
	expectProblem(t, e.decide(entry.Id, "take-back", nil), http.StatusBadRequest, gen.ValidationFailed)
	decode[gen.OrchestratorLogEntry](t, e.decide(entry.Id, "take-back", map[string]any{"confirm": true}), http.StatusOK)
	if got := e.getTask(id); got.State != gen.TaskState("canceled") {
		t.Errorf("state = %s", got.State)
	}
}

func TestAStopThatCannotBeSentIsFailed(t *testing.T) {
	t.Parallel()
	w := newWalker(t, false)
	token := w.e.orchestratorToken()
	w.settle()
	start := w.e.hub.lastStart(t)
	path := "/runs/" + start.RunID.String() + "/stop"

	decode[gen.Run](t, w.e.asToken(token, http.MethodPost, path, "why", nil), http.StatusOK)
	if got := w.e.newest(); got.State != gen.EntryDone || got.Key != gen.KeyRuns {
		t.Fatalf("entry = %+v", got)
	}
	var runner uuid.UUID
	if err := w.e.pool.QueryRow(t.Context(), "SELECT runner_id FROM tasks WHERE id = $1", w.task).Scan(&runner); err != nil {
		t.Fatal(err)
	}
	w.e.hub.disconnect(runner)
	p := expectProblem(t, w.e.asToken(token, http.MethodPost, path, "why", nil), http.StatusConflict, gen.InvalidState)
	got := w.e.newest()
	if got.State != gen.EntryFailed {
		t.Errorf("entry = %+v", got)
	}
	if deref(p.Detail) == "" || deref(got.Detail) != deref(p.Detail) {
		t.Errorf("entry detail = %q, want the reason %q", deref(got.Detail), deref(p.Detail))
	}
}

func TestBudgetsAreOnlyRaised(t *testing.T) {
	t.Parallel()
	e, _, token := actingEnv(t)
	e.newAccount("a")
	e.newAccount("b")
	e.exec("INSERT INTO account_budgets (account, monthly_cost_micros) VALUES ('a', 5000000), ('b', 5000000)")
	for name, body := range map[string][]map[string]any{
		"added":   {{"account": "a", "monthly_usd": 5}, {"account": "b", "monthly_usd": 5}, {"account": "c", "monthly_usd": 1}},
		"lowered": {{"account": "a", "monthly_usd": 1}, {"account": "b", "monthly_usd": 5}},
		"mixed":   {{"account": "a", "monthly_usd": 9}, {"account": "b", "monthly_usd": 1}},
		"same":    {{"account": "a", "monthly_usd": 5}, {"account": "b", "monthly_usd": 5}},
	} {
		if rec := e.asToken(token, http.MethodPut, "/budgets", "why", body); rec.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	entry := decode[gen.OrchestratorLogEntry](t, e.asToken(token, http.MethodPut, "/budgets", "why",
		[]map[string]any{{"account": "a", "monthly_usd": 9}}), http.StatusAccepted)
	decode[gen.OrchestratorLogEntry](t, e.decide(entry.Id, "accept", nil), http.StatusOK)
	decode[gen.OrchestratorLogEntry](t, e.decide(entry.Id, "take-back", nil), http.StatusOK)
	got := decode[[]gen.Budget](t, e.do(http.MethodGet, "/budgets", nil), http.StatusOK)
	if len(got) != 2 || *got[0].MonthlyUsd != 5 || *got[1].MonthlyUsd != 5 {
		t.Errorf("budgets = %+v", got)
	}
}

func TestOfAWorkflowOnlyTimeAndAccount(t *testing.T) {
	t.Parallel()
	e, _, token := actingEnv(t)
	own := e.workflow("own", "build")
	path := "/workflows/" + own.Id.String()
	replace := func(change func(*gen.Step)) *httptest.ResponseRecorder {
		current := decode[gen.Workflow](t, e.do(http.MethodGet, path, nil), http.StatusOK)
		change(&current.Steps[0])
		return e.asToken(token, http.MethodPut, path, "why", gen.WorkflowReplace{Name: current.Name, Steps: current.Steps, Version: current.Version})
	}
	for name, change := range map[string]func(*gen.Step){
		"instruction":     func(s *gen.Step) { s.Agent.Instruction = "Something else." },
		"name":            func(s *gen.Step) { s.Name = "Other" },
		"a new run":       func(s *gen.Step) { s.Agent.Run = &gen.RunChoice{Provider: "claude"} },
		"skip for people": func(s *gen.Step) { s.SkipForUserTasks = ptr(true) },
	} {
		if rec := replace(change); rec.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	got := decode[gen.Workflow](t, replace(func(s *gen.Step) { s.Agent.TimeoutSeconds = ptr(120) }), http.StatusOK)
	if *got.Steps[0].Agent.TimeoutSeconds != 120 {
		t.Fatalf("timeout = %d", *got.Steps[0].Agent.TimeoutSeconds)
	}
	decode[gen.OrchestratorLogEntry](t, e.decide(e.newest().Id, "take-back", nil), http.StatusOK)
	back := decode[gen.Workflow](t, e.do(http.MethodGet, path, nil), http.StatusOK)
	if *back.Steps[0].Agent.TimeoutSeconds != *own.Steps[0].Agent.TimeoutSeconds {
		t.Errorf("timeout = %d", *back.Steps[0].Agent.TimeoutSeconds)
	}
}

func TestTheTokenOfTheOrchestrator(t *testing.T) {
	t.Parallel()
	e, project, token := actingEnv(t)
	create := map[string]any{"project_id": project.Id, "title": "x", "state": "backlog"}
	post := func(value, reason string) *httptest.ResponseRecorder {
		return e.asToken(value, http.MethodPost, "/tasks", reason, create)
	}
	expectProblem(t, post(token, ""), http.StatusUnprocessableEntity, gen.ValidationFailed)
	// The header of the log reason had another name before. It counts as none.
	oldName := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/tasks",
		strings.NewReader(`{"project_id":"`+project.Id.String()+`","title":"x","state":"backlog"}`))
	oldName.Host = host
	oldName.Header.Set("Authorization", "Bearer "+token)
	oldName.Header.Set("Content-Type", "application/json")
	oldName.Header.Set("Windkraft-Reason", "why")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, oldName)
	expectField(t, expectProblem(t, rec, http.StatusUnprocessableEntity, gen.ValidationFailed), "Windkraft-Log-Reason", gen.InvalidFormat)
	expectProblem(t, post(token, strings.Repeat("ä", 1001)), http.StatusUnprocessableEntity, gen.ValidationFailed)
	decode[gen.Task](t, post(token, strings.Repeat("ä", 1000)), http.StatusCreated)

	for _, mode := range []string{"off"} {
		decode[gen.Orchestrator](t, e.do(http.MethodPatch, "/orchestrator", map[string]any{"mode": mode}), http.StatusOK)
		expectProblem(t, post(token, "why"), http.StatusUnauthorized, gen.Unauthenticated)
		expectProblem(t, e.asToken(token, http.MethodGet, "/tasks", "", nil), http.StatusUnauthorized, gen.Unauthenticated)
	}
	// The token is of the session outside: it is not valid for the built-in one.
	decode[gen.Orchestrator](t, e.do(http.MethodPatch, "/orchestrator", map[string]any{"mode": "built-in"}), http.StatusOK)
	expectProblem(t, post(token, "why"), http.StatusUnauthorized, gen.Unauthenticated)

	second := e.orchestratorToken()
	expectProblem(t, post(token, "why"), http.StatusUnauthorized, gen.Unauthenticated)
	decode[gen.Task](t, post(second, "why"), http.StatusCreated)
	if rec := e.do(http.MethodDelete, "/orchestrator/token", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d", rec.Code)
	}
	expectProblem(t, post(second, "why"), http.StatusUnauthorized, gen.Unauthenticated)
	if logs := e.logs.String(); strings.Contains(logs, token) || strings.Contains(logs, second) {
		t.Error("a token is in the log")
	}
	for _, key := range []string{"pass_on", "confirm_action"} {
		expectProblem(t, e.do(http.MethodPatch, "/orchestrator", map[string]any{"authority": []map[string]any{{"key": key, "mode": "never"}}}), http.StatusBadRequest, gen.ValidationFailed)
	}
	expectProblem(t, e.do(http.MethodPatch, "/orchestrator", map[string]any{"authority": []map[string]any{{"key": "limits", "mode": "alone"}}}), http.StatusBadRequest, gen.ValidationFailed)
}

func TestAListOfActions(t *testing.T) {
	t.Parallel()
	e, project, _ := actingEnv(t)
	e.exec("UPDATE orchestrator SET mode = 'built-in'")
	gate := e.api.Orchestrator()
	create := func(body gen.TaskCreate) orchestrator.Action {
		return orchestrator.Action{Operation: "createTask", Body: body, Reason: "why", Source: gen.SourceBuiltIn}
	}
	good := gen.TaskCreate{ProjectId: project.Id, Title: "x"}
	if _, err := gate.PerformAll(t.Context(), make([]orchestrator.Action, 21)); err == nil {
		t.Fatal("21 actions passed")
	}
	got, err := gate.PerformAll(t.Context(), []orchestrator.Action{
		create(good), create(gen.TaskCreate{ProjectId: project.Id, Title: "x", Branch: ptr("feat/x")}), create(good),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Err != nil || got[1].Err == nil || got[2].Err != nil {
		t.Errorf("outcomes = %+v", got)
	}
	if entries := e.entries("?state=done&key=tasks"); len(entries) != 2 || entries[0].Source != gen.SourceBuiltIn {
		t.Errorf("entries = %+v", entries)
	}
}

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// Every operation of the contract is asked with the token: what the contract
// does not open answers 403, and nothing but a session decides for a person.
func TestEveryRouteIsClosedUnlessTheContractOpensIt(t *testing.T) {
	t.Parallel()
	e, _, token := actingEnv(t)
	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatalf("GetSpec: %v", err)
	}
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			open := op.Security != nil && slices.ContainsFunc(*op.Security, func(r openapi3.SecurityRequirement) bool {
				_, ok := r["orchestrator"]
				return ok
			})
			public := op.Security != nil && len(*op.Security) == 0
			// A runner and the script of a host command authenticate with a token of their own.
			own := strings.HasPrefix(path, "/runner/") || op.Security != nil && slices.ContainsFunc(*op.Security, func(r openapi3.SecurityRequirement) bool {
				_, ok := r["enrollment"]
				return ok
			})
			if open || public || own {
				continue
			}
			target := pathParam.ReplaceAllString(path, uuid.NewString())
			rec := e.asToken(token, method, target, "why", nil)
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s %s = %d %s, want 403", method, path, rec.Code, rec.Body.String())
			}
		}
	}
	for _, path := range []string{"/orchestrator/token", "/orchestrator/log/" + uuid.NewString() + "/accept"} {
		expectProblem(t, e.asToken(token, http.MethodPost, path, "why", nil), http.StatusForbidden, gen.SessionRequired)
	}
}

// The script of a host command takes the token of its command and no other.
func TestTheTokenOfTheOrchestratorEnrollsNoHost(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, e.url+"/v1/host-enrollments", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.orchestratorToken())
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", resp.StatusCode)
	}
}

func TestTaskTokensNeedApprovalAndKeepTheirEffectiveValue(t *testing.T) {
	t.Parallel()
	e, project, token := actingEnv(t)
	task := decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "title": "Review", "state": "backlog"}), http.StatusCreated)
	path := "/tasks/" + task.Id.String()
	propose := func() gen.OrchestratorLogEntry {
		t.Helper()
		l := limits(nil, nil)
		l["tokens"] = 10000000
		return decode[gen.OrchestratorLogEntry](t, e.asToken(token, http.MethodPatch, path, "raise", map[string]any{"limits": l}), http.StatusAccepted)
	}
	proposal := propose()
	decode[gen.OrchestratorLogEntry](t, e.decide(proposal.Id, "decline", map[string]any{"comment": "Keep the default."}), http.StatusOK)
	if got := e.getTask(task.Id); *got.LimitsEffective.Tokens != 9000000 {
		t.Fatal("decline changed allowance")
	}
	proposal = propose()
	e.exec("UPDATE settings SET task_limit_tokens=9500000")
	expectProblem(t, e.decide(proposal.Id, "accept", nil), http.StatusConflict, gen.Conflict)
	e.exec("UPDATE settings SET task_limit_tokens=NULL")
	accepted := decode[gen.OrchestratorLogEntry](t, e.decide(proposal.Id, "accept", nil), http.StatusOK)
	if got := e.getTask(task.Id); *got.LimitsEffective.Tokens != 10000000 {
		t.Fatal("raise not applied")
	}
	decode[gen.OrchestratorLogEntry](t, e.decide(accepted.Id, "take-back", nil), http.StatusOK)
	if got := e.getTask(task.Id); *got.LimitsEffective.Tokens != 9000000 {
		t.Fatal("take-back did not restore inheritance")
	}
}
