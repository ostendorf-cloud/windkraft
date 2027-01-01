// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func (e *schedEnv) interrupt(run uuid.UUID) {
	e.t.Helper()
	why := "the runner shut down"
	if err := e.run(engine.RunFinished{Interrupted: true, Error: &why}, run); err != nil {
		e.t.Fatal(err)
	}
}

func TestARestartIsNoFailureOfATurn(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	e.say("Fix it")
	e.interrupt(e.turn().RunID)
	e.interrupt(e.turn().RunID)
	e.finishRun(e.turn().RunID, "not json")
	e.interrupt(e.turn().RunID)
	e.interrupt(e.turn().RunID)
	e.interrupt(e.turn().RunID)
	e.noTurn()
	if got := e.turns()[0]; got.State != gen.TurnFailed || got.FailureDetail == nil || !strings.Contains(*got.FailureDetail, "3 times in a row") {
		t.Errorf("turn = %+v", got)
	}
}

func TestARestartIsNoFailureOfAnOpinion(t *testing.T) {
	t.Parallel()
	e := newOpinionEnv(t, 4)
	e.askModels("alpha", "beta")
	s := e.runs(2)
	e.finishRun(s[1].RunID, opinionText("Beta."))
	e.interrupt(s[0].RunID)
	e.interrupt(e.runs(1)[0].RunID)
	e.interrupt(e.runs(1)[0].RunID)
	e.runs(0)
	if o := e.round().Opinions[0]; o.State != gen.OpinionRunStateLeftOut || o.Detail == nil || !strings.Contains(*o.Detail, "3 times in a row") {
		t.Errorf("opinion = %+v", o)
	}
}

