// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
)

func returnFlow() []gen.Step {
	o := func(key, to string) gen.Outcome { return gen.Outcome{Key: key, To: to} }
	return []gen.Step{
		{Key: "research", Name: "Research", Type: gen.StepTypeAgent, Outcomes: []gen.Outcome{o("no_questions", "plan")}},
		{Key: "plan", Name: "Plan", Type: gen.StepTypeAgent, Outcomes: []gen.Outcome{o("planned", "next")}},
		{Key: "plan_approval", Name: "Plan approval", Type: gen.StepTypeHuman, Outcomes: []gen.Outcome{o("approve", "next"), o("reject", "plan")}},
		{Key: "implement", Name: "Implement", Type: gen.StepTypeAgent, Outcomes: []gen.Outcome{o("implemented", "next")}},
		{Key: "review", Name: "Review", Type: gen.StepTypeAgent, Outcomes: []gen.Outcome{o("approved", "next"), o("changes_requested", "implement")}},
		{Key: "security", Name: "Security", Type: gen.StepTypeAgent, Outcomes: []gen.Outcome{o("approved", "next"), o("changes_requested", "implement")}},
		{Key: "ci", Name: "CI", Type: gen.StepTypeCheck, Outcomes: []gen.Outcome{o("ok", "next"), o("failed", "implement")}},
	}
}

func TestReturnOf(t *testing.T) {
	t.Parallel()
	res := func(key, outcome, body string) brief.Comment {
		return brief.Comment{Kind: "result", StepKey: key, Outcome: outcome, Body: body}
	}
	repeated := brief.Comment{Kind: "system", Code: CodeRunRepeated, StepKey: "implement", Body: "The tip did not move."}
	tests := []struct {
		name     string
		comments []brief.Comment
		step     string
		steps    []gen.Step
		want     bool
		from     string
		outcome  string
		repeated string
		fromType gen.StepType
	}{
		{
			name:     "Review changes_requested",
			comments: []brief.Comment{res("implement", "implemented", "Done."), res("review", "changes_requested", "Fix it.")},
			step:     "implement", want: true, from: "review", outcome: "changes_requested", fromType: gen.StepTypeAgent,
		},
		{
			name:     "CI failed",
			comments: []brief.Comment{res("implement", "implemented", "Done."), res("ci", "failed", "Checks failed: go-e2e, wording")},
			step:     "implement", want: true, from: "ci", outcome: "failed", fromType: gen.StepTypeCheck,
		},
		{
			name:     "Security changes_requested",
			comments: []brief.Comment{res("review", "approved", "Fine."), res("security", "changes_requested", "Check the cursor.")},
			step:     "implement", want: true, from: "security", outcome: "changes_requested", fromType: gen.StepTypeAgent,
		},
		{
			name: "rejected approval",
			comments: []brief.Comment{
				res("plan", "planned", "Plan."),
				{Kind: "response", StepKey: "plan_approval", Outcome: "reject", Body: "Use the id."},
			},
			step: "plan", want: true, from: "plan_approval", outcome: "reject", fromType: gen.StepTypeHuman,
		},
		{
			name:     "the newest result is the step's own",
			comments: []brief.Comment{res("review", "changes_requested", "Fix it."), res("implement", "implemented", "Done.")},
			step:     "implement",
		},
		{
			name:     "the forward path is no return",
			comments: []brief.Comment{res("plan", "planned", "Plan.")},
			step:     "plan_approval",
		},
		{
			name:     "an explicit forward target is no return",
			comments: []brief.Comment{res("research", "no_questions", "Nothing open.")},
			step:     "plan",
		},
		{
			name:     "an outcome that leads elsewhere",
			comments: []brief.Comment{res("review", "approved", "Fine.")},
			step:     "implement",
		},
		{
			name: "an answer without a step is skipped",
			comments: []brief.Comment{
				res("review", "changes_requested", "Fix it."),
				{Kind: "response", Outcome: "answered", Body: "cursor"},
				{Kind: "comment", Body: "Please hurry."},
			},
			step: "implement", want: true, from: "review", outcome: "changes_requested", fromType: gen.StepTypeAgent,
		},
		{
			name:     "a repeat note after the return is picked up",
			comments: []brief.Comment{res("review", "changes_requested", "Fix it."), repeated},
			step:     "implement", want: true, from: "review", outcome: "changes_requested", repeated: "The tip did not move.", fromType: gen.StepTypeAgent,
		},
		{
			name:     "a repeat note before the return is not",
			comments: []brief.Comment{repeated, res("review", "changes_requested", "Fix it.")},
			step:     "implement", want: true, from: "review", outcome: "changes_requested", fromType: gen.StepTypeAgent,
		},
		{
			name:     "a repeat note of another step is not",
			comments: []brief.Comment{res("review", "changes_requested", "Fix it."), {Kind: "system", Code: CodeRunRepeated, StepKey: "review", Body: "other"}},
			step:     "implement", want: true, from: "review", outcome: "changes_requested", fromType: gen.StepTypeAgent,
		},
		{
			name:     "a removed sending step",
			comments: []brief.Comment{res("gone", "changes_requested", "Fix it.")},
			step:     "implement",
		},
		{
			name: "no comments",
			step: "implement",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := returnOf(tt.comments, returnFlow(), tt.step)
			if ok != tt.want {
				t.Fatalf("returnOf found = %v, want %v (%+v)", ok, tt.want, got)
			}
			if !ok {
				return
			}
			if got.Comment.StepKey != tt.from || got.Comment.Outcome != tt.outcome || got.Repeated != tt.repeated || got.FromType != tt.fromType {
				t.Errorf("returnOf = %s %s %q %s, want %s %s %q %s", got.Comment.StepKey, got.Comment.Outcome, got.Repeated, got.FromType, tt.from, tt.outcome, tt.repeated, tt.fromType)
			}
		})
	}
}

func TestLastRunError(t *testing.T) {
	t.Parallel()
	result := func(key string) brief.Comment { return brief.Comment{Kind: "result", StepKey: key, Body: "Done."} }
	note := func(code, body string) brief.Comment {
		return brief.Comment{Kind: "system", Code: code, StepKey: "implement", Body: body}
	}
	repeated, failed := note(CodeRunRepeated, "first"), note(CodeAttentionPrefix+ReasonRunFailed, "second")
	person := brief.Comment{Kind: "comment", Body: "Please hurry."}
	for name, c := range map[string]struct {
		comments []brief.Comment
		want     string
	}{
		"a repeat":                    {[]brief.Comment{result("plan"), repeated, person}, "first"},
		"a retry after two failures":  {[]brief.Comment{repeated, failed, person}, "second"},
		"a result followed":           {[]brief.Comment{repeated, result("implement")}, ""},
		"the note of another step":    {[]brief.Comment{{Kind: "system", Code: CodeRunRepeated, StepKey: "plan", Body: "x"}}, ""},
		"another note":                {[]brief.Comment{note("branch_named", "x")}, ""},
		"no comment":                  {nil, ""},
		"a later note of another run": {[]brief.Comment{repeated, note("branch_named", "x")}, "first"},
	} {
		if got := lastRunError(c.comments, "implement"); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
