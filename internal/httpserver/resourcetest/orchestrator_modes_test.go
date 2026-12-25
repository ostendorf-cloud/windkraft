// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// acting is a task that waits for one request of the orchestrator.
type acting struct {
	e     *schedEnv
	token string
	// act sends the request.
	act func() *httptest.ResponseRecorder
	// done is the status of the answer when the orchestrator may act alone.
	done int
}

func (e *env) authorityOf(key gen.OrchestratorKey, mode gen.OrchestratorAuthorityMode) {
	e.t.Helper()
	decode[gen.Orchestrator](e.t, e.do(http.MethodPatch, "/orchestrator", map[string]any{
		"authority": []map[string]any{{"key": key, "mode": mode}},
	}), http.StatusOK)
}

// toAnswers walks a task of a person to the questions of the research.
func toAnswers(t *testing.T) *walker {
	t.Helper()
	w := newWalker(t, false)
	w.agentStep("research", `{"outcome":"questions","comment":"One question.","questions":[{"id":"q1","title":"Paging","body":"Which kind?","recommended":"cursor"}]}`)
	w.at("answers", "waiting_for_person")
	return w
}

func answered() map[string]any {
	return map[string]any{"outcome": "answered", "answers": []map[string]any{{"question_id": "q1", "answer": "cursor"}}}
}

// toAction starts a task whose first step a person confirms.
func toAction(t *testing.T) *walker {
	t.Helper()
	w := newWalker(t, false)
	flow := decode[gen.Workflow](t, w.e.do(http.MethodPost, "/workflows", map[string]any{"name": "deploy", "steps": []map[string]any{
		{
			"key": "deploy", "name": "Deploy", "type": "human", "human": map[string]any{"kind": "action", "instruction": "Deploy it."},
			"outcomes": []map[string]any{{"key": "done", "to": "build"}},
		},
		agentStep("build"),
	}}), http.StatusCreated)
	project := w.e.project("ops", flow.Id)
	w.task, w.project = w.e.newTask(project.Id, "Deploy").Id, project
	w.settle()
	w.at("deploy", "waiting_for_person")
	return w
}

