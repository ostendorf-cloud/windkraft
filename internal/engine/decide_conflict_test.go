// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// conflictWalk walks a task through judged with a merge at the end.
type conflictWalk struct {
	*approvals
	steps []gen.Step
	// returns are the bodies of the conflict_return and unchanged_return
	// comments.
	returns []string
}

// atCI walks to the CI check.
func atCI(t *testing.T) *conflictWalk {
	t.Helper()
	w := &conflictWalk{approvals: newApprovals(t), steps: append(judged(),
		check("merge", gen.MergePullRequest, o("ok", "next"), o("failed", "implement")))}
	w.green(diffA)
	w.at("ci", "checking")
	return w
}

func (w *conflictWalk) apply(c engine.Command) {
	w.t.Helper()
	ch := decide(w.t, w.task, w.steps, c)
	w.task = ch.Task
	for _, n := range ch.Effects.Comments {
		w.codes = append(w.codes, n.Code)
		if n.Code == engine.CodeConflictReturn || n.Code == engine.CodeUnchangedReturn {
			w.returns = append(w.returns, n.Body)
		}
	}
}

func (w *conflictWalk) run(step, outcome, identity string) {
	w.t.Helper()
	w.at(step, "waiting")
	w.task.StepStatus, w.task.CurrentRunID = sp("running"), &theRun
	c := cmd(engine.CmdOutcome)
	c.Outcome, c.DiffIdentity = outcome, identity
	c.ChangeIdentity, c.PushedCommit = w.change, w.commit
	w.apply(c)
}

// green walks from Implement through the agent steps to the CI check.
func (w *conflictWalk) green(identity string) {
	w.t.Helper()
	w.run("implement", "implemented", identity)
	w.run("review", "approved", identity)
	w.run("security", "approved", identity)
	w.run("open_pr", "opened", identity)
}

func (w *conflictWalk) answer(step, outcome string, conflict bool) {
	w.t.Helper()
	w.at(step, "checking")
	c := cmd(engine.CmdOutcome)
	c.Outcome, c.Conflict, c.CheckID = outcome, conflict, w.task.PendingCheckID
	w.apply(c)
}

// conflict lets the check report a conflict and walks back to it.
func (w *conflictWalk) conflict(step, identity string) {
	w.t.Helper()
	w.answer(step, "failed", true)
	w.green(identity)
	if step == "merge" {
		w.answer("ci", "ok", false)
	}
	w.at(step, "checking")
}

func (w *conflictWalk) visits(review, security int) {
	w.t.Helper()
	got := []int{w.task.Visits["review"], w.task.Visits["security"]}
	if diff := cmp.Diff([]int{review, security}, got); diff != "" {
		w.t.Errorf("visits of review and security (-want +got):\n%s", diff)
	}
}

func (w *conflictWalk) stopped(step string) {
	w.t.Helper()
	if w.task.State != engine.StateNeedsAttention || w.task.AttentionReason == nil ||
		*w.task.AttentionReason != engine.ReasonVisitLimit || *w.task.StepKey != step {
		w.t.Fatalf("task = %s on %v (%v), want visit_limit on %s", w.task.State, *w.task.StepKey, w.task.AttentionReason, step)
	}
}

func TestAConflictRoundCountsNoVisit(t *testing.T) {
	t.Parallel()
	for _, step := range []string{"ci", "merge"} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()
			w := atCI(t)
			if step == "merge" {
				w.answer("ci", "ok", false)
			}
			w.task.Visits["security"] = 3
			w.conflict(step, diffB)
			w.visits(1, 3)
			if diff := cmp.Diff([]string{"1/10"}, w.returns); diff != "" {
				t.Errorf("conflict_return comments (-want +got):\n%s", diff)
			}
		})
	}
}

func TestARedCheckWithoutTheMarkCounts(t *testing.T) {
	t.Parallel()
	w := atCI(t)
	w.task.Visits["security"] = 3
	w.answer("ci", "failed", false)
	w.run("implement", "implemented", diffB)
	w.run("review", "approved", diffB)
	w.stopped("security")
	if len(w.returns) != 0 {
		t.Errorf("conflict_return comments = %v", w.returns)
	}
}

