// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

const (
	changeA = "v1:cccc"
	changeB = "v1:dddd"
	commitA = "1111111111111111111111111111111111111111"
	commitB = "2222222222222222222222222222222222222222"
)

// reporting walks to Open PR with a runner that says what changed.
func reporting(t *testing.T) *conflictWalk {
	t.Helper()
	w := &conflictWalk{approvals: newApprovals(t), steps: judged()}
	w.change, w.commit = changeA, commitA
	w.run("implement", "implemented", diffA)
	w.run("review", "approved", diffA)
	w.run("security", "approved", diffA)
	w.at("open_pr", "waiting")
	return w
}

// reportingCI walks to the CI check with such a runner.
func reportingCI(t *testing.T) *conflictWalk {
	t.Helper()
	w := reporting(t)
	w.steps = append(w.steps, check("merge", gen.MergePullRequest, o("ok", "next"), o("failed", "implement")))
	w.run("open_pr", "opened", diffA)
	w.at("ci", "checking")
	return w
}

// back ends the run of an agent step with an outcome and a return reason.
func (w *conflictWalk) back(step, outcome, reason, identity string) {
	w.t.Helper()
	w.at(step, "waiting")
	w.task.StepStatus, w.task.CurrentRunID = sp("running"), &theRun
	c := cmd(engine.CmdOutcome)
	c.Outcome, c.ReturnReason, c.DiffIdentity = outcome, reason, identity
	c.ChangeIdentity, c.PushedCommit = w.change, w.commit
	w.apply(c)
}

// redAndRepaired lets the CI check fail without a conflict and lets Implement
// leave the diff identity.
func (w *conflictWalk) redAndRepaired(identity string) {
	w.t.Helper()
	w.answer("ci", "failed", false)
	w.run("implement", "implemented", identity)
}

func TestAReturnForAConflictByAJudgingStep(t *testing.T) {
	t.Parallel()
	for _, step := range []string{"review", "security"} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()
			for reason, visits := range map[string]int{"conflict": 1, "finding": 2} {
				w := &conflictWalk{approvals: newApprovals(t), steps: judged()}
				w.run("implement", "implemented", diffA)
				if step == "security" {
					w.run("review", "approved", diffA)
				}
				w.back(step, "changes_requested", reason, diffA)
				w.run("implement", "implemented", diffB)
				w.run("review", "approved", diffB)
				w.run("security", "approved", diffB)
				w.at("open_pr", "waiting")
				if got := w.task.Visits[step]; got != visits {
					t.Errorf("%s: visits of %s = %d, want %d", reason, step, got, visits)
				}
				want := []string{"1/10"}
				if reason == "finding" {
					want = nil
				}
				if diff := cmp.Diff(want, w.returns); diff != "" {
					t.Errorf("%s: conflict_return comments (-want +got):\n%s", reason, diff)
				}
			}
		})
	}
}

func TestNeedsWorkOfOpenPR(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		reason, change string
		visits         int
		returns        map[string]engine.ReturnCounts
	}{
		"a conflict, with another change": {"conflict", changeB, 1, map[string]engine.ReturnCounts{"open_pr": {Conflict: 1}}},
		"a finding, with the same change": {"finding", changeA, 1, map[string]engine.ReturnCounts{"open_pr": {Unchanged: 1}}},
		"a finding, with another change":  {"finding", changeB, 2, nil},
		"no reason, from an older runner": {"", "", 2, nil},
		"no reason, with the same change": {"", changeA, 1, map[string]engine.ReturnCounts{"open_pr": {Unchanged: 1}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := reporting(t)
			w.back("open_pr", "needs_work", tt.reason, diffA)
			w.change = tt.change
			w.run("implement", "implemented", diffB)
			w.run("review", "approved", diffB)
			if w.task.Visits["review"] != tt.visits {
				t.Errorf("visits of review = %d, want %d", w.task.Visits["review"], tt.visits)
			}
			if diff := cmp.Diff(tt.returns, w.task.ConflictReturns, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("returns (-want +got):\n%s", diff)
			}
		})
	}
}

