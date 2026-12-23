// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// A proposal of the orchestrator is a row of what needs a person, and a task
// with open proposals says so.
func TestStatusShowsProposals(t *testing.T) {
	t.Parallel()
	f, srv := initiativeFake(t, 0)
	reason := gen.PersonReasonAuthority
	waiting := summary(42, task42, "Plan the thing")
	waiting.PersonReason = &reason
	f.inbox = []gen.InboxItem{
		{Id: task42, Kind: gen.InboxKindTask, Audience: gen.AttentionAudiencePerson, Task: &waiting, ProjectName: new("shop-api"), Reason: gen.InboxReasonNeedsAttention, OpenProposals: 2, WaitingSince: created},
		{
			Id: uuid.New(), Kind: gen.InboxKindProposal, Audience: gen.AttentionAudiencePerson, Reason: gen.InboxReasonProposal, OpenProposals: 1, WaitingSince: created,
			Proposal: &gen.OrchestratorLogEntry{Id: uuid.New(), Operation: "createTask", Reason: "The docs\x1b[2J lack it."},
		},
	}

	prev := f.answer
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		var body any
		switch r.URL.Path {
		case "/v1/inbox/done":
			body = gen.InboxDoneList{}
		case "/v1/scheduler":
			body = gen.Scheduler{}
		case "/v1/run-blockers":
			body = gen.RunBlockerList{}
		default:
			return prev(w, r)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
		return true
	}
	r := run(t, envFor(srv), "", "status")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	for _, want := range []string{"Needs you: 2", "[2 proposed by the orchestrator]", "createTask", cli.ProposalNote} {
		if !strings.Contains(r.out, want) {
			t.Errorf("status misses %q:\n%s", want, r.out)
		}
	}
	if strings.Contains(r.out, "\x1b") {
		t.Errorf("control characters in %q", r.out)
	}

	r = run(t, envFor(srv), "", "status", "-o", "json")
	for _, want := range []string{`"person_reason": "authority"`, `"open_proposals": 2`, `"operation": "createTask"`} {
		if !strings.Contains(r.out, want) {
			t.Errorf("json misses %q:\n%s", want, r.out)
		}
	}
}
