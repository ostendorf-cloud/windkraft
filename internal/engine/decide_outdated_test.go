// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// outdate lets Open PR leave the diff identity, which the reviews did not
// approve, and walks back to Open PR.
func (w *conflictWalk) outdate(identity string) {
	w.t.Helper()
	w.run("open_pr", "opened", identity)
	w.run("review", "approved", identity)
	w.run("security", "approved", identity)
	w.at("open_pr", "waiting")
}

// atOpenPR walks to Open PR with both approvals for diffA.
func atOpenPR(t *testing.T) *conflictWalk {
	t.Helper()
	w := &conflictWalk{approvals: newApprovals(t), steps: judged()}
	w.run("implement", "implemented", diffA)
	w.run("review", "approved", diffA)
	w.run("security", "approved", diffA)
	w.at("open_pr", "waiting")
	return w
}

func TestAnOutdatedApprovalAfterOpenPRCountsNoVisit(t *testing.T) {
	t.Parallel()
	for name, identity := range map[string]string{"another diff": diffB, "no identity": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := atOpenPR(t)
			w.task.Visits["security"] = 3
			w.outdate(identity)
			w.run("open_pr", "opened", identity)
			w.at("ci", "checking")
			w.visits(1, 3)
			if w.task.Visits["open_pr"] != 1 || w.task.Visits["ci"] != 1 || w.task.ConflictRound != "" {
				t.Errorf("visits = %v, round = %q", w.task.Visits, w.task.ConflictRound)
			}
		})
	}
}

func TestARedCheckAfterTheRoundOfOpenPRCounts(t *testing.T) {
	t.Parallel()
	w := atOpenPR(t)
	w.outdate(diffB)
	w.run("open_pr", "opened", diffB)
	w.answer("ci", "failed", false)
	w.green(diffA)
	w.visits(2, 2)
}

func TestAFindingEndsTheRoundOfOpenPR(t *testing.T) {
	t.Parallel()
	w := atOpenPR(t)
	w.run("open_pr", "opened", diffB)
	w.run("review", "changes_requested", diffB)
	w.green(diffB)
	w.visits(2, 2)
}

func TestOpenPRKeepsTheRoundOfALaterCheck(t *testing.T) {
	t.Parallel()
	w := atCI(t)
	w.answer("ci", "failed", true)
	w.run("implement", "implemented", diffB)
	w.run("review", "approved", diffB)
	w.run("security", "approved", diffB)
	w.outdate(diffA)
	w.run("open_pr", "opened", diffA)
	w.at("ci", "checking")
	w.visits(1, 1)
	if w.task.ConflictRound != "ci" {
		t.Errorf("round = %q, want ci", w.task.ConflictRound)
	}
	want := map[string]engine.ReturnCounts{"ci": {Conflict: 1}, "open_pr": {Outdated: 1}}
	if diff := cmp.Diff(want, w.task.ConflictReturns); diff != "" {
		t.Errorf("returns (-want +got):\n%s", diff)
	}
	w.answer("ci", "ok", false)
	if w.task.ConflictRound != "" {
		t.Errorf("round = %q after the check passed", w.task.ConflictRound)
	}
}

func TestConflictReturnsAndOutdatedApprovalsShareTheBound(t *testing.T) {
	t.Parallel()
	w := atCI(t)
	w.task.Visits["security"] = 3
	for _, identity := range []string{diffB, diffA, diffB, diffA, diffB, diffA, "v1:eeee", diffB} {
		w.conflict("ci", identity)
	}
	w.answer("ci", "failed", true)
	w.run("implement", "implemented", diffA)
	w.run("review", "approved", diffA)
	w.run("security", "approved", diffA)
	w.outdate(diffB)
	w.codes = nil
	w.run("open_pr", "opened", diffA)
	w.stopped("review")
	w.visits(1, 3)
	if !slices.Contains(w.codes, engine.CodeApprovalOutdated) {
		t.Errorf("comments = %v, want %s", w.codes, engine.CodeApprovalOutdated)
	}
	w.apply(cmd(engine.CmdRetry))
	w.run("review", "approved", diffA)
	w.run("security", "approved", diffA)
	w.run("open_pr", "opened", diffA)
	w.at("ci", "checking")
}

// A judging step behind the step that outdated the approval keeps the visit.
func TestAnOutdatedApprovalBeforeAJudgingStepCounts(t *testing.T) {
	t.Parallel()
	w := &conflictWalk{approvals: newApprovals(t), steps: []gen.Step{
		independent(agent("review", o("approved", "next"))),
		agent("implement", o("implemented", "next")),
		independent(agent("security", o("approved", "next"))),
	}}
	w.task.StepKey, w.task.Visits["review"] = sp("review"), 1
	w.run("review", "approved", diffA)
	w.run("implement", "implemented", diffB)
	w.at("review", "waiting")
	if w.task.Visits["review"] != 2 || len(w.task.ConflictReturns) != 0 {
		t.Errorf("visits = %v, returns = %v", w.task.Visits, w.task.ConflictReturns)
	}
}