func TestARedCheckCountsByTheChangeOfTheTask(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		change string
		visits int
		round  string
	}{
		"the same change": {changeA, 1, "ci"},
		"another change":  {changeB, 2, ""},
		"no identity":     {"", 2, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := reportingCI(t)
			w.change = tt.change
			w.redAndRepaired(diffB)
			w.at("review", "waiting")
			// Implement is entered while nobody knows how the return counts.
			if w.task.Visits["implement"] != 2 {
				t.Errorf("visits of implement = %d, want 2", w.task.Visits["implement"])
			}
			if w.task.Visits["review"] != tt.visits || w.task.ConflictRound != tt.round || w.task.OpenReturn != "" {
				t.Errorf("visits of review = %d, round = %q, open = %q", w.task.Visits["review"], w.task.ConflictRound, w.task.OpenReturn)
			}
		})
	}
}

func TestARedCheckThatNoRepairTouchesEndsAtTheBound(t *testing.T) {
	t.Parallel()
	w := reportingCI(t)
	for range 10 {
		w.redAndRepaired(diffA)
		w.at("open_pr", "waiting") // Both approvals are kept.
		w.run("open_pr", "opened", diffA)
	}
	w.visits(1, 1)
	if len(w.returns) != 10 || w.returns[9] != "10/10" || !slices.Contains(w.codes, engine.CodeApprovalKept) {
		t.Fatalf("unchanged_return comments = %v, codes = %v", w.returns, w.codes)
	}
	w.redAndRepaired(diffA)
	w.stopped("review")
	if d := w.task.AttentionDetail; d == nil || !strings.Contains(*d, "red check or return without a change of the task: 11 (ci 11)") {
		t.Errorf("detail = %v", d)
	}
}

// A review whose visits are used by one and four returns that only ask for a
// rebase, and two more.
func TestReturnsForARebaseDoNotUseUpTheVisits(t *testing.T) {
	t.Parallel()
	w := reporting(t)
	w.back("open_pr", "needs_work", "conflict", diffA)
	w.run("implement", "implemented", diffB)
	for range 6 {
		w.back("review", "changes_requested", "conflict", diffB)
		w.run("implement", "implemented", diffB)
	}
	w.run("review", "approved", diffB)
	w.at("security", "waiting")
	if w.task.Visits["review"] != 1 {
		t.Errorf("visits of review = %d, want 1", w.task.Visits["review"])
	}
}

func TestFindingsStillStopAtTheSixthEntry(t *testing.T) {
	t.Parallel()
	w := reporting(t)
	w.task.StepKey, w.task.StepStatus = sp("implement"), sp("waiting")
	w.task.Visits["review"] = 0
	for range 5 {
		w.run("implement", "implemented", diffB)
		w.back("review", "changes_requested", "finding", diffB)
	}
	w.run("implement", "implemented", diffB)
	w.stopped("review")
}

func TestTheCausesShareTheBoundAndAreNamed(t *testing.T) {
	t.Parallel()
	w := reporting(t)
	w.steps = append(w.steps, check("merge", gen.MergePullRequest, o("ok", "next"), o("failed", "implement")))
	// Three outdated approvals of Open PR, then three red checks, four conflicts
	// and a fifth conflict of CI.
	for _, identity := range []string{diffB, diffA, diffB} {
		w.outdate(identity)
	}
	w.run("open_pr", "opened", diffB)
	for range 3 {
		w.redAndRepaired(diffB)
		w.run("open_pr", "opened", diffB)
	}
	for range 4 {
		w.answer("ci", "failed", true)
		w.run("implement", "implemented", diffB)
		w.run("open_pr", "opened", diffB)
	}
	w.answer("ci", "failed", true)
	w.stopped("implement")
	want := "The task went back more than 10 times without a change of its own: conflict with the default branch: 5 (ci 5); " +
		"approval outdated by a rebase: 3 (open_pr 3); red check or return without a change of the task: 3 (ci 3). " +
		"Wait until fewer pull requests change the same files, or resolve the conflict or repair the check, then choose Retry."
	if d := w.task.AttentionDetail; d == nil || *d != want {
		t.Errorf("detail = %v, want %s", d, want)
	}
}

