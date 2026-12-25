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

func TestAMovePassesNoPersonOnlyStep(t *testing.T) {
	t.Parallel()
	sign := func(key, approve, reject string) gen.Step {
		s := human(key, gen.Approval, o("approve", approve), o("reject", reject))
		only := true
		s.Human.PersonOnly = &only
		return s
	}
	listed := []gen.Step{
		agent("draft", o("ok", "next")),
		sign("sign", "next", "draft"),
		agent("build", o("ok", "done")),
	}
	// The outcomes go draft, sign, build. The list does not.
	reordered := []gen.Step{
		agent("draft", o("ok", "sign")),
		agent("build", o("ok", "done")),
		sign("sign", "build", "draft"),
	}
	branch := []gen.Step{
		agent("draft", o("ok", "next")),
		sign("first", "second", "fix"),
		sign("second", "done", "draft"),
		agent("fix", o("ok", "first")),
	}
	// A rejection leads to fix, and fix leads back to the approval.
	fixFirst := []gen.Step{
		agent("draft", o("ok", "sign")),
		agent("fix", o("ok", "sign")),
		sign("sign", "build", "fix"),
		agent("build", o("ok", "done")),
	}
	fixLast := []gen.Step{fixFirst[0], fixFirst[2], fixFirst[1], fixFirst[3]}
	either := []gen.Step{
		agent("draft", o("small", "lead"), o("large", "board")),
		sign("lead", "build", "draft"),
		sign("board", "build", "draft"),
		agent("build", o("ok", "done")),
	}
	plain := []gen.Step{
		agent("draft", o("ok", "next")),
		human("look", gen.Approval, o("approve", "next"), o("reject", "draft")),
		agent("build", o("ok", "done")),
	}
	for _, c := range []struct {
		name     string
		steps    []gen.Step
		from, to string
		passes   bool
	}{
		{name: "past", steps: listed, from: "draft", to: "build", passes: true},
		{name: "onto", steps: listed, from: "draft", to: "sign"},
		{name: "off forwards", steps: listed, from: "sign", to: "build", passes: true},
		{name: "off backwards", steps: listed, from: "sign", to: "draft"},
		{name: "back from behind", steps: listed, from: "build", to: "draft"},
		{name: "from a step that is gone", steps: listed, from: "gone", to: "build", passes: true},
		{name: "reordered: past", steps: reordered, from: "draft", to: "build", passes: true},
		{name: "reordered: off forwards", steps: reordered, from: "sign", to: "build", passes: true},
		{name: "reordered: off backwards", steps: reordered, from: "sign", to: "draft"},
		{name: "reordered: back from behind", steps: reordered, from: "build", to: "draft"},
		{name: "back into the side branch", steps: branch, from: "second", to: "fix"},
		{name: "into the side branch too early", steps: branch, from: "draft", to: "fix", passes: true},
		{name: "rejected, fix listed first: past", steps: fixFirst, from: "fix", to: "build", passes: true},
		{name: "rejected, fix listed first: onto", steps: fixFirst, from: "fix", to: "sign"},
		{name: "rejected, fix listed first: back", steps: fixFirst, from: "fix", to: "draft"},
		{name: "rejected, fix listed last: past", steps: fixLast, from: "fix", to: "build", passes: true},
		{name: "rejected, fix listed last: onto", steps: fixLast, from: "fix", to: "sign"},
		{name: "rejected, fix listed last: back", steps: fixLast, from: "fix", to: "draft"},
		{name: "past either of two", steps: either, from: "draft", to: "build", passes: true},
		{name: "back from either of two", steps: either, from: "build", to: "draft"},
		{name: "a step without person_only", steps: plain, from: "draft", to: "build"},
	} {
		m := engine.Move{CreatedBy: engine.CreatorUser, From: &c.from, To: c.to}
		if got := m.PassesPersonOnly(c.steps); got != c.passes {
			t.Errorf("%s: %s -> %s passes a person-only step = %v, want %v", c.name, c.from, c.to, got, c.passes)
		}
	}
}
