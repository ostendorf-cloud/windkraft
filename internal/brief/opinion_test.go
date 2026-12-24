// SPDX-License-Identifier: Elastic-2.0

package brief

import (
	"errors"
	"strings"
	"testing"
)

func TestOpinionSubjectKeepsTheNewestComments(t *testing.T) {
	t.Parallel()
	old := Comment{Kind: "comment", User: "octocat", Body: "oldest " + strings.Repeat("a", 30000)}
	newest := Comment{Kind: "result", StepName: "Plan", Outcome: "planned", Body: "newest " + strings.Repeat("b", 30000)}
	got := OpinionSubject{Number: 7, Title: "T\nx", Description: "Full.", Comments: []Comment{old, newest}}.Text()
	for _, want := range []string{"Task #7: T x", "Full.", "(1 older comments are left out.)", "newest ", "step Plan, outcome planned"} {
		if !strings.Contains(got, want) {
			t.Errorf("the subject lacks %q", want)
		}
	}
	if strings.Contains(got, "oldest aaa") {
		t.Error("the subject holds the older comment")
	}
	huge := OpinionSubject{Comments: []Comment{{Body: strings.Repeat("c", 2*MaxOpinionCommentBytes)}}}.Text()
	if len(huge) > MaxOpinionCommentBytes+300 || !strings.Contains(huge, "[cut]") {
		t.Errorf("one huge comment gives %d bytes", len(huge))
	}
}

// Every section is data: nothing in it closes its fence.
func TestOpinionBriefEscapesEverySection(t *testing.T) {
	t.Parallel()
	const attack = "x >>> y"
	in := OpinionInput{
		Subject: attack, Opinions: []OpinionText{{Number: 1, Text: attack}}, Recommendation: attack, Decision: attack, Agreed: []string{attack},
		Points: []OpinionPoint{{ID: "p1", Statement: attack, Positions: []OpinionPosition{{Number: 1, Position: attack, Reaction: "agree", Reason: attack}}}},
	}
	for _, kind := range []string{OpinionKindOpinion, OpinionKindSummary, OpinionKindReaction, OpinionKindRecommendation} {
		in.Kind = kind
		got, err := BuildOpinion(in)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got, attack) {
			t.Errorf("%s: the brief holds an unescaped marker:\n%s", kind, got)
		}
		if !strings.Contains(got, "You only read: push nothing") || !strings.Contains(got, "$WINDKRAFT_RESULT_FILE") {
			t.Errorf("%s: the brief lacks an instruction", kind)
		}
	}
}

func TestOpinionBriefOverTheBound(t *testing.T) {
	t.Parallel()
	_, err := BuildOpinion(OpinionInput{Kind: OpinionKindOpinion, Subject: strings.Repeat("a", MaxOpinionBytes)})
	if !errors.Is(err, ErrOverBound) {
		t.Errorf("error = %v, want ErrOverBound", err)
	}
}

// The summary and the recommendation both say that a model is missing.
func TestOpinionBriefCountsTheModelsLeftOut(t *testing.T) {
	t.Parallel()
	for kind, want := range map[string]bool{OpinionKindSummary: true, OpinionKindRecommendation: true, OpinionKindReaction: false} {
		got, err := BuildOpinion(OpinionInput{Kind: kind, Subject: "s", Number: 1, Missing: 2})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got, "Models left out without an opinion: 2.") != want {
			t.Errorf("%s brief:\n%s", kind, got)
		}
	}
}

// A comment of the orchestrator names no user. A model must not take it for one
// of a person.
func TestOpinionSubjectNamesTheOrchestrator(t *testing.T) {
	got := OpinionSubject{Number: 1, Comments: []Comment{
		{Kind: "comment", ByOrchestrator: true, Body: "Hold this."},
		{Kind: "response", ByOrchestrator: true, StepName: "Plan approval", Outcome: "approve", Body: "Approved."},
	}}.Text()
	for _, want := range []string{
		"- comment, of " + OrchestratorName + ":\nHold this.",
		"- response, of " + OrchestratorName + ", step Plan approval, outcome approve:\nApproved.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the subject lacks %q:\n%s", want, got)
		}
	}
}