func TestTheVisitLimitNamesTheReturnsThatDidNotCount(t *testing.T) {
	t.Parallel()
	w := reportingCI(t)
	w.answer("ci", "failed", true)
	w.run("implement", "implemented", diffA)
	w.run("open_pr", "opened", diffA)
	w.task.Visits["review"] = 5
	w.change = changeB
	w.redAndRepaired(diffB)
	w.stopped("review")
	want := "The step review was entered more than 5 times. Returns that did not count are not part of it: conflict with the default branch: 1 (ci 1)."
	if d := w.task.AttentionDetail; d == nil || *d != want {
		t.Errorf("detail = %v, want %s", d, want)
	}
}

func TestReviewKeepsTheRoundOfALaterCheck(t *testing.T) {
	t.Parallel()
	w := reportingCI(t)
	w.answer("ci", "failed", true)
	w.run("implement", "implemented", diffB)
	w.back("review", "changes_requested", "conflict", diffB)
	if w.task.ConflictRound != "ci" {
		t.Fatalf("round = %q, want ci", w.task.ConflictRound)
	}
	w.run("implement", "implemented", diffB)
	w.run("review", "approved", diffB)
	w.run("security", "approved", diffB)
	w.run("open_pr", "opened", diffB)
	w.visits(1, 1)
}

func TestWhatAStepReviewed(t *testing.T) {
	t.Parallel()
	want := engine.Reviewed{Commit: commitA, Change: changeA}
	w := reporting(t)
	if w.task.Reviewed["review"] != want || w.task.Reviewed["security"] != want {
		t.Fatalf("reviewed = %v", w.task.Reviewed)
	}
	w.commit = commitB
	w.run("open_pr", "opened", diffB)
	w.at("review", "waiting")
	if w.task.Reviewed["review"] != want {
		t.Errorf("an outdated approval changed what was reviewed: %v", w.task.Reviewed)
	}
	w.back("review", "changes_requested", "conflict", diffB)
	if got := w.task.Reviewed["review"].Commit; got != commitB {
		t.Errorf("after a return for a rebase: %q, want %q", got, commitB)
	}
	w.run("implement", "implemented", diffB)
	w.back("review", "changes_requested", "finding", diffB)
	if r, ok := w.task.Reviewed["review"]; ok {
		t.Errorf("after a finding: %v", r)
	}
	w.run("implement", "implemented", diffB)
	w.commit = ""
	w.run("review", "approved", diffB)
	if r, ok := w.task.Reviewed["review"]; ok {
		t.Errorf("without a pushed commit: %v", r)
	}
}

