// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// askingEnv is an opinionEnv with the token of the orchestrator.
type askingEnv struct {
	*opinionEnv
	token string
}

func newAskingEnv(t *testing.T, slots int) *askingEnv {
	t.Helper()
	e := newOpinionEnv(t, slots)
	return &askingEnv{opinionEnv: e, token: e.orchestratorToken()}
}

func (e *askingEnv) path() string { return "/tasks/" + e.task.Id.String() + "/opinions" }

func (e *askingEnv) authority(mode string) {
	e.t.Helper()
	decode[gen.Orchestrator](e.t, e.do(http.MethodPatch, "/orchestrator", map[string]any{
		"authority": []map[string]any{{"key": "opinions", "mode": mode}},
	}), http.StatusOK)
}

func (e *askingEnv) propose(body any) gen.OrchestratorLogEntry {
	e.t.Helper()
	return decode[gen.OrchestratorLogEntry](e.t, e.asToken(e.token, http.MethodPost, e.path(), "Two views help.", body), http.StatusAccepted)
}

func (e *askingEnv) accept(entry gen.OrchestratorLogEntry) gen.OrchestratorLogEntry {
	e.t.Helper()
	return decode[gen.OrchestratorLogEntry](e.t, e.decide(entry.Id, "accept", nil), http.StatusOK)
}

func (e *askingEnv) rounds() []gen.OpinionRound {
	e.t.Helper()
	return decode[gen.OpinionRoundList](e.t, e.do(http.MethodGet, e.path(), nil), http.StatusOK).Items
}

func models(names ...string) map[string]any { return map[string]any{"models": modelChoices(names...)} }

func modelNames(r gen.OpinionRound) []string {
	var out []string
	for _, o := range r.Opinions {
		out = append(out, *o.Run.Model)
	}
	return out
}

func (e *askingEnv) refusedBack(entry gen.OrchestratorLogEntry) {
	e.t.Helper()
	got := e.newest()
	if got.TakeBack.Possible || got.TakeBack.Reason == nil || *got.TakeBack.Reason != gen.TakeBackRoundFinished {
		e.t.Errorf("take_back = %+v", got.TakeBack)
	}
	p := expectProblem(e.t, e.decide(entry.Id, "take-back", nil), http.StatusConflict, gen.InvalidState)
	if p.Detail == nil || *p.Detail != string(gen.TakeBackRoundFinished) {
		e.t.Errorf("problem = %+v", p)
	}
}

func TestARoundOfTheOrchestratorWaitsForAPerson(t *testing.T) {
	t.Parallel()
	e := newAskingEnv(t, 4)
	expectProblem(t, e.asToken(e.token, http.MethodPost, e.path(), "", models("alpha", "beta")), http.StatusUnprocessableEntity, gen.ValidationFailed)
	// Without models here and in the setting there is nothing to propose.
	expectProblem(t, e.asToken(e.token, http.MethodPost, e.path(), "why", nil), http.StatusBadRequest, gen.ValidationFailed)
	if got := e.entries(""); len(got) != 0 {
		t.Fatalf("entries = %+v", got)
	}

	entry := e.propose(models("alpha", "beta"))
	if again := e.propose(models("alpha", "beta")); again.Id != entry.Id {
		t.Errorf("the same proposal made a second entry %s", again.Id)
	}
	if entry.State != gen.EntryProposed || entry.Key != gen.KeyOpinions {
		t.Fatalf("entry = %+v", entry)
	}
	if n := e.count("SELECT (SELECT count(*) FROM opinion_rounds) + (SELECT count(*) FROM sessions)"); n != 0 {
		t.Fatalf("%d rounds and sessions before a person accepted", n)
	}
	e.runs(0)

	got := e.accept(entry)
	round := e.round()
	if got.State != gen.EntryDone || !got.TakeBack.Possible || got.TakeBack.CommentRequired || got.TakeBack.ConfirmRequired ||
		got.Result == nil || (*got.Result)["round_id"] != round.Id.String() {
		t.Errorf("accepted = %+v", got)
	}
	if !round.ByOrchestrator || round.RequestedBy != nil || round.State != gen.OpinionRoundStateRunning {
		t.Errorf("round = %+v", round)
	}
	// The orchestrator reads the rounds.
	decode[gen.OpinionRoundList](t, e.asToken(e.token, http.MethodGet, e.path(), "", nil), http.StatusOK)

	// While it runs another proposal cannot be accepted and stays open.
	second := e.propose(models("gamma", "delta"))
	expectProblem(t, e.decide(second.Id, "accept", nil), http.StatusConflict, gen.Conflict)
	if open := e.entries("?state=proposed"); len(open) != 1 || open[0].Id != second.Id {
		t.Errorf("open proposals = %+v", open)
	}
	decode[gen.OrchestratorLogEntry](t, e.decide(second.Id, "decline", nil), http.StatusOK)
	if got := e.rounds(); len(got) != 1 {
		t.Errorf("rounds = %d after a declined proposal", len(got))
	}
}

