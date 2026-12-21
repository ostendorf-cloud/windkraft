// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// sentBack walks a task of a person to the point where Review asked for a
// change: the task waits to run the Implement step again.
func sentBack(t *testing.T) *walker {
	t.Helper()
	w := newWalker(t, false)
	w.settle()
	w.agentStep("research", okResult("no_questions"))
	w.agentStep("plan", `{"outcome":"planned","comment":"Plan ready.","description":"## Plan"}`)
	w.respond(map[string]any{"outcome": "approve"})
	w.settle()
	w.agentStep("implement", okResult("implemented"))
	w.agentStep("review", `{"outcome":"changes_requested","comment":"The test misses the empty page."}`)
	w.settle()
	w.at("implement", "running")
	return w
}

// finishWith ends the running run with a result and the report of the branch.
func (w *walker) finishWith(result string, moved *bool) {
	w.t.Helper()
	zero := 0
	start := w.e.hub.lastStart(w.t)
	fin := engine.RunFinished{ExitCode: &zero, Result: &result, BranchMoved: moved}
	if err := w.e.svc.Reports().RunFinished(w.t.Context(), start.RunID, fin); err != nil {
		w.t.Fatalf("RunFinished: %v", err)
	}
}

func TestTheBriefOfAReturningStepSaysWhyItRunsAgain(t *testing.T) {
	t.Parallel()
	w := sentBack(t)
	brief := w.e.hub.lastStart(t).Brief
	for _, want := range []string{"# Why this step runs again", "The step Review sent the task back with the outcome `changes_requested`", "The test misses the empty page."} {
		if !contains2(brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, brief)
		}
	}
}

func TestAnUnchangedBranchAfterAReturnIsNotAccepted(t *testing.T) {
	t.Parallel()
	moved, still := true, false

	t.Run("not moved fails once, repeats with the reason and then needs attention", func(t *testing.T) {
		t.Parallel()
		w := sentBack(t)
		start := w.e.hub.lastStart(t)
		w.finishWith(okResult("implemented"), &still)

		var failure, detail string
		if err := w.e.pool.QueryRow(t.Context(), "SELECT failure, failure_detail FROM runs WHERE id = $1", start.RunID).Scan(&failure, &detail); err != nil || failure != "invalid_result" {
			t.Fatalf("failure = %q, %v", failure, err)
		}
		if !contains2(detail, "sent the task back with changes_requested") || !contains2(detail, "branch tip did not move") {
			t.Errorf("detail = %q", detail)
		}
		w.at("implement", "waiting")
		var notes int
		if err := w.e.pool.QueryRow(t.Context(), "SELECT count(*) FROM comments WHERE task_id = $1 AND code = $2", w.task, engine.CodeRunRepeated).Scan(&notes); err != nil || notes != 1 {
			t.Errorf("run_repeated notes = %d, %v", notes, err)
		}

		w.e.tick()
		if brief := w.e.hub.lastStart(t).Brief; !contains2(brief, "Your last run was not accepted") || !contains2(brief, "branch tip did not move") {
			t.Errorf("the brief of the repeat lacks the reason:\n%s", brief)
		}
		w.finishWith(okResult("implemented"), &still)
		got := w.e.getTask(w.task)
		if got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason("run_failed") {
			t.Errorf("after the second time: %+v", got)
		}
	})
	t.Run("moved goes to review", func(t *testing.T) {
		t.Parallel()
		w := sentBack(t)
		w.finishWith(okResult("implemented"), &moved)
		w.at("review", "waiting")
	})
	t.Run("not said goes to review", func(t *testing.T) {
		t.Parallel()
		w := sentBack(t)
		w.finishWith(okResult("implemented"), nil)
		w.at("review", "waiting")
	})
	t.Run("blocked needs attention as before", func(t *testing.T) {
		t.Parallel()
		w := sentBack(t)
		w.finishWith(`{"outcome":"blocked","comment":"The finding is wrong."}`, &still)
		got := w.e.getTask(w.task)
		if got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason("agent_blocked") {
			t.Errorf("task = %+v", got)
		}
	})
	t.Run("the first pass of implement is not checked", func(t *testing.T) {
		t.Parallel()
		w := newWalker(t, false)
		w.settle()
		w.agentStep("research", okResult("no_questions"))
		w.agentStep("plan", `{"outcome":"planned","comment":"Plan ready.","description":"## Plan"}`)
		w.respond(map[string]any{"outcome": "approve"})
		w.settle()
		w.at("implement", "running")
		w.finishWith(okResult("implemented"), &still)
		w.at("review", "waiting")
	})
}