// actingOn builds the situation and the request of each key of the table.
func actingOn(t *testing.T) map[gen.OrchestratorKey]func() acting {
	t.Helper()
	answer := func(w *walker, body func() map[string]any) acting {
		token := w.e.orchestratorToken()
		return acting{e: w.e, token: token, done: http.StatusOK, act: func() *httptest.ResponseRecorder {
			return w.orchestratorRespond(token, body())
		}}
	}
	approve := func() map[string]any { return map[string]any{"outcome": "approve"} }
	send := func(e *schedEnv, token string, done int, method, path string, body any) acting {
		return acting{e: e, token: token, done: done, act: func() *httptest.ResponseRecorder {
			return e.asToken(token, method, path, "why", body)
		}}
	}
	return map[gen.OrchestratorKey]func() acting{
		gen.KeyTasks: func() acting {
			e, project, token := actingEnv(t)
			return send(e, token, http.StatusCreated, http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "title": "x", "state": "backlog"})
		},
		gen.KeyStartOthers: func() acting {
			e, project, token := actingEnv(t)
			id := decode[gen.Task](t, e.do(http.MethodPost, "/tasks",
				map[string]any{"project_id": project.Id, "title": "x", "state": "backlog"}), http.StatusCreated).Id
			return send(e, token, http.StatusOK, http.MethodPost, "/tasks/"+id.String()+"/activate", nil)
		},
		gen.KeyTriage: func() acting {
			w := newWalker(t, true)
			w.agentStep("triage", okResult("judged"))
			w.settle()
			return answer(w, approve)
		},
		gen.KeyPlan:    func() acting { return answer(toPlanApproval(t), approve) },
		gen.KeyAnswers: func() acting { return answer(toAnswers(t), answered) },
		gen.KeyConfirmAction: func() acting {
			return answer(toAction(t), func() map[string]any { return map[string]any{"outcome": "done"} })
		},
		gen.KeyPassOn: func() acting {
			// Only what waits for the operator is passed on.
			e, project, token := actingEnv(t)
			task := e.task(project.Id, "needs_attention", "build")
			e.exec("UPDATE tasks SET attention_audience = 'orchestrator' WHERE id = $1", task)
			return send(e, token, http.StatusOK, http.MethodPost, "/tasks/"+task.String()+"/pass-on", map[string]any{"reason": "Look at this."})
		},
		gen.KeyHold: func() acting {
			w := toPlanApproval(t)
			return send(w.e, w.e.orchestratorToken(), http.StatusOK, http.MethodPost, "/tasks/"+w.task.String()+"/hold", map[string]any{"reason": "Waits for the release."})
		},
		gen.KeyCancel: func() acting {
			w := toPlanApproval(t)
			return send(w.e, w.e.orchestratorToken(), http.StatusOK, http.MethodPost, "/tasks/"+w.task.String()+"/cancel", nil)
		},
		gen.KeyRuns: func() acting {
			w := newWalker(t, false)
			token := w.e.orchestratorToken()
			w.settle()
			return send(w.e, token, http.StatusOK, http.MethodPost, "/runs/"+w.e.hub.lastStart(t).RunID.String()+"/stop", nil)
		},
		gen.KeyOpinions: func() acting {
			e := newAskingEnv(t, 1)
			return send(e.schedEnv, e.token, http.StatusCreated, http.MethodPost, e.path(), models("alpha", "beta"))
		},
		gen.KeyStepSettings: func() acting {
			e, _, token := actingEnv(t)
			own := e.workflow("own", "build")
			own.Steps[0].Agent.TimeoutSeconds = ptr(120)
			return send(e, token, http.StatusOK, http.MethodPut, "/workflows/"+own.Id.String(),
				gen.WorkflowReplace{Name: own.Name, Steps: own.Steps, Version: own.Version})
		},
		gen.KeyProjects: func() acting {
			e, _, token := actingEnv(t)
			project := e.project("app", e.flowOf(nil).Id)
			return send(e, token, http.StatusOK, http.MethodPatch, "/projects/"+project.Id.String(),
				map[string]any{"workflow_id": e.flowOf(&signStep{kind: "approval"}).Id})
		},
		gen.KeyRunners: func() acting {
			e := newSchedEnv(t)
			runner := e.runnerWith("box", true, capacity{agentType: "claude", account: "a", slots: 2})
			token := e.orchestratorToken()
			body := runnerBodyOf(e.getRunner(runner))
			body.Enabled = false
			return send(e, token, http.StatusOK, http.MethodPut, "/runners/"+runner.String(), body)
		},
		gen.KeyLimits: func() acting {
			w := toPlanApproval(t)
			w.e.exec("UPDATE settings SET task_limit_runs = 10")
			return send(w.e, w.e.orchestratorToken(), http.StatusOK, http.MethodPatch, "/tasks/"+w.task.String(), map[string]any{"limits": limits(20, nil)})
		},
	}
}

func TestEveryKeyInEveryMode(t *testing.T) {
	t.Parallel()
	env := newEnv(t)
	table := decode[gen.Orchestrator](t, env.do(http.MethodGet, "/orchestrator", nil), http.StatusOK).Authority
	for _, row := range table {
		// Only a turn proposes a rule: no route takes it from a token.
		if row.Key == gen.KeyRules {
			continue
		}
		for _, mode := range row.Allowed {
			t.Run(string(row.Key)+"/"+string(mode), func(t *testing.T) {
				t.Parallel()
				build, ok := actingOn(t)[row.Key]
				if !ok {
					t.Fatalf("no case for the key %s", row.Key)
				}
				a := build()
				if !row.Fixed {
					a.e.authorityOf(row.Key, mode)
				}
				rec := a.act()
				status, state := a.done, gen.EntryDone
				switch mode {
				case gen.AuthorityAlone:
				case gen.AuthorityAsk:
					status, state = http.StatusAccepted, gen.EntryProposed
				case gen.AuthorityNever:
					status, state = http.StatusForbidden, gen.EntryRefused
				}
				if rec.Code != status {
					t.Fatalf("status = %d, want %d: %s", rec.Code, status, rec.Body.String())
				}
				got := a.e.entries("")
				if len(got) != 1 || got[0].Key != row.Key || got[0].State != state {
					t.Errorf("entries = %+v, want one of %s that is %s", got, row.Key, state)
				}
			})
		}
	}
}

