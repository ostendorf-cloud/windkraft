// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"slices"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// Return is why the current step runs again: the newest result or answer of
// another step whose outcome leads back to this step.
type Return struct {
	Comment  brief.Comment // the result or answer that sent the task back
	FromType gen.StepType  // type of the sending step
	From     gen.Step      // the sending step
	Repeated string        // why the last run of the step failed after it, if it did
}

// lastRunError is why the last run of a step failed: the detail of the newest
// note about a failed run of the step that no result or answer follows. It is
// the note of a repeat, or the one of the second failure, after which a person
// chose Retry. It is empty when the last run did not fail.
func lastRunError(comments []brief.Comment, stepKey string) string {
	for i := len(comments) - 1; i >= 0; i-- {
		c := comments[i]
		if (c.Kind == "result" || c.Kind == "response") && c.StepKey != "" {
			return ""
		}
		if c.Kind == "system" && c.StepKey == stepKey && (c.Code == CodeRunRepeated || c.Code == CodeAttentionPrefix+ReasonRunFailed) {
			return c.Body
		}
	}
	return ""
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

// ReturnReasonOf says why a result of the step stepKey sent a task back, and
// names the red checks. A check says it in its text, an agent step in the
// reason of its result.
func ReturnReasonOf(steps []gen.Step, stepKey, reason, body string) (gen.ReturnReason, []string) {
	if slices.ContainsFunc(steps, func(s gen.Step) bool { return s.Key == stepKey && s.Type == gen.StepTypeCheck }) {
		detail := wire.ParseCheckDetail(body)
		return gen.ReturnReason(detail.Reason), detail.Red
	}
	if reason != "" {
		return gen.ReturnReason(reason), nil
	}
	return gen.ReturnReasonNotRecorded, nil
}

// returnOf finds why the step stepKey runs again. It reads only the outcome
// targets of the workflow, so a custom workflow works the same.
//
// The newest result or answer that names a step decides. It is a return when
// its step is another step, the step still exists, and its outcome points back
// at stepKey: a target that stands later in the workflow is the forward path,
// also when it names the step by its key.
func returnOf(comments []brief.Comment, steps []gen.Step, stepKey string) (Return, bool) {
	return returnForCreator(comments, steps, stepKey, CreatorAgent)
}

func returnForCreator(comments []brief.Comment, steps []gen.Step, stepKey, creator string) (Return, bool) {
	last := -1
	for i := len(comments) - 1; i >= 0; i-- {
		c := comments[i]
		if c.Kind == "system" && c.Code == CodePreReview {
			from := slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == c.StepKey })
			dest, _ := repairRoute(steps, from, creator)
			// Queues advance without leaving a result in the history.
			for range steps {
				if dest < 0 || steps[dest].Type != gen.StepTypeQueue || len(steps[dest].Outcomes) != 1 {
					break
				}
				next, ok := EffectiveNext(steps, dest, steps[dest].Outcomes[0].To, creator)
				if !ok {
					return Return{}, false
				}
				dest = next
			}
			if dest >= 0 && steps[dest].Key == stepKey {
				return Return{Comment: c, FromType: steps[from].Type, From: steps[from]}, true
			}
			return Return{}, false
		}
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
	return Return{Comment: c, FromType: steps[from].Type, From: steps[from], Repeated: lastRunError(comments, stepKey)}, true
}

// withoutOwnBlocked returns the comments without the blocked results of the
// step. A step that ended with blocked has not dealt with what sent it back.
func withoutOwnBlocked(comments []brief.Comment, stepKey string) []brief.Comment {
	return slices.DeleteFunc(slices.Clone(comments), func(c brief.Comment) bool {
		return c.Kind == "result" && c.StepKey == stepKey && c.Outcome == workflow.BlockedOutcome
	})
}

// newestNote returns the index of the newest system note with one of the codes,
// or -1. A reopened task starts anew, so nothing before that counts.
func newestNote(comments []brief.Comment, codes ...string) int {
	for i := len(comments) - 1; i >= 0; i-- {
		c := comments[i]
		if c.Kind != "system" {
			continue
		}
		if slices.Contains(codes, c.Code) {
			return i
		}
		if c.Code == CodeReopened {
			break
		}
	}
	return -1
}

// personReturn finds the newest Retry or Move of a person that no agent run has
// answered with a result yet. It holds the comments the person wrote since the
// last result or answer before it, also those written after it.
func personReturn(comments []brief.Comment, steps []gen.Step) (brief.PersonReason, bool) {
	note := newestNote(comments, CodeRetried, CodeMoved)
	if note < 0 {
		return brief.PersonReason{}, false
	}
	for _, c := range comments[note+1:] {
		if c.Kind != "result" {
			continue
		}
		// A result of a removed step counts as one of an agent: its type is gone.
		i := slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == c.StepKey })
		if i < 0 || steps[i].Type == gen.StepTypeAgent {
			return brief.PersonReason{}, false
		}
	}
	n := comments[note]
	p := brief.PersonReason{Login: n.Body, Moved: n.Code == CodeMoved, StepName: n.StepName, At: n.At}
	since := 0
	for i := note - 1; i >= 0; i-- {
		c := comments[i]
		if c.Kind == "result" || c.Kind == "response" || c.Code == CodeReopened {
			since = i + 1
			break
		}
	}
	for _, c := range comments[since:] {
		// A comment of the orchestrator names no user.
		if c.Kind == "comment" && (c.User == p.Login || c.ByOrchestrator && p.Login == brief.OrchestratorName) {
			p.Comments = append(p.Comments, c)
		}
	}
	return p, true
}

// outdatedReturn finds the outdated approval that makes the step stepKey run
// again. It holds for the step where the review starts again and for each later
// step that had a result before and has none since.
func outdatedReturn(comments []brief.Comment, steps []gen.Step, stepKey string) (brief.OutdatedReason, bool) {
	note := newestNote(comments, CodeApprovalOutdated)
	if note < 0 {
		return brief.OutdatedReason{}, false
	}
	index := func(key string) int {
		return slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == key })
	}
	first, current := index(comments[note].StepKey), index(stepKey)
	if first < 0 || current < first {
		return brief.OutdatedReason{}, false
	}
	own := func(c brief.Comment) bool { return c.Kind == "result" && c.StepKey == stepKey }
	if slices.ContainsFunc(comments[note+1:], own) {
		return brief.OutdatedReason{}, false
	}
	var sender brief.Comment
	ran := false
	for i := note - 1; i >= 0 && !ran && comments[i].Code != CodeReopened; i-- {
		c := comments[i]
		if c.Kind == "result" && sender.Kind == "" {
			sender = c
		}
		ran = own(c)
	}
	if !ran {
		return brief.OutdatedReason{}, false
	}
	return brief.OutdatedReason{StepName: sender.StepName, Outcome: sender.Outcome, At: sender.At, ReviewFrom: steps[first].Name}, true
}
