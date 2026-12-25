// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// signStep is a step a person answers. Its kind, person_only and
// skip_for_user_tasks say what a switch of the workflow may take away.
type signStep struct {
	kind              string
	personOnly, skips bool
	noQuestionsEnds   bool
}

// flowOf creates a workflow that starts with the step of the person, when there
// is one, and goes on with an agent step.
func (e *schedEnv) flowOf(step *signStep) gen.Workflow {
	e.t.Helper()
	steps := []map[string]any{agentStep("build")}
	if step != nil {
		human := map[string]any{"kind": step.kind}
		outcomes := []map[string]any{{"key": "approve", "to": "next"}, {"key": "reject", "to": "canceled"}}
		if step.kind == "action" {
			human["instruction"] = "Do it."
			outcomes = []map[string]any{{"key": "done", "to": "next"}}
		}
		if step.kind == "answers" {
			human["skip_without_questions"] = step.noQuestionsEnds
			outcomes = []map[string]any{{"key": "answered", "to": "next"}}
		}
		if step.personOnly {
			human["person_only"] = true
		}
		steps = slices.Insert(steps, 0, map[string]any{
			"key": "sign", "name": "Sign off", "type": "human", "human": human,
			"skip_for_user_tasks": step.skips, "outcomes": outcomes,
		})
	}
	return decode[gen.Workflow](e.t, e.do(http.MethodPost, "/workflows", map[string]any{"name": uuid.NewString(), "steps": steps}), http.StatusCreated)
}

// switchTo sends the request of the orchestrator for the workflow of a project.
func (e *schedEnv) switchTo(token string, project, flow uuid.UUID) *gen.OrchestratorLogEntry {
	e.t.Helper()
	rec := e.asToken(token, http.MethodPatch, "/projects/"+project.String(), "why", map[string]any{"workflow_id": flow})
	if rec.Code == http.StatusAccepted {
		entry := decode[gen.OrchestratorLogEntry](e.t, rec, http.StatusAccepted)
		return &entry
	}
	decode[gen.Project](e.t, rec, http.StatusOK)
	return nil
}

func (e *schedEnv) getProject(id uuid.UUID) gen.Project {
	e.t.Helper()
	return decode[gen.Project](e.t, e.do(http.MethodGet, "/projects/"+id.String(), nil), http.StatusOK)
}

func removedSteps(t *testing.T, entry gen.OrchestratorLogEntry) []any {
	t.Helper()
	if entry.Before == nil {
		t.Fatalf("the entry has no values from before: %+v", entry)
	}
	list, _ := (*entry.Before)["removed_person_steps"].([]any)
	return list
}

func TestAWorkflowSwitchWithoutAStepOfAPersonIsAProposal(t *testing.T) {
	t.Parallel()
	approval := signStep{kind: "approval"}
	for _, c := range []struct {
		name     string
		from, to *signStep
		asks     bool
	}{
		{name: "all steps stay", from: &approval, to: &approval},
		{name: "a step more", to: &approval},
		{name: "becomes person only", from: &approval, to: &signStep{kind: "approval", personOnly: true}},
		{name: "lacks the step", from: &approval, asks: true},
		{name: "gains skip_without_questions", from: &signStep{kind: "answers"}, to: &signStep{kind: "answers", noQuestionsEnds: true}, asks: true},
		{name: "another kind", from: &approval, to: &signStep{kind: "action"}, asks: true},
		{name: "loses person_only", from: &signStep{kind: "approval", personOnly: true}, to: &approval, asks: true},
		{name: "gains skip_for_user_tasks", from: &approval, to: &signStep{kind: "approval", skips: true}, asks: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e, _, token := actingEnv(t)
			old, next := e.flowOf(c.from), e.flowOf(c.to)
			project := e.project("app", old.Id)
			e.authorityOf(gen.KeyProjects, gen.AuthorityAlone)

			entry := e.switchTo(token, project.Id, next.Id)
			if (entry != nil) != c.asks {
				t.Fatalf("proposed = %v, want %v", entry != nil, c.asks)
			}
			if !c.asks {
				if got := e.getProject(project.Id).WorkflowId; got != next.Id {
					t.Errorf("workflow = %s", got)
				}
				return
			}
			if got := removedSteps(t, *entry); len(got) != 1 || got[0] != "Sign off" {
				t.Errorf("removed = %v", got)
			}
			if got := e.getProject(project.Id).WorkflowId; got != old.Id {
				t.Errorf("switched before a person accepted: %s", got)
			}
			decode[gen.OrchestratorLogEntry](t, e.decide(entry.Id, "accept", nil), http.StatusOK)
			if got := e.getProject(project.Id).WorkflowId; got != next.Id {
				t.Errorf("workflow after accepting = %s", got)
			}
		})
	}
}