func TestPlaceholderTurn(t *testing.T) {
	t.Parallel()
	for name, r := range map[string]string{
		"decide":  `{"outcome":"decide","comment":"placeholder"}`,
		"blocked": `{"outcome":"blocked","comment":"TODO."}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newConversationEnv(t)
			e.say("Go")
			run := e.turn().RunID
			e.finishRun(run, r)
			e.failure(run, "invalid_result")
		})
	}
}

func (e *schedEnv) failure(run uuid.UUID, want string) (detail string) {
	e.t.Helper()
	var f, d *string
	if err := e.pool.QueryRow(e.t.Context(), "SELECT failure, failure_detail FROM runs WHERE id = $1", run).Scan(&f, &d); err != nil {
		e.t.Fatal(err)
	}
	if f == nil || *f != want {
		e.t.Errorf("failure = %v, want %s", deref(f), want)
	}
	return deref(d)
}

func TestPlaceholderSummary(t *testing.T) {
	t.Parallel()
	for _, c := range []string{strings.Replace(summary(false), "Read both.", "placeholder", 1), `{"outcome":"blocked","comment":"tbd"}`} {
		e := newOpinionEnv(t, 4)
		e.opinions()
		run := e.runs(1)[0].RunID
		e.finishRun(run, c)
		e.failure(run, "invalid_result")
	}
}

func TestUnknownBodyField(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(e *conversationEnv) map[string]any{
		"field": func(e *conversationEnv) map[string]any {
			a := e.create("x")
			a["body"].(map[string]any)["nope"] = 1
			return a
		},
		"body of an action without one": func(*conversationEnv) map[string]any {
			return map[string]any{"operation": "retryTask", "task_id": uuid.New(), "reason": "r", "body": map[string]any{"nope": 1}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newConversationEnv(t)
			_, start := e.decide("Go.")
			e.finish(start, done(map[string]any{"actions": []any{change(e)}}))
			e.failure(start.RunID, "invalid_result")
		})
	}
}

func TestATurnReportsItsWait(t *testing.T) {
	t.Parallel()
	e := newAlarmEnv(t, 0)
	e.workflow("flow", "build")
	runner := e.runnerOf("r1", "personal", 1, true)
	decode[gen.Orchestrator](t, e.do(http.MethodPatch, "/orchestrator", map[string]any{"mode": "built-in"}), http.StatusOK)
	decode[gen.OrchestratorMessage](t, e.do(http.MethodPost, "/orchestrator/messages", map[string]any{"body": "Hi"}), http.StatusCreated)
	e.clock.Advance(10 * time.Minute)
	e.exec("UPDATE runners SET last_seen_at = $1 WHERE id = $2", e.clock.Now(), runner)
	e.tick()
	// The message was stored a moment after the clock of the test began.
	if _, started, _ := e.obs.snapshot(); len(started) != 1 || !strings.HasPrefix(started[0], "claude/9m") && !strings.HasPrefix(started[0], "claude/10m") {
		t.Errorf("started = %v", started)
	}
}

func TestPlaceholderSecondRound(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]func(e *opinionEnv) uuid.UUID{
		"reaction": func(e *opinionEnv) uuid.UUID {
			run := e.runs(2)[0].RunID
			e.finishRun(run, strings.Replace(reactions("agree", "agree"), `"comment":"c"`, `"comment":"placeholder"`, 1))
			return run
		},
		"recommendation": func(e *opinionEnv) uuid.UUID {
			for _, s := range e.runs(2) {
				e.finishRun(s.RunID, reactions("agree", "disagree"))
			}
			run := e.runs(1)[0].RunID
			e.finishRun(run, `{"outcome":"recommendation","comment":"TBD","recommendation":"Do it.","decision":"Start now?"}`)
			return run
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newOpinionEnv(t, 4)
			e.opinions()
			e.finishRun(e.runs(1)[0].RunID, summary(true))
			e.failure(answer(e), "invalid_result")
		})
	}
}

// The wait of a turn after Try again starts at the retry, however old its events
// are.
func TestATriedAgainTurnWaitsSinceTheRetry(t *testing.T) {
	t.Parallel()
	e := newAlarmEnv(t, 0)
	e.workflow("flow", "build")
	e.runnerOf("r1", "personal", 1, true)
	decode[gen.Orchestrator](t, e.do(http.MethodPatch, "/orchestrator", map[string]any{"mode": "built-in"}), http.StatusOK)
	decode[gen.OrchestratorMessage](t, e.do(http.MethodPost, "/orchestrator/messages", map[string]any{"body": "Hi"}), http.StatusCreated)
	for range 2 {
		e.tick()
		e.hub.mu.Lock()
		run := e.hub.starts[len(e.hub.starts)-1].RunID
		e.hub.mu.Unlock()
		e.exec("UPDATE runs SET usage_requests=1, usage_input_tokens=10,usage_cache_creation_tokens=0,usage_cache_read_tokens=0,usage_output_tokens=0,usage_costed_requests=0,usage_cost_micros=0 WHERE id=$1", run)
		e.finishRun(run, "not json")
		e.finishRun(run, "not json")
	}
	e.obs.mu.Lock()
	tokens := e.obs.inputTokens
	e.obs.mu.Unlock()
	if ended, _, _ := e.obs.snapshot(); len(ended) != 2 || tokens != 20 {
		t.Fatalf("after replay: ended %v, input tokens %d", ended, tokens)
	}
	turns := decode[gen.OrchestratorTurnList](t, e.do(http.MethodGet, "/orchestrator/turns", nil), http.StatusOK).Items
	if len(turns) != 1 || turns[0].State != gen.TurnFailed {
		t.Fatalf("turns = %+v", turns)
	}
	e.exec("UPDATE orchestrator_events SET due_at = due_at - interval '1 hour', updated_at = updated_at - interval '1 hour'")
	decode[gen.OrchestratorTurn](t, e.do(http.MethodPost, "/orchestrator/turns/"+turns[0].Id.String()+"/retry", nil), http.StatusOK)
	e.tick()
	_, started, _ := e.obs.snapshot()
	if len(started) != 3 {
		t.Fatalf("started = %v", started)
	}
	agentType, wait, _ := strings.Cut(started[2], "/")
	if d, err := time.ParseDuration(wait); err != nil || agentType != "claude" || d >= time.Minute {
		t.Errorf("started = %v", started)
	}
}

type refusingTurns struct {
	engine.Turns
	message sqlcgen.InsertOrchestratorMessageParams
}

func (r refusingTurns) Store(ctx context.Context, tx *engine.Tx, _ sqlcgen.OrchestratorTurn, _ string) (bool, error) {
	_, err := tx.Queries().InsertOrchestratorMessage(ctx, r.message)
	return false, err
}

func TestARefusalOfTheDatabaseNamesItsRule(t *testing.T) {
	t.Parallel()
	gone := uuid.New()
	for name, tc := range map[string]struct {
		m             sqlcgen.InsertOrchestratorMessageParams
		failure, rule string
	}{
		"foreign key": {sqlcgen.InsertOrchestratorMessageParams{Author: "orchestrator", TurnID: &gone, Body: "x"}, "runner_error", "orchestrator_messages_turn_id_fkey"},
		"check":       {sqlcgen.InsertOrchestratorMessageParams{Author: "orchestrator", Body: ""}, "invalid_result", "orchestrator_messages_body_check"},
		"encoding":    {sqlcgen.InsertOrchestratorMessageParams{Author: "orchestrator", Body: "a\x00"}, "invalid_result", "22021"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newConversationEnv(t)
			e.svc.SetTurns(refusingTurns{e.api.Orchestrator(), tc.m})
			e.say("Go")
			run := e.turn().RunID
			e.finishRun(run, `{"outcome":"decide","comment":"Look."}`)
			d := e.failure(run, tc.failure)
			t.Logf("detail %q", d)
			if !strings.Contains(e.logs.String(), tc.rule) {
				t.Errorf("the log lacks %s", tc.rule)
			}
		})
	}
}

// A runner that connects without the run interrupted it.
func TestARunTheRunnerDoesNotListIsNoFailure(t *testing.T) {
	t.Parallel()
	forget := func(e *schedEnv, runner uuid.UUID) {
		e.t.Helper()
		if _, err := e.svc.Reports().RunnerConnected(e.t.Context(), runner, engine.Hello{}); err != nil {
			e.t.Fatal(err)
		}
	}
	t.Run("turn", func(t *testing.T) {
		t.Parallel()
		e := newConversationEnv(t)
		e.say("Fix it")
		e.turn()
		forget(e.schedEnv, e.runner)
		e.turn()
		forget(e.schedEnv, e.runner)
		e.turn()
	})
	t.Run("opinion", func(t *testing.T) {
		t.Parallel()
		e := newOpinionEnv(t, 4)
		e.askModels("alpha", "beta")
		e.runs(2)
		forget(e.schedEnv, e.runner)
		e.runs(2)
		forget(e.schedEnv, e.runner)
		e.runs(2)
	})
}

func TestAnInterruptedOpinionWaitsAnew(t *testing.T) {
	t.Parallel()
	e := newOpinionEnv(t, 4)
	e.askModels("alpha", "beta")
	s := e.runs(2)
	e.finishRun(s[1].RunID, opinionText("Beta."))
	e.clock.Advance(90 * time.Minute)
	e.interrupt(s[0].RunID)
	e.hub.disconnect(e.runner)
	e.clock.Advance(60 * time.Minute)
	e.tick()
	if o := e.round().Opinions[0]; o.State == gen.OpinionRunStateLeftOut {
		t.Errorf("opinion = %+v", o)
	}
}

func TestReplayInvalidResult(t *testing.T) {
	t.Parallel()
	const raw = `{"outcome":"blocked","comment":"No access.","ignored":"\u0000"}`
	e := newConversationEnv(t)
	e.say("Go")
	start := e.turn()
	run := start.RunID
	e.finishRun(run, raw)
	retry := e.turn()
	if retry.SessionID != start.SessionID || retry.ReadToken == "" || retry.ReadToken == start.ReadToken {
		t.Fatal("retry must reuse the session with a fresh token")
	}
	var attempt int
	if err := e.pool.QueryRow(t.Context(), "SELECT attempt FROM runs WHERE id=$1", retry.RunID).Scan(&attempt); err != nil || attempt != 2 {
		t.Fatalf("retry attempt = %d, %v", attempt, err)
	}
	e.finishRun(run, raw)
	if !strings.Contains(e.failure(run, "invalid_result"), "NUL") {
		t.Fatal("missing NUL diagnostic")
	}
	e.finishRun(retry.RunID, okResult("done"))
	e.tick()
	if turns := e.turns(); len(turns) != 1 || turns[0].State != gen.TurnDone {
		t.Fatalf("turns = %+v", turns)
	}
	o := newOpinionEnv(t, 4)
	o.askModels("alpha", "beta")
	starts := o.runs(2)
	o.finishRun(starts[0].RunID, raw)
	o.finishRun(starts[0].RunID, raw)
	o.finishRun(starts[1].RunID, opinionText("Beta."))
	o.runs(0)
	if got := o.round().Opinions[0]; got.State != gen.OpinionRunStateLeftOut || got.Detail == nil || !strings.Contains(*got.Detail, "NUL") {
		t.Fatalf("opinion = %+v", got)
	}
}
