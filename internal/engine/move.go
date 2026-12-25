// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"slices"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// Move is a task that is to be put on another step.
type Move struct {
	CreatedBy string
	// Questions is how many questions wait for answers.
	Questions int
	// From is the step the task stands on.
	From *string
	// To is the step it is to be put on.
	To string
}

// waitsForPerson reports whether a task cannot leave this step by itself: a
// human step that is not skipped for it.
func (m Move) waitsForPerson(s gen.Step) bool {
	if s.Type != gen.StepTypeHuman || skippedFor(s, m.CreatedBy) {
		return false
	}
	return !workflow.SkipsWithoutQuestions(s) || m.Questions > 0
}

// reachable returns the steps the outcomes lead to from the step at from, that
// one included. The index len(steps) stands for done. The way does not go on
// past a step that stops names.
func (m Move) reachable(steps []gen.Step, from int, stops func(int) bool) map[int]bool {
	seen := map[int]bool{}
	todo := []int{from}
	for len(todo) > 0 {
		i := todo[0]
		todo = todo[1:]
		if seen[i] {
			continue
		}
		seen[i] = true
		if i >= len(steps) || stops(i) {
			continue
		}
		for _, o := range steps[i].Outcomes {
			switch next, ok := EffectiveNext(steps, i, o.To, m.CreatedBy); {
			case !ok || next == -2:
			case next == -1:
				todo = append(todo, len(steps))
			default:
				todo = append(todo, next)
			}
		}
	}
	return seen
}

// PassesPerson reports whether the move gets the task past a step that waits
// for a person, or takes it away from one. It does not when the outcomes lead
// from the step of the task to the target without a person, when the target is
// a step the task had to pass to get where it is, so every person after it is
// asked again, or when no person stands between the first step and the target.
// A step that no longer exists allows the last of these only. The step a task
// started on does not count: what it skipped then, a move does not skip again. A target the
// workflow lacks passes nothing: the move itself refuses it.
func (m Move) PassesPerson(steps []gen.Step) bool {
	start, from, to := m.places(steps)
	if to < 0 {
		return false
	}
	person := func(i int) bool { return m.waitsForPerson(steps[i]) }
	if from >= 0 {
		if from == to || m.reachable(steps, from, person)[to] {
			return false
		}
		if person(from) {
			return true
		}
		if m.passed(steps, start, from, to) {
			return false
		}
	}
	return !m.reachable(steps, start, person)[to]
}

// PassesPersonOnly reports whether the move gets the task past a step that only
// a signed-in person answers. Unlike PassesPerson, other steps of a person do
// not count, and the task may leave such a step backwards. The outcomes decide,
// not the order of the list.
func (m Move) PassesPersonOnly(steps []gen.Step) bool {
	start, from, to := m.places(steps)
	if to < 0 {
		return false
	}
	personOnly := func(i int) bool { return workflow.PersonOnly(steps[i]) }
	if from >= 0 && (from == to || m.reachable(steps, from, personOnly)[to] || m.passed(steps, start, from, to)) {
		return false
	}
	// The way may go past a step whose approval the task needed to get where
	// it is. A rejection does not count.
	return !m.reachable(steps, start, func(i int) bool {
		return personOnly(i) && (from < 0 || !m.approved(steps, start, from, i))
	})[to]
}

// approved reports whether every way from start to the step at from goes
// through the approval of the step at i.
func (m Move) approved(steps []gen.Step, start, from, i int) bool {
	without := slices.Clone(steps)
	without[i].Outcomes = slices.DeleteFunc(slices.Clone(steps[i].Outcomes), func(o gen.Outcome) bool {
		return o.Key == workflow.ApproveOutcome
	})
	never := func(int) bool { return false }
	return m.reachable(steps, start, never)[from] && !m.reachable(without, start, never)[from]
}

// places returns the first step of the task, the step it stands on and the
// target. A step the task skips stands for the one after it. A step the
// workflow lacks is -1.
func (m Move) places(steps []gen.Step) (start, from, to int) {
	index := func(key string) int {
		return slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == key })
	}
	skip := func(i int) int {
		for i >= 0 && i < len(steps) && skippedFor(steps[i], m.CreatedBy) {
			i++
		}
		return i
	}
	from = -1
	if m.From != nil {
		from = index(*m.From)
	}
	return skip(0), from, skip(index(m.To))
}

// passed reports whether every way from start to the step at from goes past the
// step at i. The step a task stands on is not passed.
func (m Move) passed(steps []gen.Step, start, from, i int) bool {
	return m.reachable(steps, start, func(int) bool { return false })[from] &&
		!m.reachable(steps, start, func(j int) bool { return j == i })[from]
}
