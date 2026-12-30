// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// conflict ends the pending check as a runner does for a conflict with the
// default branch.
func (w *walker) conflict(step string) {
	w.t.Helper()
	w.settle()
	w.at(step, "checking")
	hub := w.e.hub
	hub.mu.Lock()
	last := hub.checks[len(hub.checks)-1]
	hub.mu.Unlock()
	if err := w.e.svc.Reports().CheckFinished(w.t.Context(), last.CheckID, last.Lease, "failed", "The pull request conflicts with its base branch.", true, nil); err != nil {
		w.t.Fatalf("CheckFinished: %v", err)
	}
}

// The count of conflict returns and the open round survive the load and save of
// the counters, so the steps of two rounds count no visit.
func TestConflictRoundsAreStored(t *testing.T) {
	t.Parallel()
	w := newWalker(t, false)
	w.settle()
	w.agentStep("research", okResult("no_questions"))
	w.agentStep("plan", `{"outcome":"planned","branch":"feat/cursor","comment":"Plan ready.","description":"## Plan"}`)
	w.respond(map[string]any{"outcome": "approve"})
	toCI := func() {
		t.Helper()
		w.agentStep("implement", okResult("implemented"))
		w.agentStep("review", okResult("approved"))
		w.agentStep("security", okResult("approved"))
		w.agentStep("open_pr", `{"outcome":"opened","comment":"Opened.","pull_request_url":"https://github.com/example/shop/pull/12"}`)
	}
	toCI()
	w.conflict("ci")
	// A row without a visit keeps the round too.
	w.e.exec("UPDATE task_step_counters SET visits = 0 WHERE task_id = $1 AND step_key = 'ci'", w.task)
	toCI()
	w.conflict("ci")
	toCI()
	w.settle()
	w.at("ci", "checking")

	if got := w.count("SELECT count(*) FROM task_step_counters WHERE task_id = $1 AND step_key = 'ci' AND conflict_returns = 2 AND conflict_round", w.task); got != 1 {
		t.Errorf("rows of ci with two returns and an open round = %d, want 1", got)
	}
	if got := w.count("SELECT count(*) FROM task_step_counters WHERE task_id = $1 AND step_key IN ('review', 'security') AND visits = 1", w.task); got != 2 {
		t.Errorf("judging steps with one visit = %d, want 2", got)
	}
	if got := w.count("SELECT count(*) FROM comments WHERE task_id = $1 AND code = $2", w.task, engine.CodeConflictReturn); got != 2 {
		t.Errorf("conflict_return comments = %d, want 2", got)
	}

	w.check("ci", "wait_for_ci", "ok")
	if got := w.count("SELECT count(*) FROM task_step_counters WHERE task_id = $1 AND conflict_round", w.task); got != 0 {
		t.Errorf("open rounds after CI passed = %d, want 0", got)
	}
}
