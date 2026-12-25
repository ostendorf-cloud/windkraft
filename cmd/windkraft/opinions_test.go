// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestPrintRound(t *testing.T) {
	t.Parallel()
	model, text, why := "opus", "Yes.\n\x1b[2JSecond line.", "because"
	cost := 0.5
	left := gen.OpinionLeftOutLimit
	paused := gen.OpinionLeftOutRunnerPaused
	reaction := gen.Disagree
	var out bytes.Buffer
	a := &app{stdout: &out}
	a.printOpinionRound(gen.OpinionRound{
		State: gen.OpinionRoundStateDone, RequestedBy: &gen.User{GithubLogin: "octocat"}, CostUsd: &cost,
		Disputed: []gen.OpinionDisputedPoint{{Statement: "A default.", Positions: []gen.OpinionPosition{{Number: 1, Position: "No.", Reaction: &reaction, Reason: &why}}}},
		Agreed:   []string{"Do it."},
		Opinions: []gen.Opinion{
			{
				Number: 1, Run: gen.RunChoice{Provider: "claude", Model: &model}, State: gen.OpinionRunStateSucceeded, Text: &text, CostUsd: &cost,
				ReactionRun: &gen.OpinionReactionRun{State: gen.OpinionRunStateLeftOut, LeftOut: &left},
			},
			{Number: 2, Run: gen.RunChoice{Provider: "codex"}, State: gen.OpinionRunStateLeftOut, LeftOut: &left},
			{Number: 3, Run: gen.RunChoice{Provider: "claude"}, State: gen.OpinionRunStateLeftOut, LeftOut: &paused},
		},
	})
	got := out.String()
	for _, want := range []string{
		"by octocat: done, about $0.50", "Disputed\n- A default.\n    provider=claude,model=opus: No. [disagree: because]",
		"All say\n- Do it.", "- provider=codex: left out, cost unknown, its accounts are at a limit", "    reaction: left out, its accounts are at a limit",
		"- provider=claude: left out, cost unknown, the runner that could run it is paused or outside its hours",
		"    Yes.\n    [2JSecond line.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the output lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\x1b") {
		t.Error("an escape sequence of a model reached the terminal")
	}
}

func TestPrintRoundOfAnApproval(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	a := &app{stdout: &out}
	a.printOpinionRound(gen.OpinionRound{
		State: gen.OpinionRoundStateCanceled, ForApproval: true,
		Opinions: []gen.Opinion{{Number: 1, Run: gen.RunChoice{Provider: "claude"}, State: gen.OpinionRunStateCanceled}},
	})
	got := out.String()
	for _, want := range []string{"by windkraft for the approval: canceled", "- provider=claude: canceled, cost unknown"} {
		if !strings.Contains(got, want) {
			t.Errorf("the output lacks %q:\n%s", want, got)
		}
	}
}

// A reason without a text would end a line of the output in a comma.
func TestEveryReasonForALeftOutModelHasAText(t *testing.T) {
	t.Parallel()
	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	values := spec.Components.Schemas["OpinionLeftOut"].Value.Enum
	if len(values) == 0 {
		t.Fatal("the contract names no reason")
	}
	for _, v := range values {
		if leftOutText[gen.OpinionLeftOut(v.(string))] == "" {
			t.Errorf("%v has no text", v)
		}
	}
	if got := leftOutText[gen.OpinionLeftOutRepositoryNotAllowed]; got != "no runner may work on this repository" {
		t.Errorf("text = %q", got)
	}
}

func TestModelCount(t *testing.T) {
	t.Parallel()
	for n, ok := range map[int]bool{0: false, 1: false, 2: true, 5: true, 6: false} {
		if err := checkModelCount(n); (err == nil) != ok {
			t.Errorf("checkModelCount(%d) = %v", n, err)
		}
	}
}

// A round of the orchestrator names it in place of a person.
func TestPrintRoundOfTheOrchestrator(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	(&app{stdout: &out}).printOpinionRound(gen.OpinionRound{State: gen.OpinionRoundStateCanceled, ByOrchestrator: true})
	if got := out.String(); !strings.Contains(got, "by the orchestrator: canceled") {
		t.Errorf("output:\n%s", got)
	}
}