func TestAnotherReturnEndsTheConflictRound(t *testing.T) {
	t.Parallel()
	t.Run("a finding of review", func(t *testing.T) {
		t.Parallel()
		w := atCI(t)
		w.answer("ci", "failed", true)
		w.run("implement", "implemented", diffB)
		w.run("review", "changes_requested", diffB)
		w.green(diffB)
		w.visits(2, 2)
	})
	t.Run("a red check of the merge round", func(t *testing.T) {
		t.Parallel()
		w := atCI(t)
		w.answer("ci", "ok", false)
		w.answer("merge", "failed", true)
		w.green(diffB)
		w.answer("ci", "failed", false)
		w.green(diffA)
		w.visits(2, 2)
	})
}

// Taking an approval back is a late reject: it ends the round.
func TestTakingBackEndsTheConflictRound(t *testing.T) {
	t.Parallel()
	w := atCI(t)
	w.answer("ci", "failed", true)
	c := cmd(engine.CmdTakeBack)
	c.StepKey, c.Comment = "implement", "Do it another way."
	w.apply(c)
	w.green(diffB)
	w.visits(2, 2)
}

func TestAReturnAfterThePassedCheckCounts(t *testing.T) {
	t.Parallel()
	w := atCI(t)
	w.conflict("ci", diffB)
	w.answer("ci", "ok", false)
	if w.task.ConflictRound != "" {
		t.Errorf("round = %q after the check passed", w.task.ConflictRound)
	}
	w.answer("merge", "failed", false)
	w.green(diffA)
	w.visits(2, 2)
}

// elevenConflicts returns ten times, split over CI and Merge, and an eleventh
// time.
func elevenConflicts(t *testing.T) *conflictWalk {
	t.Helper()
	w := atCI(t)
	w.task.Visits["security"] = 3
	for _, identity := range []string{diffB, diffA, diffB, diffA, diffB} {
		w.conflict("ci", identity)
	}
	w.answer("ci", "ok", false)
	for _, identity := range []string{diffA, diffB, diffA, diffB, diffA} {
		w.conflict("merge", identity)
	}
	w.answer("merge", "failed", true)
	return w
}

func TestTheEleventhConflictReturnStops(t *testing.T) {
	t.Parallel()
	w := elevenConflicts(t)
	w.stopped("implement")
	want := "The task went back more than 10 times without a change of its own: conflict with the default branch: 11 (ci 5, merge 6). " +
		"Wait until fewer pull requests change the same files, or resolve the conflict or repair the check, then choose Retry."
	if d := w.task.AttentionDetail; d == nil || *d != want {
		t.Errorf("detail = %v", d)
	}
	if len(w.returns) != 10 || w.returns[0] != "1/10" || w.returns[9] != "10/10" {
		t.Errorf("conflict_return comments = %v", w.returns)
	}
}

func TestAPersonResetsTheConflictReturns(t *testing.T) {
	t.Parallel()
	for _, kind := range []engine.CommandKind{engine.CmdRetry, engine.CmdMove} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			w := elevenConflicts(t)
			c := cmd(kind)
			c.StepKey = "implement"
			w.apply(c)
			w.green(diffB)
			w.answer("ci", "ok", false)
			w.at("merge", "checking")
			w.visits(1, 3)
			w.returns = nil
			w.answer("merge", "failed", true)
			if !slices.Equal(w.returns, []string{"1/10"}) {
				t.Errorf("conflict_return comments = %v", w.returns)
			}
		})
	}
	t.Run("reopen", func(t *testing.T) {
		t.Parallel()
		w := elevenConflicts(t)
		w.apply(cmd(engine.CmdCancel))
		w.apply(cmd(engine.CmdReopen))
		if len(w.task.ConflictReturns) != 0 || w.task.ConflictRound != "" {
			t.Errorf("returns = %v, round = %q", w.task.ConflictReturns, w.task.ConflictRound)
		}
	})
}

func TestAMarkedFailureThatDoesNotReturnIsNoConflictReturn(t *testing.T) {
	t.Parallel()
	for _, to := range []string{"next", "canceled"} {
		t.Run(to, func(t *testing.T) {
			t.Parallel()
			w := atCI(t)
			ci := slices.IndexFunc(w.steps, func(s gen.Step) bool { return s.Key == "ci" })
			w.steps[ci] = check("ci", gen.WaitForCi, o("ok", "next"), o("failed", to))
			w.answer("ci", "failed", true)
			if len(w.returns) != 0 || len(w.task.ConflictReturns) != 0 || w.task.ConflictRound != "" {
				t.Errorf("returns = %v %v, round = %q", w.returns, w.task.ConflictReturns, w.task.ConflictRound)
			}
		})
	}
}
