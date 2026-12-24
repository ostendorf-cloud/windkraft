// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// NextStep resolves where an outcome of the step at idx leads. skips says
// whether the steps with skip_for_user_tasks are passed over. The index is -1
// for done (also past the last step) and -2 for canceled. ok is false for a
// step key the workflow lacks.
func NextStep(steps []gen.Step, idx int, to string, skips bool) (int, bool) {
	next := 0
	switch to {
	case "next":
		next = idx + 1
	case "done":
		return -1, true
	case "canceled":
		return -2, true
	default:
		next = slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == to })
		if next < 0 {
			return 0, false
		}
	}
	for skips && next < len(steps) && steps[next].SkipForUserTasks != nil && *steps[next].SkipForUserTasks {
		next++
	}
	if next >= len(steps) {
		return -1, true
	}
	return next, true
}

// SkipsWithoutQuestions reports whether a step is an answers step that ends by
// itself when there are no questions.
func SkipsWithoutQuestions(s gen.Step) bool {
	return s.Type == gen.StepTypeHuman && s.Human != nil && s.Human.Kind == gen.Answers &&
		s.Human.SkipWithoutQuestions != nil && *s.Human.SkipWithoutQuestions
}

// passes reports whether a task can leave the step without waiting and the
// step has one way on: a queue step and an answers step that skips. A judging
// step that keeps its approval passes too, but it normally runs, so it counts
// as a step that waits. The engine limits the steps of one move for that case.
func passes(s gen.Step) bool {
	return s.Type == gen.StepTypeQueue || SkipsWithoutQuestions(s)
}

// validateCircles refuses steps that lead in a circle in which none waits: a
// task in it would never stop. The steps must have passed the other checks of
// ValidateStructure. The way differs between the tasks that skip steps and the
// others, so both are followed. Each circle is reported once, at the first of
// its steps in the order of the workflow.
func validateCircles(steps []gen.Step) []gen.FieldError {
	circles := map[int]string{}
	for _, skips := range []bool{false, true} {
		seen := make([]bool, len(steps))
		for start := range steps {
			var way []int
			i, ok := start, true
			for ok && i >= 0 && !seen[i] && passes(steps[i]) {
				seen[i] = true
				way = append(way, i)
				i, ok = NextStep(steps, i, steps[i].Outcomes[0].To, skips)
			}
			// The way closes a circle when it ends on one of its own steps.
			at := slices.Index(way, i)
			if at < 0 {
				continue
			}
			circle := way[at:]
			first := slices.Index(circle, slices.Min(circle))
			if _, reported := circles[circle[first]]; reported {
				continue
			}
			keys := make([]string, 0, len(circle)+1)
			for n := range len(circle) + 1 {
				keys = append(keys, steps[circle[(first+n)%len(circle)]].Key)
			}
			circles[circle[first]] = strings.Join(keys, " → ")
		}
	}

	var errs []gen.FieldError
	for i := range steps {
		if way, ok := circles[i]; ok {
			errs = append(errs, problem.FieldWithDetail(fmt.Sprintf("steps[%d].outcomes[0].to", i), gen.StepCycle, way))
		}
	}
	return errs
}
