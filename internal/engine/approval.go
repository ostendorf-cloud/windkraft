// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"fmt"
	"slices"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// A judging step, an agent step with the flag independent, keeps its approval
// while the hand-written diff of the branch stays the same. The runner computes
// the identity of that diff. No result of an agent says anything about it. An
// identity that is missing never matches, so the step runs again.

// judges reports whether a step judges the work of others.
func judges(s gen.Step) bool {
	return s.Type == gen.StepTypeAgent && s.Agent != nil && s.Agent.Independent != nil && *s.Agent.Independent
}

// forward reports whether an outcome of the step at idx that points to "to"
// goes on in the workflow: to a later step or to done.
func (d *decision) forward(idx int, to string) bool {
	next, ok := EffectiveNext(d.steps, idx, to, d.t.CreatedBy)
	return ok && (next == -1 || next > idx)
}

// recordApproval keeps the approval of the judging step at idx when its outcome
// goes forward and the run has an identity. Any other end drops the approval.
func (d *decision) recordApproval(idx int, outcome string) {
	s := d.steps[idx]
	if d.c.DiffIdentity == "" || !d.forward(idx, outcomeTo(s, outcome)) {
		delete(d.t.Approvals, s.Key)
		return
	}
	d.t.Approvals[s.Key] = Approval{Identity: d.c.DiffIdentity, Outcome: outcome}
	d.dropBypassed(idx, outcomeTo(s, outcome))
}

// dropBypassed drops the approvals of another diff from the judging steps that
// an outcome of the step at idx leads past. The workflow lets this diff pass
// without them, so their older approvals must not outdate it.
func (d *decision) dropBypassed(idx int, to string) {
	next, _ := EffectiveNext(d.steps, idx, to, d.t.CreatedBy)
	if next < 0 {
		next = len(d.steps) // The outcome leads to done.
	}
	for _, s := range d.steps[idx+1 : next] {
		if judges(s) && d.t.Approvals[s.Key].Identity != d.c.DiffIdentity {
			delete(d.t.Approvals, s.Key)
		}
	}
}

// recordReviewed keeps what the judging step at idx saw when it goes forward to
// "to", or asks only for a rebase. A finding, and a run without a pushed commit,
// drop it.
func (d *decision) recordReviewed(idx int, to string) {
	key := d.steps[idx].Key
	if d.c.PushedCommit == "" || (d.c.ReturnReason != string(gen.AgentReturnReasonConflict) && !d.forward(idx, to)) {
		delete(d.t.Reviewed, key)
		return
	}
	d.t.Reviewed[key] = Reviewed{Commit: d.c.PushedCommit, Change: d.c.ChangeIdentity}
}

// keepApproval skips the judging step at idx, on which the task just arrived,
// when it approved the same diff as the run that just ended has. The visit is
// not counted and the task follows the outcome the step gave. It reports
// whether it skipped the step.
func (d *decision) keepApproval(idx int) bool {
	s := d.steps[idx]
	a, ok := d.t.Approvals[s.Key]
	if !ok || !judges(s) || d.c.DiffIdentity == "" || a.Identity != d.c.DiffIdentity {
		return false
	}
	// A changed workflow may have dropped the outcome or turned it back.
	if !hasOutcome(s, a.Outcome) || !d.forward(idx, outcomeTo(s, a.Outcome)) {
		return false
	}
	d.setState(StateActive)
	d.t.AttentionReason, d.t.AttentionDetail, d.t.AttentionAt = nil, nil, nil
	d.t.PassedOnReason, d.t.PersonReason, d.t.AttentionLevel = nil, nil, nil
	d.t.StepStatus = nil
	d.stepNote(s, CodeApprovalKept, fmt.Sprintf("%s keeps its approval: the hand-written change of the branch is unchanged.", s.Name))
	d.follow(idx, outcomeTo(s, a.Outcome))
	return true
}

// outdatedApproval reports whether the step at idx, which judges nothing and
// goes forward, left a diff that an earlier judging step did not approve. It
// returns the first judging step, whether it holds an approval or not: a step
// whose run had no identity has to see the change too.
func (d *decision) outdatedApproval(idx int, to string) (int, bool) {
	if !d.forward(idx, to) {
		return 0, false
	}
	first, outdated := -1, false
	for i, s := range d.steps[:idx] {
		if !judges(s) {
			continue
		}
		if first < 0 {
			first = i
		}
		if a, ok := d.t.Approvals[s.Key]; ok {
			outdated = outdated || d.c.DiffIdentity == "" || a.Identity != d.c.DiffIdentity
		}
	}
	return first, outdated
}

// reviewAgain drops every approval and puts the task on the judging step at
// first, after the step at ended left a diff that was not approved. When a
// judging step stands after ended, this counts a visit and ends an open round.
// Otherwise it counts as a return without visits, like one for a conflict. What
// the steps reviewed stays.
func (d *decision) reviewAgain(first, ended int) {
	s := d.steps[first]
	clear(d.t.Approvals)
	d.leaveStep()
	why := "The hand-written change of the branch, or a line next to it, changed after it was approved. A changed line from the default branch is enough."
	if d.c.DiffIdentity == "" {
		why = "The hand-written change of the branch could not be compared with the approved one."
	}
	d.stepNote(s, CodeApprovalOutdated, fmt.Sprintf("%s It is reviewed again, starting at %s.", why, s.Name))
	none := []gen.Question{}
	d.fx.SetQuestions = &none
	d.t.QuestionCount, d.t.Questions = 0, nil
	d.t.OpenReturn = "" // This move decides how the task goes on.
	if slices.ContainsFunc(d.steps[ended+1:], judges) {
		d.t.ConflictRound = "" // The change is more than a resolved conflict.
		d.enter(first, true)
		return
	}
	if _, ok := d.countReturn(causeOutdated, ended, s); ok {
		d.enter(first, false)
	}
}

// stepNote writes a system comment that names a step, which need not be the one
// the task stands on.
func (d *decision) stepNote(s gen.Step, code, body string) {
	d.fx.Comments = append(d.fx.Comments, NewComment{Kind: "system", Code: code, StepKey: str(s.Key), StepName: str(s.Name), Body: body})
}
