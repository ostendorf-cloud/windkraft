// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/activity"
	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// orchestratedApproval walks a task of an agent to the approval of its triage,
// which the orchestrator has to give.
func orchestratedApproval(t *testing.T) (*alarmEnv, *walker) {
	t.Helper()
	e := newAlarmEnv(t, 0)
	w := walkerOn(t, e.schedEnv, true)
	w.e.orchestratorToken()
	w.agentStep("triage", okResult("judged"))
	w.at("triage_approval", "waiting_for_person")
	return e, w
}

func TestAWaitForTheOrchestratorIsNotObserved(t *testing.T) {
	t.Parallel()
	e, w := orchestratedApproval(t)
	e.apply(w.task, engine.Command{Kind: engine.CmdCancel})
	if _, _, persons := e.obs.snapshot(); len(persons) != 0 {
		t.Errorf("persons = %v, want none", persons)
	}
}

func TestAPersonWaitCountsFromWhenTheRequestWasPassedOn(t *testing.T) {
	t.Parallel()
	e, w := orchestratedApproval(t)
	decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+w.task.String()+"/pass-on", map[string]any{"reason": "Yours."}), http.StatusOK)
	// The request was opened 15 minutes ago and passed on after 10 of them.
	e.exec(`UPDATE human_requests SET created_at = now() - interval '15 minutes' WHERE task_id = $1 AND closed_at IS NULL`, w.task)
	e.exec(`UPDATE task_stays SET started_at = now() - interval '15 minutes', ended_at = now() - interval '5 minutes'
		WHERE task_id = $1 AND step_status = 'waiting_for_person' AND audience = 'orchestrator'`, w.task)
	e.exec(`UPDATE task_stays SET started_at = now() - interval '5 minutes' WHERE task_id = $1 AND audience = 'person' AND ended_at IS NULL`, w.task)
	w.respond(map[string]any{"outcome": "approve"})

	_, _, persons := e.obs.snapshot()
	waits, _ := e.obs.observed()
	if !slices.Equal(persons, []string{"answered"}) || len(waits) != 1 || waits[0] < 5*time.Minute || waits[0] > 6*time.Minute {
		t.Errorf("persons = %v, waits = %v, want one answered wait of 5 minutes", persons, waits)
	}
}

// Every return counts once with its reason, as Activity counts it, and nothing
// else does.
func TestReworkRoundsAreObservedWithTheirReason(t *testing.T) {
	t.Parallel()
	e := newAlarmEnv(t, 0)
	w := walkerOn(t, e.schedEnv, false)
	w.settle()
	w.agentStep("research", okResult("no_questions"))
	w.agentStep("plan", `{"outcome":"planned","branch":"feat/cursor","comment":"Plan ready.","description":"## Plan"}`)
	// A person who rejects a plan gives a response, which is no rework round.
	w.respond(map[string]any{"outcome": "reject", "comment": "Smaller."})
	w.agentStep("plan", `{"outcome":"planned","branch":"feat/cursor","comment":"Plan ready.","description":"## Plan 2"}`)
	w.respond(map[string]any{"outcome": "approve"})
	toCI := func() {
		t.Helper()
		w.agentStep("implement", okResult("implemented"))
		w.agentStep("review", okResult("approved"))
		w.agentStep("security", okResult("approved"))
		w.agentStep("open_pr", `{"outcome":"opened","comment":"Opened.","pull_request_url":"https://github.com/example/shop/pull/12"}`)
	}
	w.agentStep("implement", okResult("implemented"))
	w.agentStep("review", `{"outcome":"changes_requested","comment":"A test is missing.","return_reason":"finding"}`)
	w.agentStep("implement", okResult("implemented"))
	w.agentStep("review", `{"outcome":"changes_requested","comment":"Rebase.","return_reason":"conflict"}`)
	toCI()
	w.settle()
	w.at("ci", "checking")
	hub := w.e.hub
	hub.mu.Lock()
	last := hub.checks[len(hub.checks)-1]
	hub.mu.Unlock()
	if err := w.e.checkFinished(last.CheckID, "failed", wire.CheckDetailFailed+"lint"); err != nil {
		t.Fatalf("CheckFinished: %v", err)
	}
	toCI()
	w.conflict("ci")
	w.agentStep("implement", okResult("blocked"))

	_, got := e.obs.observed()
	if want := []string{"finding", "conflict", "red_check", "conflict"}; !slices.Equal(got, want) {
		t.Errorf("returns = %v, want %v", got, want)
	}
	counted := map[string]int64{}
	for _, reason := range got {
		counted[reason]++
	}
	review, err := activity.New(e.pool, 0).Review(t.Context(), time.Now().Add(-time.Hour), time.Now().Add(time.Hour), nil)
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if !maps.Equal(counted, review.Returns) {
		t.Errorf("observed %v, Activity counts %v", counted, review.Returns)
	}
}

// A step of an own workflow can send a task back without saying why.
func TestAReturnWithoutAReasonIsObservedAsNotRecorded(t *testing.T) {
	t.Parallel()
	e := newAlarmEnv(t, 0)
	look := agentStep("look")
	look["outcomes"] = []map[string]any{{"key": "fine", "to": "next"}, {"key": "redo", "to": "build"}}
	flow := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "own", "steps": []map[string]any{agentStep("build"), look}}), http.StatusCreated)
	project := e.project("shop", flow.Id)
	e.runnerOf("r1", "personal", 1, true)
	_, build := e.running(project.Id)
	e.finishRun(build.RunID, okResult("ok"))
	e.tick()
	e.finishRun(e.hub.lastStart(t).RunID, okResult("redo"))

	if _, got := e.obs.observed(); !slices.Equal(got, []string{"not_recorded"}) {
		t.Errorf("returns = %v, want [not_recorded]", got)
	}
}