// The orchestrator never confirms the action of a person by itself.
func TestConfirmingAnActionIsAProposal(t *testing.T) {
	t.Parallel()
	w := toAction(t)
	token := w.e.orchestratorToken()
	entry := decode[gen.OrchestratorLogEntry](t, w.orchestratorRespond(token, map[string]any{"outcome": "done"}), http.StatusAccepted)
	if entry.Key != gen.KeyConfirmAction || entry.State != gen.EntryProposed {
		t.Fatalf("entry = %+v", entry)
	}
	w.settle()
	w.at("deploy", "waiting_for_person")
}

// A proposal that would overwrite what a person changed since stays open.
func TestAStaleProposalIsNotPerformed(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		// propose and change are the bodies of the orchestrator and of the
		// person; restore brings back what the proposal shows.
		method, path             string
		propose, change, restore func(task, other uuid.UUID) any
	}{
		{name: "title", propose: field("title", "Theirs"), change: field("title", "Mine"), restore: field("title", "x")},
		{name: "description", propose: field("description", "Theirs"), change: field("description", "Mine"), restore: field("description", "")},
		{name: "priority", propose: field("priority", "high"), change: field("priority", "low"), restore: field("priority", "normal")},
		{
			name:    "dependencies",
			propose: func(_, other uuid.UUID) any { return map[string]any{"blocked_by": []uuid.UUID{other}} },
			change:  func(_, other uuid.UUID) any { return map[string]any{"blocked_by": []uuid.UUID{other}} },
			restore: field("blocked_by", []uuid.UUID{}),
		},
		{name: "limits", propose: field("limits", limits(20, nil)), change: field("limits", limits(15, nil)), restore: field("limits", limits(nil, nil))},
		{
			name: "target release", method: http.MethodPost, path: "/tasks/target-release",
			propose: release("1.0.0"), change: release("2.0.0"), restore: release(nil),
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e, project, token := actingEnv(t)
			e.exec("UPDATE settings SET task_limit_runs = 10")
			create := func(title string) uuid.UUID {
				return decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "title": title, "state": "backlog"}), http.StatusCreated).Id
			}
			task, other := create("x"), create("y")
			method, path := http.MethodPatch, "/tasks/"+task.String()
			if c.path != "" {
				method, path = c.method, c.path
			}
			if c.name != "limits" {
				e.authorityOf(gen.KeyTasks, gen.AuthorityAsk)
			}
			entry := decode[gen.OrchestratorLogEntry](t, e.asToken(token, method, path, "why", c.propose(task, other)), http.StatusAccepted)
			person := func(body any) {
				if rec := e.do(method, path, body); rec.Code != http.StatusOK {
					t.Fatalf("change of the person: %d %s", rec.Code, rec.Body.String())
				}
			}

			person(c.change(task, other))
			changed := e.getTask(task)
			expectProblem(t, e.decide(entry.Id, "accept", nil), http.StatusConflict, gen.Conflict)
			if got := e.newest(); got.State != gen.EntryProposed {
				t.Errorf("state = %s", got.State)
			}
			if got := e.getTask(task); got.UpdatedAt != changed.UpdatedAt {
				t.Errorf("the task changed: %+v", got)
			}

			person(c.restore(task, other))
			decode[gen.OrchestratorLogEntry](t, e.decide(entry.Id, "accept", nil), http.StatusOK)
		})
	}
}

