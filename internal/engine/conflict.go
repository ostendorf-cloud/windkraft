// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// Some returns count no visit: the steps the task then reaches through an
// outcome count none. Such a round starts when a check finds a conflict with
// the default branch, when an agent step sends the task back for one, or when a
// step behind all judging steps, such as Open PR, outdates an approval.
//
// A red check without a conflict, and a step that judges nothing and sends the
// task back without naming one, are open until the repair ends: the next judging
// step starts a round when the change of the task is the one it reviewed, and
// counts visits otherwise.
//
// The round belongs to the step that started it and ends when that step goes
// forward, or when any step sends the task back for another reason. All returns
// without visits have one bound of their own.

// returnCause is why a return counts no visit.
type returnCause int

const (
	causeConflict returnCause = iota
	causeOutdated
	causeUnchanged
)

// conflictRound starts or ends the round for a task that goes from the step at
// idx to the step at next. It reports whether the task goes on: false when the
// bound of returns without visits stopped it.
func (d *decision) conflictRound(idx, next int) bool {
	s := d.steps[idx]
	if next > idx {
		if d.t.ConflictRound == s.Key {
			d.t.ConflictRound = ""
		}
		// A judging step behind the step that returned still has to settle it.
		if d.t.OpenReturn == s.Key && !slices.ContainsFunc(d.steps[idx+1:], judges) {
			d.t.OpenReturn = ""
		}
		return true
	}
	// Only the first move of a command leaves a check or an agent step: a step
	// that lets the task pass at once is a queue or a human step.
	failedCheck := s.Type == gen.StepTypeCheck && d.c.Outcome == "failed"
	agentStep := s.Type == gen.StepTypeAgent
	conflict := failedCheck && d.c.Conflict || agentStep && d.c.ReturnReason == string(gen.AgentReturnReasonConflict)
	switch {
	case conflict:
		d.t.OpenReturn = "" // A conflict counts no visit, whatever the repair changes.
		total, ok := d.countReturn(causeConflict, idx, d.steps[next])
		if !ok {
			return false
		}
		// d.t.StepKey is still the step that returns: the comment belongs to it.
		d.returnNote(s, CodeConflictReturn, total)
	case failedCheck || agentStep && !judges(s):
		d.t.OpenReturn = s.Key
	default:
		d.t.ConflictRound, d.t.OpenReturn = "", ""
	}
	return true
}

// settleReturn decides how the open return counts, as the task reaches the
// judging step s through an outcome. A missing change identity never matches, so
// the return counts visits. It reports whether the task goes on.
func (d *decision) settleReturn(s gen.Step) bool {
	from := d.stepIndex(d.t.OpenReturn)
	d.t.OpenReturn = ""
	if from < 0 || d.c.ChangeIdentity == "" || d.t.Reviewed[s.Key].Change != d.c.ChangeIdentity {
		d.t.ConflictRound = ""
		return true
	}
	total, ok := d.countReturn(causeUnchanged, from, s)
	if ok {
		d.returnNote(d.steps[from], CodeUnchangedReturn, total)
	}
	return ok
}

func (d *decision) returnNote(s gen.Step, code string, total int) {
	d.stepNote(s, code, fmt.Sprintf("%d/%d", total, maxUncountedReturns))
}

// countReturn counts a return without visits that the step at from caused and
// opens its round. A round of a later step, whose check sent the task back,
// keeps its holder. It returns the count over all steps and causes. It reports
// false when the bound stopped the task on the step to.
func (d *decision) countReturn(cause returnCause, from int, to gen.Step) (int, bool) {
	key := d.steps[from].Key
	counts := d.t.ConflictReturns[key]
	switch cause {
	case causeConflict:
		counts.Conflict++
	case causeOutdated:
		counts.Outdated++
	case causeUnchanged:
		counts.Unchanged++
	}
	d.t.ConflictReturns[key] = counts
	if d.stepIndex(d.t.ConflictRound) <= from {
		d.t.ConflictRound = key
	}
	total := 0
	for _, n := range d.t.ConflictReturns {
		total += n.Conflict + n.Outdated + n.Unchanged
	}
	if total <= maxUncountedReturns {
		return total, true
	}
	d.t.StepKey = str(to.Key)
	d.setState(StateActive) // so attention accepts it
	_ = d.attention(ReasonVisitLimit, fmt.Sprintf("The task went back more than %d times without a change of its own: %s. "+
		"Wait until fewer pull requests change the same files, or resolve the conflict or repair the check, then choose Retry.",
		maxUncountedReturns, d.returnCauses()))
	return total, false
}

// returnCauses lists the causes of the returns without visits, each with its
// count and the steps that caused them. It is empty when there is none.
func (d *decision) returnCauses() string {
	// The steps of the workflow in their order, then those it no longer has.
	keys := slices.SortedFunc(maps.Keys(d.t.ConflictReturns), func(a, b string) int {
		i, j := d.stepIndex(a), d.stepIndex(b)
		if i < 0 {
			i = len(d.steps)
		}
		if j < 0 {
			j = len(d.steps)
		}
		if i != j {
			return i - j
		}
		return strings.Compare(a, b)
	})
	var causes []string
	for _, c := range []struct {
		label string
		count func(ReturnCounts) int
	}{
		{"conflict with the default branch", func(n ReturnCounts) int { return n.Conflict }},
		{"approval outdated by a rebase", func(n ReturnCounts) int { return n.Outdated }},
		{"red check or return without a change of the task", func(n ReturnCounts) int { return n.Unchanged }},
	} {
		total := 0
		var steps []string
		for _, key := range keys {
			n := c.count(d.t.ConflictReturns[key])
			if n == 0 {
				continue
			}
			name := key
			if i := d.stepIndex(key); i >= 0 {
				name = d.steps[i].Name
			}
			total += n
			steps = append(steps, fmt.Sprintf("%s %d", name, n))
		}
		if total > 0 {
			causes = append(causes, fmt.Sprintf("%s: %d (%s)", c.label, total, strings.Join(steps, ", ")))
		}
	}
	return strings.Join(causes, "; ")
}
