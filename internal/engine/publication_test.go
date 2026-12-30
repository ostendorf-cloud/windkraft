// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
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