// The same for what the orchestrator steers: a project and a runner.
func TestAStaleProposalOfASteeringActionIsNotPerformed(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		key  gen.OrchestratorKey
		// steer sets up the proposal and returns what a person changes and
		// what brings back the values the proposal shows.
		steer func(e *schedEnv, token string) (change, restore func())
	}{
		{name: "workflow", key: gen.KeyProjects, steer: func(e *schedEnv, token string) (func(), func()) {
			old, next, theirs := e.flowOf(nil), e.flowOf(nil), e.flowOf(nil)
			project := e.project("app", old.Id)
			e.switchTo(token, project.Id, next.Id)
			person := func(id uuid.UUID) func() {
				return func() {
					decode[gen.Project](e.t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"workflow_id": id}), http.StatusOK)
				}
			}
			return person(theirs.Id), person(old.Id)
		}},
		{name: "priority group", key: gen.KeyProjects, steer: func(e *schedEnv, token string) (func(), func()) {
			project := e.project("app", e.flowOf(nil).Id)
			group := func(name string) uuid.UUID {
				return decode[gen.PriorityGroup](e.t, e.do(http.MethodPost, "/priority-groups", map[string]any{"name": name}), http.StatusCreated).Id
			}
			first, second := group("first"), group("second")
			path := "/projects/" + project.Id.String() + "/priority-group"
			decode[gen.OrchestratorLogEntry](e.t, e.asToken(token, http.MethodPut, path, "why", map[string]any{"priority_group_id": first}), http.StatusAccepted)
			person := func(id any) func() {
				return func() {
					decode[gen.Project](e.t, e.do(http.MethodPut, path, map[string]any{"priority_group_id": id}), http.StatusOK)
				}
			}
			return person(second), person(nil)
		}},
		{name: "runner", key: gen.KeyRunners, steer: func(e *schedEnv, token string) (func(), func()) {
			runner := e.runnerWith("box", true, capacity{agentType: "claude", account: "a", slots: 2})
			if code := e.orchestratorWrite(token, runner, func(w *gen.RunnerWrite) { w.Capacity[0].Slots = 5 }); code != http.StatusAccepted {
				e.t.Fatalf("status = %d", code)
			}
			person := func(slots int) func() {
				return func() {
					body := runnerBodyOf(e.getRunner(runner))
					body.Capacity[0].Slots = slots
					decode[gen.Runner](e.t, e.do(http.MethodPut, "/runners/"+runner.String(), body), http.StatusOK)
				}
			}
			return person(3), person(2)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			token := e.orchestratorToken()
			e.authorityOf(c.key, gen.AuthorityAsk)
			change, restore := c.steer(e, token)
			entry := e.newest()

			change()
			expectProblem(t, e.decide(entry.Id, "accept", nil), http.StatusConflict, gen.Conflict)
			if got := e.newest(); got.State != gen.EntryProposed {
				t.Errorf("state = %s", got.State)
			}
			restore()
			decode[gen.OrchestratorLogEntry](t, e.decide(entry.Id, "accept", nil), http.StatusOK)
		})
	}
}

func field(name string, value any) func(uuid.UUID, uuid.UUID) any {
	return func(uuid.UUID, uuid.UUID) any { return map[string]any{name: value} }
}

func release(version any) func(uuid.UUID, uuid.UUID) any {
	return func(task, _ uuid.UUID) any {
		return map[string]any{"task_ids": []uuid.UUID{task}, "target_release": version}
	}
}

func TestStaleBudgetsAreNotPerformed(t *testing.T) {
	t.Parallel()
	e, _, token := actingEnv(t)
	e.exec("INSERT INTO account_budgets (account, monthly_cost_micros) VALUES ('a', 5000000), ('b', 5000000)")
	entry := decode[gen.OrchestratorLogEntry](t, e.asToken(token, http.MethodPut, "/budgets", "why",
		[]map[string]any{{"account": "a", "monthly_usd": 9}, {"account": "b", "monthly_usd": 5}}), http.StatusAccepted)
	decode[[]gen.Budget](t, e.do(http.MethodPut, "/budgets",
		[]map[string]any{{"account": "a", "monthly_usd": 5}, {"account": "b", "monthly_usd": 1}, {"account": "c", "monthly_usd": 2}}), http.StatusOK)

	expectProblem(t, e.decide(entry.Id, "accept", nil), http.StatusConflict, gen.Conflict)
	got := decode[[]gen.Budget](t, e.do(http.MethodGet, "/budgets", nil), http.StatusOK)
	if len(got) != 3 || *got[0].MonthlyUsd != 5 || *got[1].MonthlyUsd != 1 || *got[2].MonthlyUsd != 2 {
		t.Errorf("budgets = %+v", got)
	}
	if state := e.newest().State; state != gen.EntryProposed {
		t.Errorf("state = %s", state)
	}
	decode[[]gen.Budget](t, e.do(http.MethodPut, "/budgets",
		[]map[string]any{{"account": "a", "monthly_usd": 5}, {"account": "b", "monthly_usd": 5}}), http.StatusOK)
	decode[gen.OrchestratorLogEntry](t, e.decide(entry.Id, "accept", nil), http.StatusOK)
}

