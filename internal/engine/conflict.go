// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"fmt"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// A check that fails only because the pull request conflicts with the default
// branch starts a conflict round: the steps the task then reaches through an
// outcome count no visit. The round belongs to that check step and ends when
// the step goes forward, or when any step sends the task back for another
// reason. The returns for a conflict have a bound of their own.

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
	d.t.ConflictReturns[s.Key]++
	d.t.ConflictRound = s.Key
	total := 0
	for _, n := range d.t.ConflictReturns {
		total += n
	}
	if total > maxConflictReturns {
		d.t.StepKey = str(d.steps[next].Key)
		d.setState(StateActive) // so attention accepts it
		_ = d.attention(ReasonVisitLimit, fmt.Sprintf("The pull request conflicted with the default branch more than %d times. "+
			"Resolve the conflict or wait until fewer pull requests change the same files, then choose Retry.", maxConflictReturns))
		return false
	}
	// d.t.StepKey is still the check step: the comment belongs to it.
	d.fx.Comments = append(d.fx.Comments, NewComment{
		Kind: "system", Code: CodeConflictReturn, StepKey: str(s.Key), StepName: str(s.Name),
		Body: fmt.Sprintf("%d/%d", total, maxConflictReturns),
	})
	return true
}
