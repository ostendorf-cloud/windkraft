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