func TestAnswersTakenBackLeadToThePlan(t *testing.T) {
	t.Parallel()
	w := toAnswers(t)
	token := w.e.orchestratorToken()
	decode[gen.Task](t, w.orchestratorRespond(token, answered()), http.StatusOK)
	w.settle()
	w.at("plan", "running")

	decode[gen.OrchestratorLogEntry](t, w.e.decide(w.e.newest().Id, "take-back", map[string]any{"comment": "Use offsets."}), http.StatusOK)
	w.settle()
	w.at("plan", "running")
	if len(w.e.hub.stops) != 1 {
		t.Errorf("stopped runs = %d, want 1", len(w.e.hub.stops))
	}
	if start := w.e.hub.lastStart(t); !contains2(start.Brief, "Use offsets.") {
		t.Errorf("the brief lacks the comment of the person:\n%s", start.Brief)
	}
}

func TestDependenciesAndADescriptionAreTakenBack(t *testing.T) {
	t.Parallel()
	e, project, token := actingEnv(t)
	create := func(title string) gen.Task {
		return decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "title": title, "description": "Before.", "state": "backlog"}), http.StatusCreated)
	}
	task, other := create("x"), create("y")
	path := "/tasks/" + task.Id.String()
	takeBack := func(body map[string]any) {
		decode[gen.Task](t, e.asToken(token, http.MethodPatch, path, "why", body), http.StatusOK)
		decode[gen.OrchestratorLogEntry](t, e.decide(e.newest().Id, "take-back", nil), http.StatusOK)
	}

	takeBack(map[string]any{"description": "After."})
	if got := e.getTask(task.Id); got.Description != "Before." {
		t.Errorf("description = %q", got.Description)
	}
	takeBack(map[string]any{"blocked_by": []uuid.UUID{other.Id}})
	if got := e.getTask(task.Id); len(got.BlockedBy) != 0 {
		t.Errorf("blocked by = %+v", got.BlockedBy)
	}
}

func TestTheAccountOfAStepIsTakenBack(t *testing.T) {
	t.Parallel()
	e, _, token := actingEnv(t)
	e.putAccount(e.runnerOf("r2", "second", 1, false), "claude", "second")
	step := agentStep("build")
	step["agent"].(map[string]any)["run"] = map[string]any{"provider": "claude", "model": "sonnet"}
	own := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "own", "steps": []map[string]any{step}}), http.StatusCreated)
	path := "/workflows/" + own.Id.String()
	account := func() *string {
		return decode[gen.Workflow](t, e.do(http.MethodGet, path, nil), http.StatusOK).Steps[0].Agent.Run.Account
	}
	before := account()

	own.Steps[0].Agent.Run.Account = ptr("second")
	decode[gen.Workflow](t, e.asToken(token, http.MethodPut, path, "why", gen.WorkflowReplace{Name: own.Name, Steps: own.Steps, Version: own.Version}), http.StatusOK)
	if got := account(); got == nil || *got != "second" {
		t.Fatalf("account = %v", got)
	}
	decode[gen.OrchestratorLogEntry](t, e.decide(e.newest().Id, "take-back", nil), http.StatusOK)
	if got := account(); (got == nil) != (before == nil) || got != nil && *got != *before {
		t.Errorf("account = %v, want %v", got, before)
	}
}

