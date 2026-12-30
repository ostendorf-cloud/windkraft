// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// sentBack walks a task of a person to the point where Review asked for a
// change: the Implement step runs again.
func sentBack(t *testing.T) *walker {
	t.Helper()
	return sentBackThen(t, func(*walker) {})
}

// sentBackThen is sentBack with a change between the return and the next run.
func sentBackThen(t *testing.T, beforeRun func(*walker)) *walker {
	t.Helper()
	w := newWalker(t, false)
	w.settle()
	w.agentStep("research", okResult("no_questions"))
	w.agentStep("plan", `{"outcome":"planned","branch":"feat/cursor","comment":"Plan ready.","description":"## Plan"}`)
	w.respond(map[string]any{"outcome": "approve"})
	w.settle()
	w.agentStep("implement", okResult("implemented"))
	w.agentStep("review", `{"outcome":"changes_requested","comment":"The test misses the empty page.","return_reason":"finding"}`)
	beforeRun(w)
	w.settle()
	w.at("implement", "running")
	return w
}

// stepClockBack makes the times and ids of the comments and runs written from
// now on an hour older, as after a step back of the clock of the database. Every
// test has its own database.
func stepClockBack(w *walker) {
	w.t.Helper()
	for _, table := range []string{"comments", "runs"} {
		if _, err := w.e.pool.Exec(w.t.Context(), "ALTER TABLE "+table+
			" ALTER COLUMN id SET DEFAULT uuidv7('-1 hour'), ALTER COLUMN created_at SET DEFAULT now() - interval '1 hour'"); err != nil {
			w.t.Fatalf("step the clock of %s back: %v", table, err)
		}
	}
}

// finishWith ends the running run with a result and the report of the branch.
func (w *walker) finishWith(result string, moved *bool) {
	w.t.Helper()
	zero := 0
	w.finishFrame(engine.RunFinished{ExitCode: &zero, Result: &result, BranchMoved: moved})
}

// finishFrame ends the running run with all that the runner reports.
func (w *walker) finishFrame(fin engine.RunFinished) {
	w.t.Helper()
	start := w.e.hub.lastStart(w.t)
	if err := w.e.run(fin, start.RunID); err != nil {
		w.t.Fatalf("RunFinished: %v", err)
	}
}

func TestTheBriefOfAReturningStepSaysWhyItRunsAgain(t *testing.T) {
	t.Parallel()
	w := sentBack(t)
	brief := w.e.hub.lastStart(t).Brief
	if strings.Count(brief, "The test misses the empty page.") != 1 {
		t.Error("expected a single copy of the finding")
	}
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
		w.agentStep("plan", `{"outcome":"planned","branch":"feat/cursor","comment":"Plan ready.","description":"## Plan"}`)
		w.respond(map[string]any{"outcome": "approve"})
		w.settle()
		w.at("implement", "running")
		w.finishWith(okResult("implemented"), &still)
		w.at("review", "waiting")
	})
}

func TestTheBriefOfARepeatNamesTheContractError(t *testing.T) {
	t.Parallel()
	w := newWalker(t, false)
	w.settle()
	w.at("research", "running")
	if brief := w.e.hub.lastStart(t).Brief; contains2(brief, "Why your last run was not accepted") {
		t.Fatalf("the first brief names a failure:\n%s", brief)
	}
	w.finishWith(`{"outcome":"no_questions","comment":"Done.","new_tasks":[{"title":"T","description":"D","priority":"medium"}]}`, nil)
	w.at("research", "waiting")
	w.e.tick()
	w.at("research", "running")
	brief := w.e.hub.lastStart(t).Brief
	want := "# Why your last run was not accepted\n<<<\nThe result does not match the contract: new_tasks[0].priority (invalid_format).\n>>>"
	if !contains2(brief, want) {
		t.Errorf("the brief of the repeat lacks %q:\n%s", want, brief)
	}
}