func TestASwitchThatLetsWindkraftMergeIsAProposal(t *testing.T) {
	t.Parallel()
	e, _, token := actingEnv(t)
	ids := map[string]uuid.UUID{}
	for _, w := range decode[gen.WorkflowList](t, e.do(http.MethodGet, "/workflows", nil), http.StatusOK).Items {
		ids[w.Name] = w.Id
	}
	byPerson, byItself := ids[workflow.WaitForMergeWorkflowName], ids[workflow.DefaultWorkflowName]
	project := e.project("app", byPerson)
	e.authorityOf(gen.KeyProjects, gen.AuthorityAlone)

	entry := e.switchTo(token, project.Id, byItself)
	if entry == nil {
		t.Fatal("the switch was not proposed")
	}
	if got := removedSteps(t, *entry); len(got) != 1 || got[0] != "Wait for merge" {
		t.Errorf("removed = %v", got)
	}
	if got, _ := (*entry.Before)["added_merge_steps"].([]any); len(got) != 1 || got[0] != "Merge" {
		t.Errorf("added = %v", got)
	}
	if got := e.getProject(project.Id).WorkflowId; got != byPerson {
		t.Errorf("switched before a person accepted: %s", got)
	}
	decode[gen.OrchestratorLogEntry](t, e.decide(entry.Id, "accept", nil), http.StatusOK)

	// The way back to the merge by a person needs nobody.
	if e.switchTo(token, project.Id, byPerson) != nil {
		t.Error("the switch to the merge by a person was proposed")
	}
}

func TestAWorkflowSwitchSetToNeverIsRefused(t *testing.T) {
	t.Parallel()
	e, _, token := actingEnv(t)
	old, next := e.flowOf(&signStep{kind: "approval"}), e.flowOf(nil)
	project := e.project("app", old.Id)
	e.authorityOf(gen.KeyProjects, gen.AuthorityNever)
	rec := e.asToken(token, http.MethodPatch, "/projects/"+project.Id.String(), "why", map[string]any{"workflow_id": next.Id})
	expectProblem(t, rec, http.StatusForbidden, gen.Forbidden)
	if got := e.newest(); got.State != gen.EntryRefused {
		t.Errorf("state = %s", got.State)
	}
}

func TestAWorkflowThatTakesAwayMoreSinceTheProposalIsNotChosen(t *testing.T) {
	t.Parallel()
	e, _, token := actingEnv(t)
	old := e.flowOf(&signStep{kind: "approval"})
	next := e.flowOf(&signStep{kind: "approval", personOnly: true})
	project := e.project("app", old.Id)
	e.authorityOf(gen.KeyProjects, gen.AuthorityAsk)
	entry := e.switchTo(token, project.Id, next.Id)
	if entry == nil || len(removedSteps(t, *entry)) != 0 {
		t.Fatalf("entry = %+v", entry)
	}
	// The target loses the step a person saw it keep.
	edited := next.Steps[1:]
	decode[gen.Workflow](t, e.do(http.MethodPut, "/workflows/"+next.Id.String(),
		gen.WorkflowReplace{Name: next.Name, Steps: edited, Version: next.Version}), http.StatusOK)

	expectProblem(t, e.decide(entry.Id, "accept", nil), http.StatusConflict, gen.Conflict)
	if got := e.getProject(project.Id).WorkflowId; got != old.Id {
		t.Errorf("workflow = %s", got)
	}
}