// What a person does with the orchestrator takes no token of any kind.
func TestNoTokenDoesWhatAPersonDoes(t *testing.T) {
	t.Parallel()
	e, _, token := actingEnv(t)
	tokens := e.withTokens()
	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatalf("GetSpec: %v", err)
	}
	var routes []string
	for path, item := range spec.Paths.Map() {
		for method := range item.Operations() {
			op := item.Operations()[method]
			// A personal token may write a message. The writes of a turn are for
			// the session outside only and have their own test.
			if method == http.MethodGet || !slices.Contains(op.Tags, "orchestrator") ||
				(path == "/orchestrator/messages" && method == http.MethodPost) ||
				(strings.HasPrefix(path, "/orchestrator/turns") && !strings.HasSuffix(path, "/retry")) {
				continue
			}
			routes = append(routes, method+" "+path)
			target := pathParam.ReplaceAllString(path, uuid.NewString())
			var body any
			switch {
			case method == http.MethodPatch && path == "/orchestrator":
				body = map[string]any{"mode": "off"}
			case method == http.MethodPatch:
				body = map[string]any{"enabled": false}
			case path == "/orchestrator/rules":
				body = map[string]any{"text": "x"}
			case path == "/orchestrator/rules/import":
				body = map[string]any{"rules": []any{map[string]any{"text": "x"}}}
			case strings.HasSuffix(path, "/answer"):
				body = map[string]any{"option": 0}
			}
			for name, rec := range map[string]*httptest.ResponseRecorder{
				"wkp": doWith(tokens, personalToken, method, target, body),
				"wkt": doWith(tokens, readToken, method, target, body),
				"wko": e.asToken(token, method, target, "why", body),
			} {
				// The orchestrator proposes a rule.
				if name == "wko" && strings.HasPrefix(path, "/orchestrator/rules") && method != http.MethodDelete && path != "/orchestrator/rules/import" {
					continue
				}
				if rec.Code != http.StatusForbidden {
					t.Errorf("%s %s with %s = %d %s, want 403", method, path, name, rec.Code, rec.Body.String())
					continue
				}
				expectProblem(t, rec, http.StatusForbidden, gen.SessionRequired)
			}
		}
	}
	if len(routes) != 12 {
		t.Errorf("routes for persons = %v, want 12", routes)
	}
}

// A person decides on a proposal, so it names what it mentions.
func TestAnEntryNamesWhatItMentions(t *testing.T) {
	t.Parallel()
	e, project, token := actingEnv(t)
	create := func(title string) gen.Task {
		return decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "title": title, "state": "backlog"}), http.StatusCreated)
	}
	first, second := create("First"), create("Second")
	e.authorityOf(gen.KeyTasks, gen.AuthorityAsk)
	propose := func(method, path string, body any) map[string]string {
		return decode[gen.OrchestratorLogEntry](t, e.asToken(token, method, path, "why", body), http.StatusAccepted).Names
	}
	name := func(task gen.Task) string { return fmt.Sprintf("#%d %s", task.Number, task.Title) }

	got := propose(http.MethodPost, "/tasks/target-release", map[string]any{"task_ids": []uuid.UUID{first.Id, second.Id}, "target_release": "1.0.0"})
	if got[first.Id.String()] != name(first) || got[second.Id.String()] != name(second) {
		t.Errorf("tasks of a release = %v", got)
	}
	got = propose(http.MethodPatch, "/tasks/"+first.Id.String(), map[string]any{"blocked_by": []uuid.UUID{second.Id}})
	if got[second.Id.String()] != name(second) {
		t.Errorf("waits for = %v", got)
	}
	got = propose(http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "title": "x", "state": "backlog"})
	if got[project.Id.String()] != project.Name {
		t.Errorf("project = %v", got)
	}
	runner := e.runnerOf("r2", "second", 1, false)
	e.authorityOf(gen.KeyRuns, gen.AuthorityAsk)
	got = propose(http.MethodPost, "/tasks/"+first.Id.String()+"/rebind", map[string]any{"runner_id": runner})
	if got[runner.String()] != "r2" {
		t.Errorf("runner = %v", got)
	}
	own := e.workflow("own", "build")
	own.Steps[0].Agent.TimeoutSeconds = ptr(120)
	e.authorityOf(gen.KeyStepSettings, gen.AuthorityAsk)
	got = propose(http.MethodPut, "/workflows/"+own.Id.String(), gen.WorkflowReplace{Name: own.Name, Steps: own.Steps, Version: own.Version})
	if got[own.Id.String()] != "own" {
		t.Errorf("workflow = %v", got)
	}
}
