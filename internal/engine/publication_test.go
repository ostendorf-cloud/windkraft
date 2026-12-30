// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

func TestVerifiedEmptyRequiresRunnerEvidence(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	step := "open_pr"
	running := StatusRunning
	task := Task{State: StateActive, StepKey: &step, StepStatus: &running, CurrentRunID: &id}
	steps := []gen.Step{{Key: step, Type: gen.StepTypeAgent, Agent: &gen.AgentStep{}}}
	cmd := Command{Kind: CmdOutcome, RunID: &id, Outcome: "verified_empty", Comment: "The setting already exists."}
	if _, err := Decide(task, steps, cmd); err == nil {
		t.Fatal("an agent could declare empty work")
	}
	cmd.verifiedEmpty = true
	got, err := Decide(task, steps, cmd)
	if err != nil || got.Task.State != StateDone || got.Task.PullRequestURL != nil || len(got.Effects.Comments) == 0 || got.Effects.Comments[0].Body != cmd.Comment {
		t.Fatalf("missing verified result: %+v %v", got, err)
	}
}

func TestPublicationOnlyReadsFinalPublicLine(t *testing.T) {
	t.Parallel()
	var public struct{ Summary string }
	if lastJSON("PR public: {\"summary\":\"example\"}\nprivate", "PR public: ", &public) {
		t.Fatal("accepted example")
	}
	if !lastJSON("private\nPR public: {\"summary\":\"public\"}", "PR public: ", &public) || public.Summary != "public" {
		t.Fatal("missing public text")
	}
}

func TestPublicationURLRequiredBeforeCI(t *testing.T) {
	t.Parallel()
	key := "open_pr"
	step := gen.Step{Key: key, Type: gen.StepTypeAgent, Outcomes: []gen.Outcome{{Key: "opened", To: "next"}}}
	task := Task{StepKey: &key, Approvals: map[string]Approval{"review": {Identity: "approved"}}}
	steps := []gen.Step{{Key: "review", Type: gen.StepTypeAgent, Agent: &gen.AgentStep{Independent: new(true)}}, step, {Key: "ci", Type: gen.StepTypeCheck}}
	if err := checkPublicationURL(task, steps, step, "approved"); err == nil {
		t.Fatal("missing URL accepted before CI")
	}
	if err := checkPublicationURL(task, steps, step, "changed"); err != nil {
		t.Fatal(err)
	}
}

func TestPublicationReservesOneHostSlotWithoutProvider(t *testing.T) {
	t.Parallel()
	r := runnerState{capacities: []*capacityState{{slots: 1, signIn: signInReport{state: SignedOut}}, {slots: 2, busy: 2}}}
	if r.spareSlots() != 1 {
		t.Fatal("a provider login is required for publication")
	}
	r.publishing = true
	if r.spareSlots() != 0 {
		t.Fatal("publication overbooks the host")
	}
}

func TestPublicationRejectsUnverifiedEvidence(t *testing.T) {
	t.Parallel()
	in := wire.PublicationInput{Summary: "Summary", Why: "Reason"}
	if verifyPublic(&in, "PR verified") || verifyPublic(&in, `{"tests":"private"}`) {
		t.Fatal("accepted unreviewed evidence")
	}
	if !verifyPublic(&in, `PR verified: {"summary":"Summary","why":"Reason","tests":"Checked"}`) || in.Tests != "Checked" {
		t.Fatal("lost reviewed replacement")
	}
	for _, kind := range []string{"valid", "stale", "missing", "pending", "linked"} {
		t.Run(kind, func(t *testing.T) {
			p := publicationEvidence{Secure: true, Input: wire.PublicationInput{Reason: "Already exists", Head: strings.Repeat("a", 40), Diff: "reviewed"}}
			snap := Task{Approvals: map[string]Approval{"review": {Outcome: "approved", Identity: "reviewed"}, "security": {Outcome: "approved", Identity: "reviewed"}}}
			var row sqlcgen.Task
			switch kind {
			case "stale":
				snap.Approvals["review"] = Approval{Outcome: "approved", Identity: "old"}
			case "missing":
				p.Secure = false
			case "pending":
				row.PushConfirmedCommit = &p.Input.Head
			case "linked":
				row.PullRequestUrl = new("https://github.com/example/shop/pull/7")
			}
			if got := checkedPublication(p, row, snap, ""); (got.Missing == "evidence") != (kind != "valid") {
				t.Fatalf("missing=%q", got.Missing)
			}
		})
	}
}

func TestPublicationHelperInstructions(t *testing.T) {
	t.Parallel()
	workflows, err := workflow.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range workflows {
		if !publicationStep(w.Steps) {
			continue
		}
		step, _ := stepByKey(w.Steps, "open_pr")
		text := rebaseInstruction(step.Agent.Instruction)
		if strings.Contains(text, "Push the task branch") || strings.Contains(text, "Do not claim completion") || strings.Contains(text, "gh pr") || !strings.Contains(text, "quick compile") {
			t.Fatal(text)
		}
	}
}
