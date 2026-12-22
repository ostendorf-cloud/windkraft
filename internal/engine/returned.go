// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"slices"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
)

// Return is why the current step runs again: the newest result or answer of
// another step whose outcome leads back to this step.
type Return struct {
	Comment  brief.Comment // the result or answer that sent the task back
	FromType gen.StepType  // type of the sending step
	From     gen.Step      // the sending step
	Repeated string        // detail of the newest run_repeated note after it, if any
}

// EarlierTarget returns the step an outcome of the step from leads back to: a
// step that stands before it in the workflow. It is false for every other
// target, also for a step or an outcome the workflow lacks.
func EarlierTarget(steps []gen.Step, from, outcome string) (string, bool) {
	i := slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == from })
	if i < 0 {
		return "", false
	}
	target := outcomeTo(steps[i], outcome)
	if !slices.ContainsFunc(steps[:i], func(s gen.Step) bool { return s.Key == target }) {
		return "", false
	}
	return target, true
}

// returnOf finds why the step stepKey runs again. It reads only the outcome
// targets of the workflow, so a custom workflow works the same.
//
// The newest result or answer that names a step decides. It is a return when
// its step is another step, the step still exists, and its outcome points back
// at stepKey: a target that stands later in the workflow is the forward path,
// also when it names the step by its key.
func returnOf(comments []brief.Comment, steps []gen.Step, stepKey string) (Return, bool) {
	last := -1
	for i := len(comments) - 1; i >= 0; i-- {
		c := comments[i]
		if (c.Kind == "result" || c.Kind == "response") && c.StepKey != "" {
			last = i
			break
		}
	}
	if last < 0 || comments[last].StepKey == stepKey {
		return Return{}, false
	}
	c := comments[last]
	if target, back := EarlierTarget(steps, c.StepKey, c.Outcome); !back || target != stepKey {
		return Return{}, false
	}
	from := slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == c.StepKey })
	r := Return{Comment: c, FromType: steps[from].Type, From: steps[from]}
	for _, n := range comments[last+1:] {
		if n.Kind == "system" && n.Code == CodeRunRepeated && n.StepKey == stepKey {
			r.Repeated = n.Body
		}
	}
	return r, true
}
