// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// inCircle checks that the move ended with the task in Needs attention.
func inCircle(t *testing.T, ch engine.Change) {
	t.Helper()
	got := ch.Task
	if got.State != engine.StateNeedsAttention || got.AttentionReason == nil || *got.AttentionReason != engine.ReasonVisitLimit ||
		got.AttentionDetail == nil || *got.AttentionDetail != "The steps of the workflow lead in a circle in which none waits. The workflow has to change." {
		t.Errorf("task = %+v", got)
	}
}

// A stored workflow may lead in a circle in which no step waits.
func TestACircleWithoutAWaitingStepNeedsAttention(t *testing.T) {
	t.Parallel()
	answers := func(to string) gen.Step {
		return skipNoQuestions(human("answers", gen.Answers, o("answered", to)))
	}
	for name, steps := range map[string][]gen.Step{
		"two queue steps":                 {queue("a", "b"), queue("b", "a")},
		"a queue step to itself":          {queue("a", "a")},
		"a queue step and an answers one": {queue("a", "answers"), answers("a")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ch := decide(t, task("new", "", ""), steps, cmd(engine.CmdStart))
			inCircle(t, ch)
			inCircle(t, decide(t, ch.Task, steps, cmd(engine.CmdRetry)))
		})
	}
}

// A judging step that keeps its approval passes the task without a run, so it
// can close a circle too.
func TestACircleThroughAKeptApprovalNeedsAttention(t *testing.T) {
	t.Parallel()
	judge := agent("judge", o("ok", "next"))
	yes := true
	judge.Agent.Independent = &yes
	steps := []gen.Step{judge, skipNoQuestions(human("answers", gen.Answers, o("answered", "judge")))}
	tk := task("active", "judge", "running")
	tk.Approvals = map[string]engine.Approval{}
	c := cmd(engine.CmdOutcome)
	c.Outcome, c.DiffIdentity = "ok", "diff"
	inCircle(t, decide(t, tk, steps, c))
}

// The limit of one move leaves room for every step of the workflow.
func TestAMoveMayPassEveryStepOnce(t *testing.T) {
	t.Parallel()
	steps := []gen.Step{queue("a", "next"), queue("b", "next"), queue("c", "next")}
	ch := decide(t, task("new", "", ""), steps, cmd(engine.CmdStart))
	if ch.Task.State != engine.StateDone {
		t.Errorf("task = %+v", ch.Task)
	}
}
