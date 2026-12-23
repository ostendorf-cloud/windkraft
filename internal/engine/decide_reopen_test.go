// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// triaged is a workflow with a triage step, whose outcome duplicate cancels,
// and a triage approval.
func triaged() []gen.Step {
	return []gen.Step{
		skip(agent("triage", o("judged", "next"), o("duplicate", "canceled"))),
		skip(human("triage_approval", gen.Approval, o("approve", "next"), o("reject", "canceled"))),
		agent("build", o("ok", "next")),
	}
}

func canceled(createdBy string) engine.Task {
	tk := task("canceled", "triage", "")
	tk.CreatedBy = createdBy
	runner := uuid.New()
	tk.RunnerID = &runner
	tk.Visits = map[string]int{"triage": 1, "triage_approval": 3}
	tk.Failures = map[string]int{"triage": 1}
	tk.Interruptions = map[string]int{"triage": 1}
	tk.Approvals = map[string]engine.Approval{"review": {Identity: "v1:a", Outcome: "ok"}}
	tk.QuestionCount = 1
	return tk
}

func TestReopen(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		createdBy string
		steps     []gen.Step
		state     string
		step      string
	}{
		"a task of an agent waits at the triage approval": {engine.CreatorAgent, triaged(), "active", "triage_approval"},
		"a task of a person goes to the backlog":          {engine.CreatorUser, triaged(), "backlog", ""},
		"a workflow without a triage approval":            {engine.CreatorAgent, []gen.Step{agent("build", o("ok", "next"))}, "backlog", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := cmd(engine.CmdReopen)
			c.Person = "octocat"
			ch := decide(t, canceled(tt.createdBy), tt.steps, c)
			got := ch.Task
			if got.State != tt.state || (got.StepKey == nil) != (tt.step == "") || (got.StepKey != nil && *got.StepKey != tt.step) {
				t.Fatalf("task = %s on %v, want %s on %q", got.State, got.StepKey, tt.state, tt.step)
			}
			if got.RunnerID != nil || len(got.Failures) != 0 || len(got.Interruptions) != 0 || len(got.Approvals) != 0 || got.QuestionCount != 0 {
				t.Errorf("not cleared: %+v", got)
			}
			// Entering the triage approval is its first visit.
			want := 0
			if tt.step != "" {
				want = 1
			}
			if got.Visits[tt.step] != want || got.Visits["triage"] != 0 {
				t.Errorf("visits = %v", got.Visits)
			}
			if fx := ch.Effects; len(fx.Comments) != 1 || fx.Comments[0].Code != engine.CodeReopened || fx.Comments[0].Body != "octocat" {
				t.Errorf("comments = %+v", fx.Comments)
			}
		})
	}
}

func TestTheOutcomeDuplicate(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		followNext bool
		state      string
		step       string
	}{
		"closes the task":                      {false, "canceled", "triage"},
		"goes on when the task must stay open": {true, "active", "triage_approval"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			run := uuid.New()
			tk := task("active", "triage", "running")
			tk.CreatedBy, tk.CurrentRunID = engine.CreatorAgent, &run
			c := cmd(engine.CmdOutcome)
			c.Outcome, c.RunID, c.FollowNext = "duplicate", &run, tt.followNext
			ch := decide(t, tk, triaged(), c)
			if ch.Task.State != tt.state || ch.Task.StepKey == nil || *ch.Task.StepKey != tt.step {
				t.Fatalf("task = %s on %v", ch.Task.State, ch.Task.StepKey)
			}
			// The comment of the result keeps the outcome the agent gave.
			if first := ch.Effects.Comments[0]; first.Outcome == nil || *first.Outcome != "duplicate" {
				t.Errorf("comment = %+v", first)
			}
		})
	}
}
