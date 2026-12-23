// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"fmt"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// A check that fails only because the pull request conflicts with the default
// branch starts a conflict round: the steps the task then reaches through an
// outcome count no visit. So does an approval that a step behind all judging
// steps, such as Open PR, outdates. The round belongs to the step that started
// it and ends when that step goes forward, or when any step sends the task back
// for another reason. These returns have a bound of their own, shared by both
// causes.

// conflictRound starts or ends the round for a task that goes from the step at
// idx to the step at next. It reports whether the task goes on: false when the
// bound of conflict returns stopped it.
func (d *decision) conflictRound(idx, next int) bool {
	s := d.steps[idx]
	if next > idx {
		if d.t.ConflictRound == s.Key {
			d.t.ConflictRound = ""
		}
		return true
	}
	// Only the first move of a command leaves a check step: a step that lets
	// the task pass at once is a queue or a human step.
	if !d.c.Conflict || s.Type != gen.StepTypeCheck || d.c.Outcome != "failed" {
		d.t.ConflictRound = ""
		return true
	}
	total, ok := d.countReturn(s.Key, s.Key, d.steps[next])
	if !ok {
		return false
	}
	// d.t.StepKey is still the check step: the comment belongs to it.
	d.fx.Comments = append(d.fx.Comments, NewComment{
		Kind: "system", Code: CodeConflictReturn, StepKey: str(s.Key), StepName: str(s.Name),
		Body: fmt.Sprintf("%d/%d", total, maxConflictReturns),
	})
	return true
}

// countReturn counts a return without visits that the step from caused and
// opens the round of the step holder. It returns the count over all steps. It
// reports false when the bound stopped the task on the step to.
func (d *decision) countReturn(from, holder string, to gen.Step) (int, bool) {
	d.t.ConflictReturns[from]++
	d.t.ConflictRound = holder
	total := 0
	for _, n := range d.t.ConflictReturns {
		total += n
	}
	if total <= maxConflictReturns {
		return total, true
	}
	d.t.StepKey = str(to.Key)
	d.setState(StateActive) // so attention accepts it
	_ = d.attention(ReasonVisitLimit, fmt.Sprintf("The task went back more than %d times because the pull request conflicted with the default branch, "+
		"or because the change was not the approved one after the last review. "+
		"Wait until fewer pull requests change the same files, or resolve the conflict, then choose Retry.", maxConflictReturns))
	return total, false
}