func TestAnAcceptedSwitchMovesAWaitingTaskToAttention(t *testing.T) {
	t.Parallel()
	w := toAction(t)
	token := w.e.orchestratorToken()
	next := w.e.flowOf(nil)
	entry := w.e.switchTo(token, w.project.Id, next.Id)
	if entry == nil {
		t.Fatal("the switch was not proposed")
	}
	decode[gen.OrchestratorLogEntry](t, w.e.decide(entry.Id, "accept", nil), http.StatusOK)
	got := w.e.getTask(w.task)
	if got.State != gen.TaskStateNeedsAttention || got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReasonStepMissing {
		t.Errorf("task = %s %v", got.State, got.AttentionReason)
	}
}

func TestTheOrchestratorChangesOnlyNamedFieldsOfAProjectAndARunner(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	flow, other := e.flowOf(nil), e.flowOf(nil)
	project := e.project("app", flow.Id)
	runner := e.runnerWith("box", true, capacity{agentType: "claude", account: "a", slots: 2})
	token := e.orchestratorToken()
	e.authorityOf(gen.KeyProjects, gen.AuthorityAlone)
	e.authorityOf(gen.KeyRunners, gen.AuthorityAlone)
	before, beforeRunner := e.getProject(project.Id), e.getRunner(runner)

	refuse := func(method, path string, body map[string]any) {
		t.Helper()
		expectProblem(t, e.asToken(token, method, path, "why", body), http.StatusForbidden, gen.Forbidden)
	}
	for field, value := range map[string]any{
		"name": "new", "repository_url": "https://github.com/example/other", "default_branch": "dev", "runner_ids": []uuid.UUID{runner},
		"archived": true, "private": false, "default_ask_level": "owner_decisions", "push_rule": map[string]any{"require_signoff": true},
	} {
		refuse(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{field: value})
		refuse(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{field: value, "workflow_id": other.Id})
	}
	whole := func(change func(b map[string]any)) map[string]any {
		b := map[string]any{
			"name": "box", "enabled": true, "read_access": true, "capacity": []map[string]any{{"agent_type": "claude", "slots": 2}},
		}
		change(b)
		return b
	}
	for _, change := range []func(b map[string]any){
		func(b map[string]any) { b["name"] = "other" },
		func(b map[string]any) { b["read_access"] = false },
		func(b map[string]any) { b["priority"] = 5 },
		func(b map[string]any) { b["hours"] = nil },
		func(b map[string]any) {
			b["capacity"] = []map[string]any{{"agent_type": "claude", "slots": 2}, {"agent_type": "codex", "slots": 1}}
		},
		func(b map[string]any) { b["capacity"] = []map[string]any{} },
		func(b map[string]any) {
			b["capacity"] = []map[string]any{{"agent_type": "claude", "slots": 2, "account": "b"}}
		},
		func(b map[string]any) { b["capacity"] = []map[string]any{{"agent_type": "codex", "slots": 2}} },
	} {
		refuse(http.MethodPut, "/runners/"+runner.String(), whole(change))
	}
	// Nothing to change is no action either.
	expectProblem(t, e.asToken(token, http.MethodPut, "/runners/"+runner.String(), "why", whole(func(map[string]any) {})),
		http.StatusConflict, gen.InvalidState)
	expectProblem(t, e.asToken(token, http.MethodPatch, "/projects/"+project.Id.String(), "why", map[string]any{"workflow_id": flow.Id}),
		http.StatusConflict, gen.InvalidState)

	if got := e.entries(""); len(got) != 0 {
		t.Errorf("entries = %+v", got)
	}
	if got := e.getProject(project.Id); got.UpdatedAt != before.UpdatedAt {
		t.Errorf("the project changed: %+v", got)
	}
	if got := e.getRunner(runner); got.UpdatedAt != beforeRunner.UpdatedAt || len(got.Capacity) != 1 || got.Capacity[0].Slots != 2 {
		t.Errorf("the runner changed: %+v", got)
	}
}

