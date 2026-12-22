// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// finishIdentified runs the waiting step and ends it with an identity.
func (w *walker) finishIdentified(step, result, identity string) {
	w.t.Helper()
	w.settle()
	w.at(step, "running")
	zero := 0
	start := w.e.hub.lastStart(w.t)
	fin := engine.RunFinished{ExitCode: &zero, Result: &result, DiffIdentity: &identity}
	if err := w.e.svc.Reports().RunFinished(w.t.Context(), start.RunID, fin); err != nil {
		w.t.Fatalf("RunFinished: %v", err)
	}
}

func (w *walker) count(query string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.e.pool.QueryRow(w.t.Context(), query, args...).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// The identity of a run is stored, and an approval survives the load and save
// of the counters between the steps.
func TestAnApprovalIsStoredAndKept(t *testing.T) {
	t.Parallel()
	same := "v1:" + strings.Repeat("a", 64)
	w := newWalker(t, false)
	w.settle()
	w.agentStep("research", okResult("no_questions"))
	w.agentStep("plan", `{"outcome":"planned","comment":"Plan ready.","description":"## Plan"}`)
	w.respond(map[string]any{"outcome": "approve"})
	w.finishIdentified("implement", okResult("implemented"), same)
	w.finishIdentified("review", okResult("approved"), same)
	w.finishIdentified("security", okResult("approved"), same)
	w.finishIdentified("open_pr", okResult("needs_work"), same)
	w.finishIdentified("implement", okResult("implemented"), same)
	w.settle()
	w.at("open_pr", "running")

	if got := w.count("SELECT count(*) FROM runs WHERE diff_identity = $1", same); got != 5 {
		t.Errorf("runs with the identity = %d, want 5", got)
	}
	if got := w.count("SELECT count(*) FROM task_step_counters WHERE task_id = $1 AND approval_identity = $2 AND approval_outcome = 'approved' AND visits = 1", w.task, same); got != 2 {
		t.Errorf("kept approvals = %d, want 2", got)
	}
	if got := w.count("SELECT count(*) FROM comments WHERE task_id = $1 AND code = $2", w.task, engine.CodeApprovalKept); got != 2 {
		t.Errorf("approval_kept comments = %d, want 2", got)
	}
}

// A runner that sends something else than an identity sends none.
func TestAnIdentityOfAnotherFormIsNotStored(t *testing.T) {
	t.Parallel()
	w := newWalker(t, false)
	w.settle()
	w.finishIdentified("research", okResult("no_questions"), "v1:\x00")
	if got := w.count("SELECT count(*) FROM runs WHERE state = 'succeeded' AND diff_identity IS NULL"); got != 1 {
		t.Errorf("succeeded runs without identity = %d, want 1", got)
	}
}