// A run that pushed a change and was then refused counts for the runs after it:
// the repeat starts on the fix and has nothing left to commit.
func TestAPushedChangeOfARefusedRunCountsForTheRepeat(t *testing.T) {
	t.Parallel()
	yes, no, zero := true, false, 0
	unknown, valid := okResult("no_such_outcome"), okResult("implemented")
	title := "the pull request title breaks the rule"
	refused := engine.RunFinished{ExitCode: &zero, Result: &unknown, BranchMoved: &yes, Pushed: &yes, MovedTipPushed: &yes}
	still := engine.RunFinished{ExitCode: &zero, Result: &valid, BranchMoved: &no, Pushed: &yes, MovedTipPushed: &no}

	// repeat ends the next run of the step without a new commit.
	repeat := func(w *walker) {
		w.t.Helper()
		w.e.tick()
		w.at("implement", "running")
		w.finishFrame(still)
	}

	// The clock steps back after the return and before the next run.
	for _, clock := range []struct {
		name      string
		beforeRun func(*walker)
	}{
		{"", func(*walker) {}},
		{", after the clock stepped back", stepClockBack},
	} {
		for _, tt := range []struct {
			name  string
			first engine.RunFinished
		}{
			{"an unknown outcome", refused},
			{"a frame without a result, as after a bad title", engine.RunFinished{ExitCode: &zero, Error: &title, BranchMoved: &yes, Pushed: &yes, MovedTipPushed: &yes}},
			{"an interrupted run", engine.RunFinished{Interrupted: true, BranchMoved: &yes, Pushed: &yes, MovedTipPushed: &yes}},
		} {
			t.Run(tt.name+clock.name, func(t *testing.T) {
				t.Parallel()
				w := sentBackThen(t, clock.beforeRun)
				w.finishFrame(tt.first)
				repeat(w)
				w.at("review", "waiting")
			})
		}

		t.Run("a retry of a person after two refused runs"+clock.name, func(t *testing.T) {
			t.Parallel()
			w := sentBackThen(t, clock.beforeRun)
			w.finishFrame(refused)
			w.e.tick()
			bad := refused
			bad.BranchMoved, bad.MovedTipPushed = &no, &no
			w.finishFrame(bad)
			if got := w.e.getTask(w.task); got.State != gen.TaskState("needs_attention") {
				t.Fatalf("after two refused runs: %+v", got)
			}
			decode[gen.Task](t, w.e.do(http.MethodPost, "/tasks/"+w.task.String()+"/retry", nil), http.StatusOK)
			repeat(w)
			w.at("review", "waiting")
		})
	}

	t.Run("a tip that did not reach the remote does not count", func(t *testing.T) {
		t.Parallel()
		w := sentBack(t)
		lost := refused
		// The branch is on the remote from an earlier run, the new tip is not.
		lost.MovedTipPushed = &no
		w.finishFrame(lost)
		repeat(w)
		got := w.e.getTask(w.task)
		if got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason("run_failed") {
			t.Errorf("task = %+v", got)
		}
	})

	// The clock steps back while the run with the change is running, so the
	// next return is older than that run by the clock.
	for _, clock := range []struct {
		name      string
		duringRun func(*walker)
	}{
		{"", func(*walker) {}},
		{", after the clock stepped back", stepClockBack},
	} {
		t.Run("a change from before the last return does not count"+clock.name, func(t *testing.T) {
			t.Parallel()
			w := sentBack(t)
			clock.duringRun(w)
			fixed := refused
			fixed.Result = &valid
			w.finishFrame(fixed)
			w.agentStep("review", `{"outcome":"changes_requested","comment":"Still no test of the empty page.","return_reason":"finding"}`)
			w.settle()
			w.at("implement", "running")
			w.finishFrame(still)
			w.at("implement", "waiting")
		})
	}
}

