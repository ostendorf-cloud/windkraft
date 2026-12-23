// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"slices"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// Move is a task that is to be put on another step.
type Move struct {
	CreatedBy string
	// Questions is how many questions wait for answers.
	Questions int
	// Entry is the step the task started on, when it is not the first one.
	Entry *string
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
	skip := s.Human != nil && s.Human.Kind == gen.Answers &&
		s.Human.SkipWithoutQuestions != nil && *s.Human.SkipWithoutQuestions
	return !skip || m.Questions > 0
}

// reachable returns the steps the outcomes lead to from the step at from, that
// one included. The index len(steps) stands for done. persons says whether the
// way goes on past a step that waits for a person. The step at without is not
// entered.
func (m Move) reachable(steps []gen.Step, from int, persons bool, without int) map[int]bool {
	seen := map[int]bool{}
	todo := []int{from}
	for len(todo) > 0 {
		i := todo[0]
		todo = todo[1:]
		if i == without || seen[i] {
			continue
		}
		seen[i] = true
		if i >= len(steps) || (!persons && m.waitsForPerson(steps[i])) {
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
// asked again, or when no person stands between the start and the target. A
// step that no longer exists allows the last of these only. A target the
// workflow lacks passes nothing: the move itself refuses it.
func (m Move) PassesPerson(steps []gen.Step) bool {
	index := func(key *string) int {
		if key == nil {
			return -1
		}
		return slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == *key })
	}
	// A step the task skips stands for the one after it.
	skip := func(i int) int {
		for i < len(steps) && skippedFor(steps[i], m.CreatedBy) {
			i++
		}
		return i
	}
	to := index(&m.To)
	if to < 0 {
		return false
	}
	to = skip(to)
	from := index(m.From)
	start := skip(max(index(m.Entry), 0))
	if from >= 0 {
		if from == to || m.reachable(steps, from, false, -1)[to] {
			return false
		}
		if m.waitsForPerson(steps[from]) {
			return true
		}
		if m.reachable(steps, start, true, -1)[from] && !m.reachable(steps, start, true, to)[from] {
			return false
		}
	}
	return !m.reachable(steps, start, false, -1)[to]
}
