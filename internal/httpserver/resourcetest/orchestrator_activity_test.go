// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func activityQuery() string {
	now := time.Now().UTC()
	return "/activity/orchestrator?" + url.Values{
		"from": {now.Add(-time.Hour).Format(time.RFC3339)}, "to": {now.Add(time.Hour).Format(time.RFC3339)},
	}.Encode()
}

func TestAnAcceptedProposalTakenBackStaysAccepted(t *testing.T) {
	t.Parallel()
	w := toPlanApproval(t)
	token := w.e.orchestratorToken()
	w.e.planAuthority("ask")
	entry := decode[gen.OrchestratorLogEntry](t, w.orchestratorRespond(token, map[string]any{"outcome": "approve"}), http.StatusAccepted)
	decode[gen.OrchestratorLogEntry](t, w.e.decide(entry.Id, "accept", nil), http.StatusOK)
	w.settle()
	decode[gen.OrchestratorLogEntry](t, w.e.decide(entry.Id, "take-back", map[string]any{"comment": "Not yet."}), http.StatusOK)

	got := decode[gen.OrchestratorActivity](t, w.e.do(http.MethodGet, activityQuery(), nil), http.StatusOK)
	i := slices.IndexFunc(got.Decisions, func(d gen.OrchestratorActivityDecisions) bool { return d.Key == gen.KeyPlan })
	want := gen.OrchestratorActivityDecisions{Key: gen.KeyPlan, Mode: gen.AuthorityAsk, Accepted: 1, TakenBack: 1}
	if i < 0 || got.Decisions[i] != want {
		t.Errorf("decisions = %+v, want %+v", got.Decisions, want)
	}
	if got.Answers.Proposals.Count != 1 || got.Answers.Proposals.MedianSeconds == nil {
		t.Errorf("answer times of proposals = %+v", got.Answers.Proposals)
	}
}

func TestWhoReadsTheOrchestratorReport(t *testing.T) {
	t.Parallel()
	w := toPlanApproval(t)
	token := w.e.orchestratorToken()
	decode[gen.OrchestratorActivity](t, w.e.asToken(token, http.MethodGet, activityQuery(), "", nil), http.StatusOK)

	// Without a valid sign-in. That the route needs one at all is in the tests of
	// every operation of the contract.
	expectProblem(t, w.e.asToken("wk_nobody", http.MethodGet, activityQuery(), "", nil), http.StatusUnauthorized, gen.Unauthenticated)
}
