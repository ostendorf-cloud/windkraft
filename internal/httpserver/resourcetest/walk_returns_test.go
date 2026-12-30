// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// finishReported runs the waiting step and ends it as a runner that says what
// changed and where the branch stands.
func (w *walker) finishReported(step, result, identity, change, commit string) {
	w.t.Helper()
	w.settle()
	w.at(step, "running")
	zero := 0
	fin := engine.RunFinished{ExitCode: &zero, Result: &result, DiffIdentity: &identity, ChangeIdentity: &change, PushedCommit: &commit}
	if err := w.e.run(fin, w.e.hub.lastStart(w.t).RunID); err != nil {
		w.t.Fatalf("RunFinished: %v", err)
	}
}

// What a step reviewed, the open return and the counts survive the load and
// save of the counters, and the brief of a review in a round names both
// commits.
func TestReturnsAreStoredAndTheReviewGetsTheDifference(t *testing.T) {
	t.Parallel()
	identity := func(c string) string { return "v1:" + strings.Repeat(c, 64) }
	approved, rebased, change := identity("a"), identity("b"), identity("c")
	first, second := strings.Repeat("1", 40), strings.Repeat("2", 40)
	const opened = `{"outcome":"opened","comment":"Opened.","pull_request_url":"https://github.com/example/shop/pull/12"}`
	const heading = "# Review the difference only"
	w := newWalker(t, false)
	w.settle()
	w.agentStep("research", okResult("no_questions"))
	w.agentStep("plan", `{"outcome":"planned","branch":"feat/cursor","comment":"Plan ready.","description":"## Plan"}`)
	w.respond(map[string]any{"outcome": "approve"})
	w.finishReported("implement", okResult("implemented"), approved, change, first)
	w.finishReported("review", okResult("approved"), approved, change, first)
	w.finishReported("security", okResult("approved"), approved, change, first)
	w.finishReported("open_pr", opened, approved, change, first)

	// A red check is open until the repair ends.
	w.check("ci", "wait_for_ci", "failed")
	w.settle()
	if got := w.count("SELECT count(*) FROM task_step_counters WHERE task_id = $1 AND step_key = 'ci' AND return_open", w.task); got != 1 {
		t.Fatalf("open returns of ci = %d, want 1", got)
	}
	// A row without a visit keeps what the step reviewed and the open return.
	w.e.exec("UPDATE task_step_counters SET visits = 0 WHERE task_id = $1 AND step_key IN ('ci', 'review')", w.task)
	w.finishReported("implement", okResult("implemented"), rebased, change, second)

	w.settle()
	w.at("review", "running")
	brief := w.e.hub.lastStart(t).Brief
	for _, want := range []string{heading, "at commit `" + first + "`", "now at `" + second + "`", "git range-diff"} {
		if !strings.Contains(brief, want) {
			t.Errorf("the brief of review lacks %q:\n%s", want, brief)
		}
	}
	if got := w.count(`SELECT count(*) FROM task_step_counters WHERE task_id = $1 AND step_key = 'ci'
		AND unchanged_returns = 1 AND conflict_round AND NOT return_open`, w.task); got != 1 {
		t.Errorf("rows of ci with one unchanged return and an open round = %d, want 1", got)
	}
	if got := w.count("SELECT count(*) FROM task_step_counters WHERE task_id = $1 AND reviewed_commit = $2 AND reviewed_change = $3", w.task, first, change); got != 2 {
		t.Errorf("steps with what they reviewed = %d, want 2", got)
	}
	if got := w.count("SELECT count(*) FROM comments WHERE task_id = $1 AND code = $2 AND body = '1/10'", w.task, engine.CodeUnchangedReturn); got != 1 {
		t.Errorf("unchanged_return comments = %d, want 1", got)
	}

	// After a finding nothing was reviewed: the brief has no such section.
	w.finishReported("review", `{"outcome":"changes_requested","comment":"Wrong.","return_reason":"finding"}`, rebased, change, second)
	w.finishReported("implement", okResult("implemented"), approved, change, first)
	w.settle()
	w.at("review", "running")
	if brief := w.e.hub.lastStart(t).Brief; strings.Contains(brief, heading) {
		t.Errorf("the brief after a finding names a difference:\n%s", brief)
	}
}

// Somebody else pushes to the branch while Review runs, and the runner reports
// that commit. Review never stood on it, so nothing is recorded as reviewed and
// the next review is a full one. Security starts on that commit and records it.
func TestAPushDuringAReviewIsNotRecordedAsReviewed(t *testing.T) {
	t.Parallel()
	identity := func(c string) string { return "v1:" + strings.Repeat(c, 64) }
	seen, moved, change := identity("a"), identity("b"), identity("c")
	first, pushed := strings.Repeat("1", 40), strings.Repeat("2", 40)
	const opened = `{"outcome":"opened","comment":"Opened.","pull_request_url":"https://github.com/example/shop/pull/12"}`
	w := newWalker(t, false)
	w.settle()
	w.agentStep("research", okResult("no_questions"))
	w.agentStep("plan", `{"outcome":"planned","branch":"feat/cursor","comment":"Plan ready.","description":"## Plan"}`)
	w.respond(map[string]any{"outcome": "approve"})
	w.finishReported("implement", okResult("implemented"), seen, change, first)
	w.finishReported("review", okResult("approved"), seen, change, pushed)
	reviewed := func(step, commit string) int {
		return w.count("SELECT count(*) FROM task_step_counters WHERE task_id = $1 AND step_key = $2 AND reviewed_commit = $3", w.task, step, commit)
	}
	if got := reviewed("review", pushed); got != 0 {
		t.Errorf("review recorded the commit it never saw")
	}
	w.finishReported("security", okResult("approved"), moved, change, pushed)
	if got := reviewed("security", pushed); got != 1 {
		t.Errorf("security did not record the commit it started on")
	}

	w.finishReported("open_pr", opened, moved, change, pushed)
	w.settle()
	w.at("review", "running")
	if brief := w.e.hub.lastStart(t).Brief; strings.Contains(brief, "# Review the difference only") {
		t.Errorf("review gets the difference to a commit it never saw:\n%s", brief)
	}
}
