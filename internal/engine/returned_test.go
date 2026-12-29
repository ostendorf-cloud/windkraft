// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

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

// history builds the comments of a task, one minute apart.
func history(comments ...brief.Comment) []brief.Comment {
	start := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	for i := range comments {
		comments[i].At = start.Add(time.Duration(i) * time.Minute)
	}
	return comments
}

func resultOf(key, outcome string) brief.Comment {
	return brief.Comment{Kind: "result", StepKey: key, StepName: "Name " + key, Outcome: outcome}
}

func noteOf(code, key, body string) brief.Comment {
	return brief.Comment{Kind: "system", Code: code, StepKey: key, StepName: "Name " + key, Body: body}
}

func said(user, body string) brief.Comment {
	return brief.Comment{Kind: "comment", User: user, Body: body}
}

func TestOutdatedReturn(t *testing.T) {
	t.Parallel()
	agent := func(key, name string) gen.Step { return gen.Step{Key: key, Name: name, Type: gen.StepTypeAgent} }
	steps := []gen.Step{agent("implement", "Implement"), agent("review", "Review"), agent("security", "Security"), agent("open_pr", "Open PR")}

	first := []brief.Comment{resultOf("implement", "implemented"), resultOf("review", "approved"), resultOf("security", "approved")}
	note := noteOf(CodeApprovalOutdated, "review", "")
	after := func(more ...brief.Comment) []brief.Comment {
		return append(append(slices.Clone(first), resultOf("open_pr", "opened"), note), more...)
	}

	tests := []struct {
		name     string
		comments []brief.Comment
		step     string
		steps    []gen.Step
		sender   string
	}{
		{name: "Review", comments: after(), step: "review", sender: "open_pr"},
		{name: "Security", comments: after(resultOf("review", "approved")), step: "security", sender: "open_pr"},
		{name: "Open PR", comments: after(resultOf("review", "approved"), resultOf("security", "approved")), step: "open_pr", sender: "open_pr"},
		{name: "Review after its result", comments: after(resultOf("review", "approved")), step: "review"},
		{name: "Security after its result", comments: after(resultOf("security", "approved")), step: "security"},
		{name: "Open PR after its result", comments: after(resultOf("open_pr", "opened")), step: "open_pr"},
		{name: "a step before the review", comments: after(), step: "implement"},
		{name: "a step without an earlier result", comments: []brief.Comment{resultOf("review", "approved"), resultOf("open_pr", "opened"), note}, step: "security"},
		{
			name: "the newest of two notes counts",
			comments: after(resultOf("review", "approved"), resultOf("security", "approved"), resultOf("open_pr", "opened"),
				noteOf(CodeApprovalOutdated, "review", "")),
			step: "review", sender: "open_pr",
		},
		{name: "the step of the note is gone", comments: after(), step: "security", steps: []gen.Step{agent("security", "Security")}},
		{name: "the current step is gone", comments: after(), step: "gone"},
		{name: "a note before reopened", comments: after(noteOf(CodeReopened, "", "octocat")), step: "review"},
		{name: "no note", comments: first, step: "review"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.steps == nil {
				tt.steps = steps
			}
			comments := history(slices.Clone(tt.comments)...)
			got, ok := outdatedReturn(comments, tt.steps, tt.step)
			if ok != (tt.sender != "") {
				t.Fatalf("outdatedReturn = %+v, %v, want a sender %q", got, ok, tt.sender)
			}
			if !ok {
				return
			}
			if got.StepName != "Name "+tt.sender || got.Outcome != "opened" || got.ReviewFrom != "Review" || got.At.IsZero() {
				t.Errorf("outdatedReturn = %+v", got)
			}
		})
	}
}

