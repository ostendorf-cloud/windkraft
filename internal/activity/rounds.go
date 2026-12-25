// SPDX-License-Identifier: Elastic-2.0

// The rules of returns and rounds, as functions of the history of a task.

package activity

import (
	"math"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// result is one result of an agent or check step.
type result struct {
	id                uuid.UUID
	stepKey, stepName string
	outcome, reason   string
	at                time.Time
	// body is what a check wrote. Empty for a result of a run.
	body string
}

// taskRun is one run of a step of a task.
type taskRun struct {
	stepKey, stepName       string
	agentType, model        string
	account, runnerName     string
	runnerID                uuid.UUID
	state, outcome, failure string
	createdAt               time.Time
	startedAt, endedAt      *time.Time
	hasUsage                bool
	costMicros              int64
	tokens                  Tokens
}

// history is the whole past of a task: its results and runs, oldest first, and
// the workflow it walks.
type history struct {
	steps   []gen.Step
	results []result
	runs    []taskRun
}

// sentBack is a return: a result whose outcome leads to an earlier step.
type sentBack struct {
	result
	target    string
	why       gen.ReturnReason
	redChecks []string
	// work is the run whose work was sent back, nil when there is none.
	work *taskRun
}

// firstResult is the first result of a task at a step that can send back.
type firstResult struct {
	result
	passed bool
	work   *taskRun
}

// targets are the earlier steps the outcomes of a step lead to. A step without
// one cannot send back.
func targets(steps []gen.Step, key string) []string {
	i := slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == key })
	if i < 0 {
		return nil
	}
	var out []string
	for _, o := range steps[i].Outcomes {
		if target, back := engine.EarlierTarget(steps, key, o.Key); back {
			out = append(out, target)
		}
	}
	return out
}

// workRun is the last run, started before a result, of a step the result can
// lead back to.
func workRun(runs []taskRun, steps []string, before time.Time) *taskRun {
	for i := len(runs) - 1; i >= 0; i-- {
		if !runs[i].createdAt.After(before) && slices.Contains(steps, runs[i].stepKey) {
			return &runs[i]
		}
	}
	return nil
}

// reasonOf says why a return happened. A check says it in its text, an agent
// step in the reason of its result.
func reasonOf(steps []gen.Step, r result) (gen.ReturnReason, []string) {
	if slices.ContainsFunc(steps, func(s gen.Step) bool { return s.Key == r.stepKey && s.Type == gen.StepTypeCheck }) {
		detail := wire.ParseCheckDetail(r.body)
		return gen.ReturnReason(detail.Reason), detail.Red
	}
	if r.reason != "" {
		return gen.ReturnReason(r.reason), nil
	}
	return gen.ReturnReasonNotRecorded, nil
}

// returns are the returns of a task, oldest first.
func (h history) returns() []sentBack {
	var out []sentBack
	for _, r := range h.results {
		target, back := engine.EarlierTarget(h.steps, r.stepKey, r.outcome)
		if !back {
			continue
		}
		why, red := reasonOf(h.steps, r)
		out = append(out, sentBack{result: r, target: target, why: why, redChecks: red, work: workRun(h.runs, []string{target}, r.at)})
	}
	return out
}

// firstResults are the first results at the steps that can send back, oldest
// first. A blocked result judged nothing, so it is not one.
func (h history) firstResults() []firstResult {
	var out []firstResult
	seen := map[string]bool{}
	for _, r := range h.results {
		back := targets(h.steps, r.stepKey)
		if len(back) == 0 || r.outcome == workflow.BlockedOutcome || seen[r.stepKey] {
			continue
		}
		seen[r.stepKey] = true
		target, returned := engine.EarlierTarget(h.steps, r.stepKey, r.outcome)
		if returned {
			back = []string{target}
		}
		out = append(out, firstResult{result: r, passed: !returned, work: workRun(h.runs, back, r.at)})
	}
	return out
}

// medianRounds is the middle of sorted numbers, the mean of the two middle ones for
// an even count.
func medianRounds(sorted []int) float64 {
	n := len(sorted)
	return float64(sorted[(n-1)/2]+sorted[n/2]) / 2
}

// slowestRounds is the 90th percentile of sorted numbers by nearest rank.
func slowestRounds(sorted []int) float64 {
	return float64(sorted[int(math.Ceil(float64(len(sorted))*9/10))-1])
}