// A retry after a blocked run names the person and their comment, and shows the
// finding the step has not dealt with yet.
func TestTheBriefAfterARetryNamesThePersonAndKeepsTheFinding(t *testing.T) {
	t.Parallel()
	w := sentBack(t)
	still := false
	w.finishWith(`{"outcome":"blocked","comment":"The host has no access."}`, &still)
	w.e.do(http.MethodPost, "/tasks/"+w.task.String()+"/comments", map[string]any{"body": "The access is there now."})
	decode[gen.Task](t, w.e.do(http.MethodPost, "/tasks/"+w.task.String()+"/retry", nil), http.StatusOK)
	w.settle()
	w.at("implement", "running")
	brief := w.e.hub.lastStart(t).Brief
	_, section, _ := strings.Cut(brief, "# Why this step runs again")
	section, _, _ = strings.Cut(section, "# Earlier results")
	for _, want := range []string{
		"tester chose Retry for the step Implement", "The access is there now.",
		"The step Review sent the task back with the outcome `changes_requested`", "The test misses the empty page.",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the section lacks %q:\n%s", want, brief)
		}
	}
	// The retry took the finding out of the check of a moved branch, as before.
	w.finishWith(okResult("implemented"), &still)
	w.at("review", "waiting")
}

// A result that only fills the file of an unfinished review names no reason:
// it does not send the task back.
func TestAReturnWithoutAReasonIsNotAccepted(t *testing.T) {
	t.Parallel()
	reviewing := func(t *testing.T) *walker {
		t.Helper()
		w := newWalker(t, false)
		w.settle()
		w.agentStep("research", okResult("no_questions"))
		w.agentStep("plan", `{"outcome":"planned","branch":"feat/cursor","comment":"Plan ready.","description":"## Plan"}`)
		w.respond(map[string]any{"outcome": "approve"})
		w.settle()
		w.agentStep("implement", okResult("implemented"))
		w.at("review", "waiting")
		w.e.tick()
		w.at("review", "running")
		return w
	}
	const provisional = `{"outcome":"changes_requested","comment":"The review did not finish."}`
	// refused checks that the last run failed for the missing reason and that
	// the task did not leave Review.
	refused := func(t *testing.T, w *walker, run uuid.UUID) {
		t.Helper()
		var failure, detail string
		if err := w.e.pool.QueryRow(t.Context(), "SELECT failure, failure_detail FROM runs WHERE id = $1", run).Scan(&failure, &detail); err != nil || failure != "invalid_result" {
			t.Fatalf("failure = %q, %v", failure, err)
		}
		if !contains2(detail, "needs the field return_reason") {
			t.Errorf("detail = %q", detail)
		}
	}

	for name, result := range map[string]string{
		"a missing reason": provisional,
		"an unknown value": `{"outcome":"changes_requested","comment":"The review did not finish.","return_reason":"timeout"}`,
	} {
		t.Run(name+" repeats the step", func(t *testing.T) {
			t.Parallel()
			w := reviewing(t)
			run := w.e.hub.lastStart(t).RunID
			w.finishWith(result, nil)
			refused(t, w, run)
			w.at("review", "waiting")

			w.e.tick()
			w.at("review", "running")
			if brief := w.e.hub.lastStart(t).Brief; !contains2(brief, "# Why your last run was not accepted") || !contains2(brief, "needs the field return_reason") {
				t.Errorf("the brief of the repeat lacks the refusal:\n%s", brief)
			}
			w.finishWith(`{"outcome":"changes_requested","comment":"The test misses the empty page.","return_reason":"finding"}`, nil)
			w.at("implement", "waiting")
		})
	}
	t.Run("a second refusal needs attention", func(t *testing.T) {
		t.Parallel()
		w := reviewing(t)
		w.finishWith(provisional, nil)
		w.e.tick()
		run := w.e.hub.lastStart(t).RunID
		w.finishWith(provisional, nil)
		refused(t, w, run)
		got := w.e.getTask(w.task)
		if got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason("run_failed") {
			t.Errorf("task = %+v", got)
		}
	})
}