func TestTheAuthorityDecidesARound(t *testing.T) {
	t.Parallel()
	e := newAskingEnv(t, 4)
	e.authority("never")
	expectProblem(t, e.asToken(e.token, http.MethodPost, e.path(), "why", models("alpha", "beta")), http.StatusForbidden, gen.Forbidden)
	if got := e.newest(); got.State != gen.EntryRefused || len(e.rounds()) != 0 {
		t.Fatalf("entry = %+v, rounds = %d", got, len(e.rounds()))
	}

	e.authority("alone")
	round := decode[gen.OpinionRound](t, e.asToken(e.token, http.MethodPost, e.path(), "why", models("alpha", "beta")), http.StatusCreated)
	if !round.ByOrchestrator || len(round.Opinions) != 2 {
		t.Errorf("round = %+v", round)
	}
	done := e.entries("?state=done")
	if len(done) != 1 || (*done[0].Result)["round_id"] != round.Id.String() {
		t.Errorf("entries = %+v", done)
	}
}

func TestAProposalAsksTheModelsItShows(t *testing.T) {
	t.Parallel()
	e := newAskingEnv(t, 4)
	e.newAccount("work")
	e.exec(`UPDATE settings SET opinion_runs = '[{"provider":"claude","model":"alpha","account":"work"},{"provider":"claude","model":"beta"}]'`)
	entry := e.propose(nil)
	e.exec(`UPDATE settings SET opinion_runs = '[{"provider":"claude","model":"gamma"},{"provider":"claude","model":"delta"}]'`)
	// A rename of an account reaches the open proposal.
	if rec := e.patchAccount("work", map[string]any{"name": "office"}); rec.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body.String())
	}
	// The same proposal under the new name is still the same entry.
	if again := e.propose(map[string]any{"models": []map[string]any{
		{"provider": "claude", "model": "alpha", "account": "office"}, {"provider": "claude", "model": "beta"},
	}}); again.Id != entry.Id {
		t.Errorf("a second entry %s", again.Id)
	}
	e.accept(entry)
	round := e.round()
	if got := modelNames(round); !slices.Equal(got, []string{"alpha", "beta"}) {
		t.Fatalf("models = %v", got)
	}
	if a := round.Opinions[0].Run.Account; a == nil || *a != "office" {
		t.Errorf("account = %v", a)
	}
}

// A rename can make two open proposals ask the same models. It still succeeds,
// and a person decides both.
func TestARenameThatMakesTwoProposalsEqual(t *testing.T) {
	t.Parallel()
	e := newAskingEnv(t, 4)
	on := func(account string) map[string]any {
		return map[string]any{"models": []map[string]any{
			{"provider": "claude", "model": "alpha", "account": account}, {"provider": "claude", "model": "beta"},
		}}
	}
	e.newAccount("office")
	first := e.propose(on("office"))
	if rec := e.do(http.MethodDelete, "/provider-accounts/office", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	e.newAccount("work")
	second := e.propose(on("work"))
	if rec := e.patchAccount("work", map[string]any{"name": "office"}); rec.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body.String())
	}
	if open := e.entries("?state=proposed"); len(open) != 2 {
		t.Fatalf("open proposals = %+v", open)
	}
	if again := e.propose(on("office")); again.Id != first.Id {
		t.Errorf("a third entry %s", again.Id)
	}
	e.accept(second)
	decode[gen.OrchestratorLogEntry](t, e.decide(first.Id, "decline", nil), http.StatusOK)
}

