// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
)

// A full round with the real server and runner: two models answer, one point is
// disputed, both react and the last run writes the recommendation.
func TestRoundOfOpinionsWithADisputedPoint(t *testing.T) {
	w := newWorld(t, 1)
	// The task waits in the backlog, so only the round runs.
	task := post[gen.Task](w, "/tasks", map[string]any{"project_id": w.project.Id, "title": "Add a rate limit", "description": "Please.", "state": "backlog"}, http.StatusCreated)
	before := w.task(task.Id)

	reactions := `{"outcome":"reactions","comment":"c","reactions":[{"id":"p1","reaction":"disagree","reason":"Load differs."}]}`
	w.script(
		ok(result("opinion", "First view.")), ok(result("opinion", "Second view.")),
		ok(`{"outcome":"summary","comment":"c","agreed":[{"statement":"Answer 429.","opinions":[1,2]}],
			"disputed":[{"id":"p1","statement":"It needs a setting.","positions":[{"number":1,"position":"No."},{"number":2,"position":"Yes."}]}],
			"recommendation":"Do it.","decision":"Start now?"}`),
		ok(reactions), ok(reactions),
		ok(`{"outcome":"recommendation","comment":"c","recommendation":"Make it a setting.","decision":"Which number?"}`),
	)
	path := "/tasks/" + task.Id.String() + "/opinions"
	post[gen.OpinionRound](w, path, map[string]any{"models": []map[string]any{
		{"provider": "claude", "model": "opus"}, {"provider": "claude", "model": "sonnet"},
	}}, http.StatusCreated)

	var round gen.OpinionRound
	w.eventually("the round is done", func() bool {
		round = get[gen.OpinionRoundList](w, path).Items[0]
		return round.State != gen.OpinionRoundStateRunning
	})
	if round.State != gen.OpinionRoundStateDone || round.FailureDetail != nil || len(round.Disputed) != 1 || len(round.Agreed) != 1 ||
		round.Recommendation == nil || *round.Recommendation != "Make it a setting." {
		t.Fatalf("round = %+v", round)
	}
	for _, o := range round.Opinions {
		if o.State != gen.OpinionRunStateSucceeded || o.Text == nil || !strings.HasSuffix(*o.Text, "view.") || o.SessionId == nil {
			t.Errorf("opinion = %+v", o)
		}
	}
	if n := w.starts(); n != 6 {
		t.Errorf("%d runs started, want 6", n)
	}
	// The first two runs see only the task.
	if strings.Contains(w.brief(2), "First view.") {
		t.Error("a model got the answer of another one")
	}
	if after := w.task(task.Id); after.State != before.State || after.CurrentRunId != nil {
		t.Errorf("the task moved: %+v", after)
	}
}

// The orchestrator proposes a round with its token, a person accepts it and
// takes it back while the models run: their runs stop on the runner.
func TestAProposedRoundIsAcceptedAndTakenBack(t *testing.T) {
	w := newWorld(t, 2)
	task := post[gen.Task](w, "/tasks", map[string]any{"project_id": w.project.Id, "title": "Add a rate limit", "state": "backlog"}, http.StatusCreated)
	w.script(agentEntry{Mode: "hang"}, agentEntry{Mode: "hang"})
	mode := gen.ModeExternal
	if status, data := w.do(http.MethodPatch, "/orchestrator", gen.OrchestratorUpdate{Mode: &mode}); status != http.StatusOK {
		t.Fatalf("turn on: %d %s", status, data)
	}
	secret := post[gen.OrchestratorTokenCreated](w, "/orchestrator/token", nil, http.StatusCreated).Token
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e").WithReason("Two views help.")

	opus, sonnet := "opus", "sonnet"
	_, err := c.AskModels(t.Context(), task.Id, []gen.RunChoice{{Provider: "claude", Model: &opus}, {Provider: "claude", Model: &sonnet}})
	var proposed *windkraftcli.ProposedError
	if !errors.As(err, &proposed) {
		t.Fatalf("AskModels = %v, want a proposal", err)
	}
	entry := "/orchestrator/log/" + proposed.Entry.Id.String()
	post[gen.OrchestratorLogEntry](w, entry+"/accept", nil, http.StatusOK)
	w.eventually("both models run", func() bool { return w.starts() >= 2 })
	post[gen.OrchestratorLogEntry](w, entry+"/take-back", nil, http.StatusOK)

	path := "/tasks/" + task.Id.String() + "/opinions"
	if round := get[gen.OpinionRoundList](w, path).Items[0]; round.State != gen.OpinionRoundStateCanceled || !round.ByOrchestrator {
		t.Fatalf("round = %+v", round)
	}
	w.eventually("both runs are stopped", func() bool {
		var n int
		err := w.pool.QueryRow(t.Context(), "SELECT count(*) FROM runs WHERE state = 'stopped'").Scan(&n)
		return err == nil && n == 2
	})
}

// The real runner reports its list, and the server gives it no run about another repository.
func TestRoundOfOpinionsAboutARepositoryTheRunnerDoesNotAllow(t *testing.T) {
	w := newWorld(t, 1)
	w.stopRunner()
	w.waitConnected(false)
	w.repositories = []string{"example/docs"}
	w.startRunner(w.token)
	w.waitConnected(true)

	task := post[gen.Task](w, "/tasks", map[string]any{"project_id": w.project.Id, "title": "Add a rate limit", "description": "Please.", "state": "backlog"}, http.StatusCreated)
	path := "/tasks/" + task.Id.String() + "/opinions"
	post[gen.OpinionRound](w, path, map[string]any{"models": []map[string]any{
		{"provider": "claude", "model": "opus"}, {"provider": "claude", "model": "sonnet"},
	}}, http.StatusCreated)

	var round gen.OpinionRound
	w.eventually("the round failed", func() bool {
		round = get[gen.OpinionRoundList](w, path).Items[0]
		return round.State != gen.OpinionRoundStateRunning
	})
	for _, o := range round.Opinions {
		if o.LeftOut == nil || *o.LeftOut != gen.OpinionLeftOutRepositoryNotAllowed {
			t.Errorf("opinion = %+v", o)
		}
	}
	if n := w.starts(); n != 0 {
		t.Errorf("the agent started %d times, want 0", n)
	}
}
