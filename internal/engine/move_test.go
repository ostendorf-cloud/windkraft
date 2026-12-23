// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func TestAMovePassesNoPerson(t *testing.T) {
	t.Parallel()
	answers := human("answers", gen.Answers, o("answered", "next"))
	yes := true
	answers.Human.SkipWithoutQuestions = &yes
	steps := []gen.Step{
		skip(agent("triage", o("judged", "next"))),
		skip(human("triage_approval", gen.Approval, o("approve", "next"), o("reject", "canceled"))),
		agent("research", o("questions", "answers"), o("no_questions", "plan")),
		answers,
		agent("plan", o("planned", "next")),
		human("plan_approval", gen.Approval, o("approve", "next"), o("reject", "plan")),
		agent("implement", o("implemented", "next")),
		agent("review", o("approved", "next"), o("changes_requested", "implement")),
		human("release", gen.Action, o("done", "next")),
		agent("publish", o("published", "next")),
	}
	// A task may start on ready, behind the approval.
	entered := []gen.Step{
		agent("plan", o("planned", "next")),
		human("plan_approval", gen.Approval, o("approve", "next"), o("reject", "plan")),
		{Key: "ready", Type: gen.StepTypeQueue, Outcomes: []gen.Outcome{o("ready", "next")}},
		agent("implement", o("implemented", "done")),
	}
	// A workflow of its own that jumps: the person stands last in the list.
	jumps := []gen.Step{
		agent("prepare", o("ok", "confirm")),
		agent("build", o("ok", "done")),
		human("confirm", gen.Action, o("done", "build")),
	}
	for _, c := range []struct {
		name      string
		steps     []gen.Step
		by        string
		questions int
		from, to  string
		passes    bool
	}{
		{name: "past the plan approval", from: "research", to: "implement", passes: true},
		{name: "from the plan past its approval", from: "plan", to: "implement", passes: true},
		{name: "past the confirmation", from: "implement", to: "publish", passes: true},
		{name: "past the triage", by: engine.CreatorAgent, from: "triage", to: "research", passes: true},
		{name: "past answers", questions: 1, from: "answers", to: "plan", passes: true},
		{name: "off the approval, backwards", from: "plan_approval", to: "plan", passes: true},
		{name: "on the step of the person", from: "plan_approval", to: "plan_approval"},
		{name: "no questions", from: "research", to: "plan"},
		{name: "the triage a person skips", from: "research", to: "triage"},
		{name: "forward without a person", from: "implement", to: "review"},
		{name: "back without an outcome", from: "review", to: "plan"},
		{name: "forward again after it", from: "plan", to: "review", passes: true},
		{name: "onto the person ahead", from: "implement", to: "release"},
		{name: "a step that is gone, behind a person", from: "gone", to: "implement", passes: true},
		{name: "a step that is gone, before any person", from: "gone", to: "plan"},
		{name: "an unknown target", from: "research", to: "nowhere"},
		{name: "entered behind the approval, back at the plan", steps: entered, from: "plan", to: "implement", passes: true},
		{name: "entered behind the approval, on from there", steps: entered, from: "ready", to: "implement"},
		{name: "jumps: past the person", steps: jumps, from: "prepare", to: "build", passes: true},
		{name: "jumps: back", steps: jumps, from: "build", to: "prepare"},
	} {
		if c.steps == nil {
			c.steps = steps
		}
		if c.by == "" {
			c.by = engine.CreatorUser
		}
		m := engine.Move{CreatedBy: c.by, Questions: c.questions, From: &c.from, To: c.to}
		if got := m.PassesPerson(c.steps); got != c.passes {
			t.Errorf("%s: %s -> %s passes a person = %v, want %v", c.name, c.from, c.to, got, c.passes)
		}
	}
}