// A start frame that fails while a round is canceled locks the round before the
// session, as the cancel does. The other order is a deadlock.
func TestAFailedStartAndACancelDoNotDeadlock(t *testing.T) {
	t.Parallel()
	e := newAskingEnv(t, 4)
	round := e.askModels("alpha", "beta")
	ctx := t.Context()
	cancel, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cancel.Rollback(ctx) }()
	var once sync.Once
	e.hub.failStart = engine.ErrRunnerGone
	e.hub.onStart = func() {
		once.Do(func() {
			if _, err := cancel.Exec(ctx, "SELECT id FROM opinion_rounds WHERE id = $1 FOR UPDATE", round.Id); err != nil {
				t.Errorf("lock the round: %v", err)
			}
		})
	}
	tick := make(chan error, 1)
	go func() { tick <- e.svc.Tick(ctx) }()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if e.count("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'") > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the failed start does not wait for the round")
		}
	}
	// What the cancel does next.
	if _, err := cancel.Exec(ctx, "UPDATE sessions SET ended = true WHERE opinion_job_id IN (SELECT id FROM opinion_jobs WHERE round_id = $1)", round.Id); err != nil {
		t.Fatalf("end the sessions: %v", err)
	}
	if err := cancel.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := <-tick; err != nil {
		t.Fatalf("tick: %v", err)
	}
}

func TestTakingBackCancelsARunningRound(t *testing.T) {
	t.Parallel()
	e := newAskingEnv(t, 2)
	entry := e.accept(e.propose(models("alpha", "beta", "gamma")))
	starts := e.runs(2)

	got := decode[gen.OrchestratorLogEntry](t, e.decide(entry.Id, "take-back", nil), http.StatusOK)
	if got.State != gen.EntryTakenBack {
		t.Errorf("entry = %+v", got)
	}
	if len(e.hub.stops) != 2 || !slices.Contains(e.hub.stops, starts[0].RunID) || !slices.Contains(e.hub.stops, starts[1].RunID) {
		t.Errorf("stops = %v", e.hub.stops)
	}
	round := e.round()
	if round.State != gen.OpinionRoundStateCanceled || round.FinishedAt == nil {
		t.Fatalf("round = %+v", round)
	}
	for _, o := range round.Opinions {
		if o.State != gen.OpinionRunStateCanceled {
			t.Errorf("opinion = %+v", o)
		}
	}
	if n := e.count("SELECT count(*) FROM sessions WHERE NOT ended"); n != 0 {
		t.Errorf("%d sessions are still alive", n)
	}

	// A result that arrives later changes nothing. Its cost counts.
	e.finishRun(starts[0].RunID, opinionText("Too late."))
	e.cost(starts[0].RunID, 2_000_000)
	later := e.round()
	if later.State != gen.OpinionRoundStateCanceled || later.Opinions[0].Text != nil || later.CostUsd == nil || *later.CostUsd != 2 {
		t.Errorf("round = %+v", later)
	}
	e.runs(0)
	e.askModels("delta", "epsilon")
}

func TestAnEndedRoundCannotBeTakenBack(t *testing.T) {
	t.Parallel()
	for name, results := range map[string][]string{
		"done":   {opinionText("Yes."), opinionText("No.")},
		"failed": {`{"outcome":"blocked","comment":"no"}`, `{"outcome":"blocked","comment":"no"}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newAskingEnv(t, 4)
			entry := e.accept(e.propose(models("alpha", "beta")))
			for i, s := range e.runs(2) {
				e.finishRun(s.RunID, results[i])
			}
			if name == "done" {
				e.finishRun(e.runs(1)[0].RunID, summary(false))
			}
			if got := e.round(); string(got.State) != name {
				t.Fatalf("round = %+v", got)
			}
			e.refusedBack(entry)
		})
	}
}

func TestTheLastRunAndTheTakeBackDoNotBothWin(t *testing.T) {
	t.Parallel()
	e := newAskingEnv(t, 4)
	for range 5 {
		entry := e.accept(e.propose(models("alpha", "beta")))
		starts := e.runs(2)
		e.finishRun(starts[0].RunID, opinionText("Yes."))
		e.finishRun(starts[1].RunID, opinionText("No."))
		last := e.runs(1)[0]

		var wg sync.WaitGroup
		var code int
		wg.Add(2)
		go func() {
			defer wg.Done()
			e.finishRun(last.RunID, summary(false))
		}()
		go func() {
			defer wg.Done()
			code = e.decide(entry.Id, "take-back", nil).Code
		}()
		wg.Wait()
		state := e.round().State
		tookBack := code == http.StatusOK && state == gen.OpinionRoundStateCanceled
		finished := code == http.StatusConflict && state == gen.OpinionRoundStateDone
		if !tookBack && !finished {
			t.Fatalf("take back = %d, round = %s", code, state)
		}
	}
}