func TestPersonReturn(t *testing.T) {
	t.Parallel()
	retried := noteOf(CodeRetried, "implement", "octocat")
	moved := noteOf(CodeMoved, "plan", "octocat")
	answer := brief.Comment{Kind: "response", User: "octocat", StepKey: "plan_approval", Outcome: "approve"}

	tests := []struct {
		name     string
		comments []brief.Comment
		want     bool
		moved    bool
		step     string
		said     []string
	}{
		{name: "retry", comments: []brief.Comment{resultOf("implement", "blocked"), retried}, want: true, step: "Name implement"},
		{name: "move back", comments: []brief.Comment{resultOf("implement", "implemented"), moved}, want: true, moved: true, step: "Name plan"},
		{
			name:     "move forward",
			comments: []brief.Comment{resultOf("plan", "planned"), noteOf(CodeMoved, "security", "octocat")},
			want:     true, moved: true, step: "Name security",
		},
		{
			name:     "a move to a queue step reaches the next agent step",
			comments: []brief.Comment{noteOf(CodeMoved, "queue", "octocat"), resultOf("ci", "ok")},
			want:     true, moved: true, step: "Name queue",
		},
		{name: "the next result of an agent ends it", comments: []brief.Comment{retried, resultOf("implement", "implemented")}},
		{name: "a result of a removed step ends it", comments: []brief.Comment{retried, resultOf("gone", "done")}},
		{
			name: "only the comments of the person since the last result",
			comments: []brief.Comment{
				said("octocat", "too old"), resultOf("implement", "blocked"),
				said("octocat", "before"), said("hubot", "of another person"), retried, said("octocat", "after"),
			},
			want: true, step: "Name implement", said: []string{"before", "after"},
		},
		{
			name:     "an answer bounds the comments too",
			comments: []brief.Comment{said("octocat", "too old"), answer, said("octocat", "new"), retried},
			want:     true, step: "Name implement", said: []string{"new"},
		},
		{name: "the newest action counts", comments: []brief.Comment{moved, retried}, want: true, step: "Name implement"},
		{name: "a note before reopened", comments: []brief.Comment{retried, noteOf(CodeReopened, "", "octocat")}},
		{name: "no note", comments: []brief.Comment{resultOf("implement", "implemented")}},
	}
	steps := append(returnFlow(), gen.Step{Key: "queue", Type: gen.StepTypeQueue})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := personReturn(history(slices.Clone(tt.comments)...), steps)
			if ok != tt.want {
				t.Fatalf("personReturn = %+v, %v, want %v", got, ok, tt.want)
			}
			if !ok {
				return
			}
			var bodies []string
			for _, c := range got.Comments {
				bodies = append(bodies, c.Body)
			}
			if got.Login != "octocat" || got.Moved != tt.moved || got.StepName != tt.step || !slices.Equal(bodies, tt.said) {
				t.Errorf("personReturn = %q %v %q %q, want %v %q %q", got.Login, got.Moved, got.StepName, bodies, tt.moved, tt.step, tt.said)
			}
		})
	}
}

func TestAReturnSurvivesABlockedResult(t *testing.T) {
	t.Parallel()
	comments := history(resultOf("review", "changes_requested"), resultOf("implement", "blocked"))
	if _, ok := returnOf(comments, returnFlow(), "implement"); ok {
		t.Error("returnOf over all comments finds a return")
	}
	got, ok := returnOf(withoutOwnBlocked(comments, "implement"), returnFlow(), "implement")
	if !ok || got.Comment.StepKey != "review" {
		t.Errorf("returnOf without the blocked result = %+v, %v", got, ok)
	}
	if len(comments) != 2 || comments[1].Outcome != "blocked" {
		t.Errorf("withoutOwnBlocked changed its input: %+v", comments)
	}
}

func TestFindingsSurviveImplementationAndBlockedReview(t *testing.T) {
	t.Parallel()
	comments := history(resultOf("review", "changes_requested"), resultOf("implement", "implemented"), resultOf("review", "blocked"), resultOf("security", "changes_requested"), resultOf("security", "approved"))
	markFindings(comments, returnFlow())
	for i, want := range []bool{true, false, true, false, false} {
		if comments[i].Finding != want {
			t.Errorf("finding %d = %v", i, !want)
		}
	}
}

func TestBriefWarning(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	s := Service{logger: slog.New(slog.NewJSONHandler(&b, nil))}
	s.observeBrief(t.Context(), brief.Rendered{Text: "private text", Overruns: []brief.Overrun{{Section: "people", Actual: 5001, Allowed: 5000}}})
	for _, want := range []string{`"section":"people"`, `"actual_bytes":5001`, `"allowed_bytes":5000`} {
		if strings.Count(b.String(), want) != 1 || strings.Contains(b.String(), "private text") {
			t.Fatal(b.String())
		}
	}
}