func TestAPersonResetsWhatTheReturnsLeft(t *testing.T) {
	t.Parallel()
	// open is a task with a return that counted, and one that is open.
	open := func(t *testing.T) *conflictWalk {
		t.Helper()
		w := reportingCI(t)
		w.answer("ci", "failed", true)
		w.run("implement", "implemented", diffA)
		w.run("open_pr", "opened", diffA)
		w.answer("ci", "failed", false)
		w.at("implement", "waiting")
		if w.task.OpenReturn != "ci" || len(w.task.ConflictReturns) != 1 {
			t.Fatalf("open = %q, returns = %v", w.task.OpenReturn, w.task.ConflictReturns)
		}
		return w
	}
	attention := func(w *conflictWalk) {
		c := cmd(engine.CmdAttention)
		c.Reason = engine.ReasonStopped
		w.apply(c)
	}
	for _, kind := range []engine.CommandKind{engine.CmdRetry, engine.CmdMove} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			w := open(t)
			attention(w)
			c := cmd(kind)
			c.StepKey = "implement"
			w.apply(c)
			if len(w.task.ConflictReturns) != 0 || w.task.OpenReturn != "ci" {
				t.Errorf("returns = %v, open = %q", w.task.ConflictReturns, w.task.OpenReturn)
			}
		})
	}
	t.Run("move to review", func(t *testing.T) {
		t.Parallel()
		w := open(t)
		attention(w)
		c := cmd(engine.CmdMove)
		c.StepKey = "review"
		w.apply(c)
		if _, ok := w.task.Reviewed["review"]; ok || w.task.OpenReturn != "" || w.task.Reviewed["security"].Commit == "" {
			t.Errorf("reviewed = %v, open = %q", w.task.Reviewed, w.task.OpenReturn)
		}
		if w.task.ConflictRound != "" {
			t.Errorf("round = %q, want none", w.task.ConflictRound)
		}
		// The repair may have changed the code: Security counts its visit.
		before := w.task.Visits["security"]
		w.run("review", "approved", diffB)
		w.at("security", "waiting")
		if got := w.task.Visits["security"]; got != before+1 {
			t.Errorf("visits of security = %d, want %d", got, before+1)
		}
	})
	t.Run("take back", func(t *testing.T) {
		t.Parallel()
		w := open(t)
		c := cmd(engine.CmdTakeBack)
		c.StepKey, c.Comment = "implement", "Do it another way."
		w.apply(c)
		if w.task.OpenReturn != "" || w.task.ConflictRound != "" {
			t.Errorf("open = %q, round = %q", w.task.OpenReturn, w.task.ConflictRound)
		}
	})
	t.Run("reopen", func(t *testing.T) {
		t.Parallel()
		w := open(t)
		w.apply(cmd(engine.CmdCancel))
		w.apply(cmd(engine.CmdReopen))
		if len(w.task.ConflictReturns) != 0 || w.task.OpenReturn != "" || len(w.task.Reviewed) != 0 || w.task.ConflictRound != "" {
			t.Errorf("returns = %v, open = %q, reviewed = %v, round = %q", w.task.ConflictReturns, w.task.OpenReturn, w.task.Reviewed, w.task.ConflictRound)
		}
	})
}

// planning walks to the CI check of a workflow in which Implement can send the
// task back to a plan.
func planning(t *testing.T) *conflictWalk {
	t.Helper()
	w := &conflictWalk{approvals: newApprovals(t)}
	steps := judged()
	steps[0] = agent("implement", o("implemented", "next"), o("needs_plan", "plan"))
	w.steps = append([]gen.Step{agent("plan", o("planned", "next"))}, steps...)
	w.change, w.commit = changeA, commitA
	w.green(diffA)
	w.at("ci", "checking")
	return w
}

func TestAReturnBeforeTheJudgingStepsIsSettledByThem(t *testing.T) {
	t.Parallel()
	for name, red := range map[string]bool{"in the round of a conflict": false, "after a red check": true} {
		for change, visits := range map[string]int{changeA: 1, changeB: 2} {
			t.Run(name+" "+change, func(t *testing.T) {
				t.Parallel()
				w := planning(t)
				w.answer("ci", "failed", !red)
				w.back("implement", "needs_plan", "finding", diffA)
				w.run("plan", "planned", diffA)
				w.change, w.commit = change, commitB
				w.run("implement", "implemented", diffB)
				w.at("review", "waiting")
				if got := w.task.Visits["review"]; got != visits {
					t.Errorf("visits of review = %d, want %d", got, visits)
				}
				if open := w.task.ConflictRound != ""; open != (change == changeA) || w.task.OpenReturn != "" {
					t.Errorf("round = %q, open = %q", w.task.ConflictRound, w.task.OpenReturn)
				}
			})
		}
	}
}