func (e *env) getRunner(id uuid.UUID) gen.Runner {
	e.t.Helper()
	return decode[gen.Runner](e.t, e.do(http.MethodGet, "/runners/"+id.String(), nil), http.StatusOK)
}

// runnerBodyOf is the write of the runner as it is, as a client sends it.
func runnerBodyOf(r gen.Runner) gen.RunnerWrite {
	w := gen.RunnerWrite{Name: r.Name, Enabled: r.Enabled, ReadAccess: r.ReadAccess, Capacity: []gen.RunnerCapacity{}}
	for _, c := range r.Capacity {
		w.Capacity = append(w.Capacity, gen.RunnerCapacity{AgentType: c.AgentType, Slots: c.Slots, Account: c.Account})
	}
	return w
}

func (e *env) orchestratorWrite(token string, id uuid.UUID, change func(w *gen.RunnerWrite)) int {
	e.t.Helper()
	w := runnerBodyOf(e.getRunner(id))
	change(&w)
	return e.asToken(token, http.MethodPut, "/runners/"+id.String(), "why", w).Code
}

func slotsByAccount(r gen.Runner) map[string]int {
	out := map[string]int{}
	for _, c := range r.Capacity {
		out[deref(c.Account)] = c.Slots
	}
	return out
}

func TestTheOrchestratorPausesResumesAndSetsSlots(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	runner := e.runnerWith("box", true, capacity{agentType: "claude", account: "a", slots: 2})
	e.exec("INSERT INTO provider_accounts (name, family) VALUES ('b', 'anthropic')")
	e.exec("INSERT INTO runner_capacities (runner_id, agent_type, slots, account, login) VALUES ($1, 'claude', 3, 'b', 'b')", runner)
	token := e.orchestratorToken()
	e.authorityOf(gen.KeyRunners, gen.AuthorityAlone)

	// One of several accounts of a program. The only enabled runner may be paused.
	if code := e.orchestratorWrite(token, runner, func(w *gen.RunnerWrite) {
		w.Enabled = false
		for i := range w.Capacity {
			if deref(w.Capacity[i].Account) == "b" {
				w.Capacity[i].Slots = 0
			}
		}
	}); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	got := e.getRunner(runner)
	if got.Enabled || slotsByAccount(got)["a"] != 2 || slotsByAccount(got)["b"] != 0 {
		t.Errorf("runner = %v %v", got.Enabled, slotsByAccount(got))
	}
	entry := e.newest()
	raw, err := json.Marshal(entry.Request)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"capacity":[{"account":"b","agent_type":"claude","slots":0}],"enabled":false}`; string(raw) != want {
		t.Errorf("request = %s, want only the changed values %s", raw, want)
	}
	if entry.RunnerId == nil || entry.Names[entry.RunnerId.String()] != "box" {
		t.Errorf("entry = %+v", entry)
	}

	decode[gen.OrchestratorLogEntry](t, e.decide(entry.Id, "take-back", nil), http.StatusOK)
	got = e.getRunner(runner)
	if !got.Enabled || slotsByAccount(got)["b"] != 3 {
		t.Errorf("after take back = %v %v", got.Enabled, slotsByAccount(got))
	}
}

func TestASlotChangeGivesACapacityNoAccount(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	runner := e.runnerOf("box", "personal", 1, true)
	e.exec("UPDATE runner_capacities SET account = NULL WHERE runner_id = $1", runner)
	e.exec("DELETE FROM provider_accounts")
	// The family has exactly one account now: a write of a person would take it.
	e.exec("INSERT INTO provider_accounts (name, family) VALUES ('only', 'anthropic')")
	token := e.orchestratorToken()
	e.authorityOf(gen.KeyRunners, gen.AuthorityAlone)

	if code := e.orchestratorWrite(token, runner, func(w *gen.RunnerWrite) { w.Capacity[0].Slots = 4 }); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	got := e.getRunner(runner)
	if len(got.Capacity) != 1 || got.Capacity[0].Slots != 4 || got.Capacity[0].Account != nil {
		t.Errorf("capacity = %+v", got.Capacity)
	}
}

// busyHost gives the runner a managed host with a running operation and returns
// a function that ends it.
func (e *env) busyHost(runner uuid.UUID) func() {
	e.t.Helper()
	host := uuid.New()
	e.exec("INSERT INTO hosts (id, name, runner_id) VALUES ($1, 'pc', $2)", host, runner)
	e.exec("INSERT INTO host_operations (host_id, kind) VALUES ($1, 'update')", host)
	return func() {
		e.exec("UPDATE host_operations SET state = 'succeeded', ended_at = now() WHERE host_id = $1", host)
	}
}

func TestNoPauseOrResumeWhileTheHostOfTheRunnerWorks(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	runner := e.runnerWith("box", true, capacity{agentType: "claude", account: "a", slots: 2})
	token := e.orchestratorToken()
	path := "/runners/" + runner.String()
	pause := func(w *gen.RunnerWrite) { w.Enabled = false }

	// A proposal is checked again when a person accepts it.
	e.authorityOf(gen.KeyRunners, gen.AuthorityAsk)
	if code := e.orchestratorWrite(token, runner, pause); code != http.StatusAccepted {
		t.Fatalf("status = %d", code)
	}
	proposal := e.newest()
	done := e.busyHost(runner)
	expectProblem(t, e.decide(proposal.Id, "accept", nil), http.StatusConflict, gen.InvalidState)
	b := runnerBodyOf(e.getRunner(runner))
	b.Enabled = false
	expectProblem(t, e.asToken(token, http.MethodPut, path, "why", b), http.StatusConflict, gen.InvalidState)
	// Slots are no pause.
	e.authorityOf(gen.KeyRunners, gen.AuthorityAlone)
	if code := e.orchestratorWrite(token, runner, func(w *gen.RunnerWrite) { w.Capacity[0].Slots = 1 }); code != http.StatusOK {
		t.Errorf("slots = %d", code)
	}
	done()
	decode[gen.OrchestratorLogEntry](t, e.decide(proposal.Id, "accept", nil), http.StatusOK)
	if e.getRunner(runner).Enabled {
		t.Fatal("not paused")
	}
	e.exec("UPDATE host_operations SET state = 'running', ended_at = NULL")
	expectProblem(t, e.decide(proposal.Id, "take-back", nil), http.StatusConflict, gen.InvalidState)
}

func TestAProposalOfARunnerKeepsWhatAPersonChangedElsewhere(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	runner := e.runnerWith("box", true, capacity{agentType: "claude", account: "a", slots: 2})
	token := e.orchestratorToken()
	if code := e.orchestratorWrite(token, runner, func(w *gen.RunnerWrite) { w.Capacity[0].Slots = 5 }); code != http.StatusAccepted {
		t.Fatalf("status = %d", code)
	}
	entry := e.newest()
	b := runnerBodyOf(e.getRunner(runner))
	b.Priority = ptr(7)
	decode[gen.Runner](t, e.do(http.MethodPut, "/runners/"+runner.String(), b), http.StatusOK)

	decode[gen.OrchestratorLogEntry](t, e.decide(entry.Id, "accept", nil), http.StatusOK)
	got := e.getRunner(runner)
	if got.Priority != 7 || got.Capacity[0].Slots != 5 {
		t.Errorf("runner = %+v", got)
	}

	// The value changed since the action, so it stays.
	b = runnerBodyOf(got)
	b.Capacity[0].Slots = 9
	decode[gen.Runner](t, e.do(http.MethodPut, "/runners/"+runner.String(), b), http.StatusOK)
	expectProblem(t, e.decide(entry.Id, "take-back", nil), http.StatusConflict, gen.Conflict)

	// A deleted runner has no way back.
	e.exec("UPDATE runners SET deleted_at = now(), enabled = false WHERE id = $1", runner)
	back := e.newest().TakeBack
	if back.Possible || back.Reason == nil || *back.Reason != gen.TakeBackNoWayBack {
		t.Errorf("take back = %+v", back)
	}
}

func TestProjectActionsAreTakenBack(t *testing.T) {
	t.Parallel()
	e, _, token := actingEnv(t)
	old, next := e.flowOf(nil), e.flowOf(nil)
	project := e.project("app", old.Id)
	group := func(name string) uuid.UUID {
		return decode[gen.PriorityGroup](t, e.do(http.MethodPost, "/priority-groups", map[string]any{"name": name}), http.StatusCreated).Id
	}
	first, second := group("first"), group("second")
	path := "/projects/" + project.Id.String() + "/priority-group"
	person := func(id any) {
		t.Helper()
		decode[gen.Project](t, e.do(http.MethodPut, path, map[string]any{"priority_group_id": id}), http.StatusOK)
	}
	move := func(id any) gen.OrchestratorLogEntry {
		t.Helper()
		decode[gen.Project](t, e.asToken(token, http.MethodPut, path, "why", map[string]any{"priority_group_id": id}), http.StatusOK)
		return e.newest()
	}
	groupNow := func() *uuid.UUID { return e.getProject(project.Id).PriorityGroupId }
	takeBack := func(id uuid.UUID, status int) {
		t.Helper()
		if rec := e.decide(id, "take-back", nil); rec.Code != status {
			t.Fatalf("take back = %d, want %d: %s", rec.Code, status, rec.Body.String())
		}
	}
	e.authorityOf(gen.KeyProjects, gen.AuthorityAlone)

	person(first)
	entry := move(second)
	if entry.ProjectId == nil || entry.Names[entry.ProjectId.String()] != "app" ||
		entry.Names[first.String()] != "first" || entry.Names[second.String()] != "second" {
		t.Errorf("names = %+v", entry.Names)
	}
	takeBack(entry.Id, http.StatusOK)
	if got := groupNow(); got == nil || *got != first {
		t.Errorf("group = %v", got)
	}
	entry = move(nil)
	takeBack(entry.Id, http.StatusOK)
	if got := groupNow(); got == nil || *got != first {
		t.Errorf("group = %v", got)
	}
	// Somebody moved it since.
	entry = move(second)
	person(nil)
	takeBack(entry.Id, http.StatusConflict)
	// The group from before is gone.
	person(first)
	entry = move(second)
	if rec := e.do(http.MethodDelete, "/priority-groups/"+first.String(), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", rec.Code)
	}
	takeBack(entry.Id, http.StatusConflict)

	switched := func() gen.OrchestratorLogEntry {
		t.Helper()
		if e.switchTo(token, project.Id, next.Id) != nil {
			t.Fatal("proposed")
		}
		return e.newest()
	}
	entry = switched()
	takeBack(entry.Id, http.StatusOK)
	if got := e.getProject(project.Id).WorkflowId; got != old.Id {
		t.Errorf("workflow = %s", got)
	}
	entry = switched()
	if rec := e.do(http.MethodDelete, "/workflows/"+old.Id.String(), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d: %s", rec.Code, rec.Body.String())
	}
	takeBack(entry.Id, http.StatusConflict)
}

func TestTheOrchestratorReadsPriorityGroupsAndChangesNone(t *testing.T) {
	t.Parallel()
	e, _, token := actingEnv(t)
	id := decode[gen.PriorityGroup](t, e.do(http.MethodPost, "/priority-groups", map[string]any{"name": "one"}), http.StatusCreated).Id
	decode[gen.PriorityGroupList](t, e.asToken(token, http.MethodGet, "/priority-groups", "", nil), http.StatusOK)
	for method, path := range map[string]string{
		http.MethodPost: "/priority-groups", http.MethodPatch: "/priority-groups/" + id.String(), http.MethodDelete: "/priority-groups/" + id.String(),
	} {
		expectProblem(t, e.asToken(token, method, path, "why", map[string]any{"name": "two"}), http.StatusForbidden, gen.Forbidden)
	}
}
