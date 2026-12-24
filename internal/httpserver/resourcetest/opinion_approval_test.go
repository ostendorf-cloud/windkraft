// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/notify"
)

// quietNotifier stores notifications and never starts a worker, so a test
// expands them itself.
type quietNotifier struct{ *notify.Service }

func (quietNotifier) Wake() {}

type sentNothing struct{}

func (sentNothing) Send(context.Context, notify.Delivery, notify.Message) notify.Result {
	return notify.Result{OK: true}
}

// approvalEnv is a server with a concept task and two users of the channels.
type approvalEnv struct {
	*opinionEnv
	sender *notify.Service
	flow   uuid.UUID
}

// newApprovalEnv starts with two models in opinion_runs. The concept task is
// e.task and has not started. A non-empty copyName uses a copy of the built-in
// Concept.
func newApprovalEnv(t *testing.T, copyName string) *approvalEnv {
	t.Helper()
	hub, clk := newFakeHub(), newClock()
	a := &approvalEnv{}
	base := newEnvOptions(t, hub, clk.Now, nil, func(o *engine.Options) {
		a.sender = notify.New(notify.Options{
			Pool: o.Pool, Now: clk.Now, Logger: o.Logger,
			Channels: map[string]notify.Channel{notify.ChannelPush: sentNothing{}, notify.ChannelWebhook: sentNothing{}},
		})
		o.Notify = quietNotifier{a.sender}
	})
	a.opinionEnv = &opinionEnv{schedEnv: &schedEnv{env: base, hub: hub, clock: clk}}
	concept := a.builtins()["Concept"]
	a.flow = concept.Id
	if copyName != "" {
		copied := decode[gen.Workflow](t, a.do(http.MethodPost, "/workflows/"+concept.Id.String()+"/copy", map[string]any{"name": copyName}), http.StatusCreated)
		a.flow = copied.Id
	}
	a.project = a.schedEnv.project("shop", a.workflows()["Default"].Id)
	a.runner = a.runnerOf("r1", "personal", 4, true)
	a.models("alpha", "beta")
	a.exec("INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, locale) VALUES ($1, 'https://push.example.com/1', 'k', 'a', 'en-US')", a.user.ID)
	a.exec("INSERT INTO user_webhooks (user_id, url, secret, enabled) VALUES ($1, 'https://example.com/h', 's', true)", a.user.ID)
	a.task = a.taskIn(a.project.Id, a.flow, "Add invoices")
	return a
}

func (a *approvalEnv) models(names ...string) {
	a.t.Helper()
	raw, err := json.Marshal(modelChoices(names...))
	if err != nil {
		a.t.Fatal(err)
	}
	a.exec("UPDATE settings SET opinion_runs = $1", raw)
}

// stepRun ticks and ends the one run of the task that starts with a result.
func (a *approvalEnv) stepRun(result map[string]any) {
	a.t.Helper()
	a.tick()
	start := a.hub.startOf(a.t, a.task.Id)
	raw, err := json.Marshal(result)
	if err != nil {
		a.t.Fatal(err)
	}
	a.finishRun(start.RunID, string(raw))
	a.task = a.getTask(a.task.Id)
}

// write writes the concept text and waits at the approval.
func (a *approvalEnv) write(text string) {
	a.t.Helper()
	a.stepRun(map[string]any{"outcome": "written", "comment": "Wrote: " + text, "description": text})
	if stepOf(a.task) != "concept_approval" || a.task.PendingRequest == nil {
		a.t.Fatalf("task = %+v, want it to wait at the concept approval", a.task)
	}
}

// concept walks the new task to its first approval.
func (a *approvalEnv) concept(text string) {
	a.t.Helper()
	a.apply(a.task.Id, engine.Command{Kind: engine.CmdStart})
	a.stepRun(map[string]any{"outcome": "no_questions", "comment": "None."})
	a.write(text)
}

func (a *approvalEnv) answerTask(outcome string) {
	a.t.Helper()
	body := map[string]any{"request_id": a.task.PendingRequest.Id, "outcome": outcome, "comment": "Because."}
	a.task = decode[gen.Task](a.t, a.do(http.MethodPost, respondPath(a.task), body), http.StatusOK)
}

func (a *approvalEnv) rounds() []gen.OpinionRound {
	a.t.Helper()
	return decode[gen.OpinionRoundList](a.t, a.do(http.MethodGet, "/tasks/"+a.task.Id.String()+"/opinions", nil), http.StatusOK).Items
}

// deliveries expands what is due and returns the deliveries of the messages
// about an approval.
func (a *approvalEnv) deliveries() int {
	a.t.Helper()
	if err := a.sender.Expand(a.t.Context()); err != nil {
		a.t.Fatal(err)
	}
	return a.count("SELECT count(*) FROM notification_deliveries d JOIN notifications n ON n.id = d.notification_id WHERE n.reason = 'human_step'")
}

func (a *approvalEnv) stops() []uuid.UUID {
	a.hub.mu.Lock()
	defer a.hub.mu.Unlock()
	return slices.Clone(a.hub.stops)
}

func TestAnApprovalOfAPersonStartsARound(t *testing.T) {
	t.Parallel()
	for name, copyName := range map[string]string{"the built-in Concept": "", "a copy": "Own concept"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newApprovalEnv(t, copyName)
			a.concept("Let people pay by invoice.")
			rounds := a.rounds()
			if len(rounds) != 1 {
				t.Fatalf("rounds = %+v", rounds)
			}
			r := rounds[0]
			if !r.ForApproval || r.RequestedBy != nil || r.State != gen.OpinionRoundStateRunning || len(r.Opinions) != 2 {
				t.Errorf("round = %+v", r)
			}
			// The models read the new text and the comment of the step that wrote it.
			for _, s := range a.runs(2) {
				for _, want := range []string{"Let people pay by invoice.", "Wrote: Let people pay by invoice."} {
					if !strings.Contains(s.Brief, want) {
						t.Errorf("the brief lacks %q:\n%s", want, s.Brief)
					}
				}
			}
		})
	}
}

func TestOtherApprovalsAndNoModelsStartNoRound(t *testing.T) {
	t.Parallel()
	t.Run("an ordinary approval", func(t *testing.T) {
		t.Parallel()
		a := newApprovalEnv(t, "")
		_, project := a.taskFlow()
		a.task = a.started(project.Id)
		a.outcome(a.task.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "no_questions"})
		if got := a.getTask(a.task.Id); got.PendingRequest == nil || got.PendingRequest.Kind != gen.Approval {
			t.Fatalf("task = %+v", got)
		}
		if r := a.rounds(); len(r) != 0 {
			t.Errorf("rounds = %+v", r)
		}
		if n := a.deliveries(); n != 2 {
			t.Errorf("deliveries = %d, want push and webhook", n)
		}
	})
	t.Run("without models", func(t *testing.T) {
		t.Parallel()
		a := newApprovalEnv(t, "")
		a.exec("UPDATE settings SET opinion_runs = '[]'")
		a.concept("Text.")
		if r := a.rounds(); len(r) != 0 {
			t.Errorf("rounds = %+v", r)
		}
		if n := a.deliveries(); n != 2 {
			t.Errorf("deliveries = %d, want push and webhook", n)
		}
	})
}

func TestTheMessageAboutAnApprovalWaitsForTheRound(t *testing.T) {
	t.Parallel()
	t.Run("at most 30 minutes, and once", func(t *testing.T) {
		t.Parallel()
		a := newApprovalEnv(t, "")
		a.concept("Text.")
		inbox := decode[gen.InboxList](t, a.do(http.MethodGet, "/inbox", nil), http.StatusOK)
		if raw, _ := json.Marshal(inbox); !strings.Contains(string(raw), a.task.Id.String()) {
			t.Errorf("the task is not in the inbox: %s", raw)
		}
		starts := a.runs(2)
		for _, step := range []struct {
			after time.Duration
			want  int
		}{{0, 0}, {29*time.Minute + 59*time.Second, 0}, {time.Second, 2}} {
			a.clock.Advance(step.after)
			if n := a.deliveries(); n != step.want {
				t.Fatalf("deliveries after %v more = %d, want %d", step.after, n, step.want)
			}
		}
		// A summary that comes later sends no second message.
		a.finishRun(starts[0].RunID, opinionText("Yes."))
		a.finishRun(starts[1].RunID, opinionText("Yes."))
		a.finishRun(a.runs(1)[0].RunID, summary(false))
		if r := a.rounds()[0]; r.State != gen.OpinionRoundStateDone {
			t.Fatalf("round = %+v", r)
		}
		if n := a.deliveries(); n != 2 || a.count("SELECT count(*) FROM notifications WHERE reason = 'human_step'") != 1 {
			t.Errorf("deliveries after the summary = %d, want 2", n)
		}
	})
	for name, end := range map[string]func(a *approvalEnv){
		"a round that is done": func(a *approvalEnv) {
			starts := a.runs(2)
			a.finishRun(starts[0].RunID, opinionText("Yes."))
			a.finishRun(starts[1].RunID, opinionText("Yes."))
			a.finishRun(a.runs(1)[0].RunID, summary(false))
		},
		"a round that fails": func(a *approvalEnv) {
			for _, s := range a.runs(2) {
				a.finishRun(s.RunID, `{"outcome":"blocked","comment":"No."}`)
			}
		},
		"every model is left out": func(a *approvalEnv) {
			a.exec("INSERT INTO limit_pauses (account, agent_type, paused_until) VALUES ('personal', 'claude', $1)", a.clock.Now().Add(time.Hour))
			a.runs(0)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newApprovalEnv(t, "")
			a.concept("Text.")
			if n := a.deliveries(); n != 0 {
				t.Fatalf("deliveries while the round runs = %d", n)
			}
			a.clock.Advance(5 * time.Minute)
			end(a)
			if n := a.deliveries(); n != 2 {
				t.Errorf("deliveries = %d, want 2: %+v", n, a.rounds())
			}
		})
	}
}

func TestTheEndOfARequestEndsItsRound(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		end func(a *approvalEnv)
		// done: a message that the task is done still goes out.
		done int
	}{
		"approve": {end: func(a *approvalEnv) { a.answerTask("approve") }, done: 1},
		"reject":  {end: func(a *approvalEnv) { a.answerTask("reject") }},
		"defer": {end: func(a *approvalEnv) {
			decode[gen.Task](a.t, a.do(http.MethodPost, "/tasks/"+a.task.Id.String()+"/defer", nil), http.StatusOK)
		}},
		"cancel": {end: func(a *approvalEnv) {
			decode[gen.Task](a.t, a.do(http.MethodPost, "/tasks/"+a.task.Id.String()+"/cancel", nil), http.StatusOK)
		}},
		"a move": {end: func(a *approvalEnv) {
			a.apply(a.task.Id, engine.Command{Kind: engine.CmdAttention, Reason: "run_failed"})
			a.apply(a.task.Id, engine.Command{Kind: engine.CmdMove, StepKey: "concept", Person: "tester"})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newApprovalEnv(t, "")
			a.concept("Text.")
			starts := a.runs(2)
			c.end(a)
			r := a.rounds()[0]
			if r.State != gen.OpinionRoundStateCanceled || r.FinishedAt == nil || r.Opinions[0].State != gen.OpinionRunStateCanceled {
				t.Fatalf("round = %+v", r)
			}
			stopped := a.stops()
			for _, s := range starts {
				if !slices.Contains(stopped, s.RunID) {
					t.Errorf("no stop for the run %s", s.RunID)
				}
			}
			a.clock.Advance(31 * time.Minute)
			if n := a.count("SELECT count(*) FROM sessions WHERE opinion_job_id IS NOT NULL AND NOT ended"); n != 0 {
				t.Errorf("%d sessions of the round are alive", n)
			}
			a.deliveries()
			held := a.count("SELECT count(*) FROM notification_deliveries d JOIN notifications n ON n.id = d.notification_id WHERE n.held_until IS NOT NULL")
			done := a.count("SELECT count(*) FROM notification_deliveries d JOIN notifications n ON n.id = d.notification_id WHERE n.kind = 'done'")
			if held != 0 || done != 2*c.done {
				t.Errorf("deliveries of the held message = %d, of done = %d", held, done)
			}
		})
	}
}

// What arrives after the cancellation ends its run and changes nothing else.
func TestReportsOfACanceledRound(t *testing.T) {
	t.Parallel()
	for name, report := range map[string]func(a *approvalEnv, run uuid.UUID){
		"a result": func(a *approvalEnv, run uuid.UUID) { a.finishRun(run, opinionText("Late.")) },
		"a loss": func(a *approvalEnv, run uuid.UUID) {
			if err := a.svc.LoseRun(a.t.Context(), run, "gone", engine.LossNotReported); err != nil {
				a.t.Fatal(err)
			}
		},
		"a refusal": func(a *approvalEnv, run uuid.UUID) {
			// A runner refuses only a run it has not started.
			a.exec("UPDATE runs SET state = 'starting' WHERE id = $1", run)
			if ok, err := a.svc.Reports().RunRefused(a.t.Context(), a.runner, run, engine.Refusal{Reason: "no"}); err != nil || !ok {
				a.t.Fatalf("refused = %v, %v", ok, err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newApprovalEnv(t, "")
			a.concept("Text.")
			starts := a.runs(2)
			a.answerTask("approve")
			for _, s := range starts {
				report(a, s.RunID)
			}
			a.runs(0)
			r := a.rounds()[0]
			if r.State != gen.OpinionRoundStateCanceled || r.Opinions[0].State != gen.OpinionRunStateCanceled || r.Opinions[0].Text != nil || len(r.SummaryRuns) != 0 {
				t.Fatalf("round = %+v", r)
			}
			if n := a.count("SELECT count(*) FROM runs WHERE state IN ('starting', 'running')"); n != 0 {
				t.Errorf("%d runs have not ended", n)
			}
			a.cost(starts[0].RunID, 2_000_000)
			if r := a.rounds()[0]; r.CostUsd == nil || *r.CostUsd != 2 {
				t.Errorf("cost = %v", r.CostUsd)
			}
		})
	}
}

func TestANewTextStartsANewRound(t *testing.T) {
	t.Parallel()
	t.Run("a rewritten text", func(t *testing.T) {
		t.Parallel()
		a := newApprovalEnv(t, "")
		a.concept("First text.")
		a.answerTask("reject")
		a.write("Second text.")
		r := a.rounds()
		if len(r) != 2 || r[0].State != gen.OpinionRoundStateRunning || r[1].State != gen.OpinionRoundStateCanceled {
			t.Fatalf("rounds = %+v", r)
		}
		if n := a.deliveries(); n != 0 {
			t.Errorf("deliveries = %d, want the message to wait", n)
		}
	})
	t.Run("the same text after a rejection", func(t *testing.T) {
		t.Parallel()
		a := newApprovalEnv(t, "")
		a.concept("Same text.")
		a.answerTask("reject")
		a.write("Same text.")
		if r := a.rounds(); len(r) != 1 {
			t.Fatalf("rounds = %+v", r)
		}
		if n := a.deliveries(); n != 2 {
			t.Errorf("deliveries = %d, want the message at once", n)
		}
	})
	t.Run("the same text after the backlog", func(t *testing.T) {
		t.Parallel()
		a := newApprovalEnv(t, "")
		a.concept("Same text.")
		for _, op := range []string{"defer", "activate"} {
			decode[gen.Task](t, a.do(http.MethodPost, "/tasks/"+a.task.Id.String()+"/"+op, nil), http.StatusOK)
		}
		if r := a.rounds(); len(r) != 1 {
			t.Fatalf("rounds = %+v", r)
		}
		if n := a.deliveries(); n != 2 {
			t.Errorf("deliveries = %d, want the message at once", n)
		}
	})
	t.Run("a running round of a person is canceled", func(t *testing.T) {
		t.Parallel()
		a := newApprovalEnv(t, "")
		a.apply(a.task.Id, engine.Command{Kind: engine.CmdStart})
		a.askModels("gamma", "delta")
		a.tick()
		var asked []uuid.UUID
		a.hub.mu.Lock()
		for _, s := range a.hub.starts {
			if s.OpinionJobID != uuid.Nil {
				asked = append(asked, s.RunID)
			}
		}
		a.hub.mu.Unlock()
		if len(asked) != 2 {
			t.Fatalf("runs of the person's round = %d", len(asked))
		}
		a.stepRun(map[string]any{"outcome": "no_questions", "comment": "None."})
		a.write("Text.")
		r := a.rounds()
		if len(r) != 2 || !r[0].ForApproval || r[1].State != gen.OpinionRoundStateCanceled {
			t.Fatalf("rounds = %+v", r)
		}
		for _, run := range asked {
			if !slices.Contains(a.stops(), run) {
				t.Errorf("no stop for the run %s", run)
			}
		}
	})
	t.Run("a round of a person goes on after an approval", func(t *testing.T) {
		t.Parallel()
		a := newApprovalEnv(t, "")
		a.exec("UPDATE settings SET opinion_runs = '[]'")
		a.concept("Text.")
		a.askModels("gamma", "delta")
		a.answerTask("approve")
		if r := a.rounds()[0]; r.State != gen.OpinionRoundStateRunning || r.ForApproval || r.RequestedBy == nil {
			t.Errorf("round = %+v", r)
		}
	})
}

// A round the orchestrator asked for is one somebody asked for: a new text
// replaces it and the end of the request does not.
func TestAnApprovalAndARoundOfTheOrchestrator(t *testing.T) {
	t.Parallel()
	ask := func(a *approvalEnv) {
		err := a.svc.Do(a.t.Context(), func(tx *engine.Tx) error {
			models := []gen.RunChoice{{Provider: gen.Claude}, {Provider: gen.Codex}}
			_, err := a.svc.StartOpinionRound(a.t.Context(), tx, a.task.Id, models, engine.Actor{Orchestrator: true})
			return err
		})
		if err != nil {
			a.t.Fatal(err)
		}
	}
	t.Run("a new text cancels it", func(t *testing.T) {
		t.Parallel()
		a := newApprovalEnv(t, "")
		a.mode("external")
		a.apply(a.task.Id, engine.Command{Kind: engine.CmdStart})
		ask(a)
		a.stepRun(map[string]any{"outcome": "no_questions", "comment": "None."})
		a.write("Text.")
		r := a.rounds()
		if len(r) != 2 || !r[0].ForApproval || !r[1].ByOrchestrator || r[1].State != gen.OpinionRoundStateCanceled {
			t.Fatalf("rounds = %+v", r)
		}
		// The person in the conversation waits for it, so a turn hears of it.
		if n := a.count("SELECT count(*) FROM orchestrator_events WHERE kind = 'round_ended' AND opinion_round_id = $1", r[1].Id); n != 1 {
			t.Errorf("%d events about the replaced round", n)
		}
		// The round that started by itself stays quiet when the approval ends it.
		a.answerTask("approve")
		if n := a.count("SELECT count(*) FROM orchestrator_events WHERE kind = 'round_ended'"); n != 1 {
			t.Errorf("%d events about ended rounds", n)
		}
	})
	t.Run("it goes on after the approval", func(t *testing.T) {
		t.Parallel()
		a := newApprovalEnv(t, "")
		a.exec("UPDATE settings SET opinion_runs = '[]'")
		a.concept("Text.")
		ask(a)
		a.answerTask("approve")
		if r := a.rounds()[0]; r.State != gen.OpinionRoundStateRunning || !r.ByOrchestrator || r.ForApproval {
			t.Errorf("round = %+v", r)
		}
	})
}

// An approval and the last report of its round take their locks in one order.
func TestAnApprovalAndTheEndOfItsRoundAtTheSameTime(t *testing.T) {
	t.Parallel()
	for range 5 {
		a := newApprovalEnv(t, "")
		a.concept("Text.")
		starts := a.runs(2)
		a.finishRun(starts[0].RunID, opinionText("Yes."))
		a.finishRun(starts[1].RunID, opinionText("Yes."))
		last := a.runs(1)[0]
		body := map[string]any{"request_id": a.task.PendingRequest.Id, "outcome": "approve"}
		report := async(func() {
			zero, result := 0, summary(false)
			if err := a.run(engine.RunFinished{ExitCode: &zero, Result: &result}, last.RunID); err != nil {
				t.Errorf("RunFinished: %v", err)
			}
		})
		approval := async(func() {
			if rec := a.do(http.MethodPost, respondPath(a.task), body); rec.Code != http.StatusOK {
				t.Errorf("approve = %d: %s", rec.Code, rec.Body.String())
			}
		})
		await(t, report, approval)
		r := a.rounds()[0]
		if r.State != gen.OpinionRoundStateDone && r.State != gen.OpinionRoundStateCanceled {
			t.Errorf("round = %+v", r)
		}
		a.clock.Advance(31 * time.Minute)
		a.deliveries()
		if n := a.count("SELECT count(*) FROM notifications WHERE expanded_at IS NULL"); n != 0 {
			t.Errorf("%d notifications are open", n)
		}
	}
}

// waitLimit bounds every wait of the tests that force an order with locks, so a
// mistake fails one test and does not hang the package.
const waitLimit = 20 * time.Second

// conn is a connection of the test itself. The pool of the server can be as
// small as 4, and the server needs all of it while the test holds a lock and
// looks who waits.
func (a *approvalEnv) conn() *pgx.Conn {
	a.t.Helper()
	ctx, cancel := context.WithTimeout(a.t.Context(), waitLimit)
	defer cancel()
	c, err := pgx.Connect(ctx, a.pool.Config().ConnString())
	if err != nil {
		a.t.Fatal(err)
	}
	a.t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
		defer cancel()
		_ = c.Close(ctx)
	})
	return c
}

// lock starts a transaction on c and runs query, which takes the locks. It does
// not stop the test, so it can run on another goroutine.
func (a *approvalEnv) lock(c *pgx.Conn, query string, args ...any) (pgx.Tx, error) {
	ctx, cancel := context.WithTimeout(a.t.Context(), waitLimit)
	defer cancel()
	tx, err := c.Begin(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, query, args...); err != nil {
		return nil, errors.Join(err, tx.Rollback(ctx))
	}
	return tx, nil
}

// lockTx is a transaction of the test that holds locks until it ends. The end
// of the test closes its connection, which releases them.
func (a *approvalEnv) lockTx(query string, args ...any) pgx.Tx {
	a.t.Helper()
	tx, err := a.lock(a.conn(), query, args...)
	if err != nil {
		a.t.Fatal(err)
	}
	return tx
}

// waitForLocks returns once n transactions of the database wait for a lock. It
// asks on watch, a connection of the test.
func (a *approvalEnv) waitForLocks(watch *pgx.Conn, n int) {
	a.t.Helper()
	ctx, cancel := context.WithTimeout(a.t.Context(), waitLimit)
	defer cancel()
	for {
		var waiting int
		if err := watch.QueryRow(ctx,
			"SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'",
		).Scan(&waiting); err != nil {
			a.t.Fatalf("fewer than %d transactions wait for a lock: %v", n, err)
		}
		if waiting >= n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// async runs one side of an overlap. The channel closes when it returned.
func async(f func()) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	return done
}

// await waits for the sides of an overlap.
func await(t *testing.T, sides ...<-chan struct{}) {
	t.Helper()
	limit := time.After(waitLimit)
	for _, done := range sides {
		select {
		case <-done:
		case <-limit:
			t.Fatal("a side of the overlap does not return")
		}
	}
}

func commit(t *testing.T, tx pgx.Tx) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

// sessionOfRun locks the session of a run until the transaction ends.
const sessionOfRun = "SELECT 1 FROM sessions WHERE id = (SELECT session_id FROM runs WHERE id = $1) FOR UPDATE"

func (a *approvalEnv) refuse(run uuid.UUID) {
	if ok, err := a.svc.Reports().RunRefused(a.t.Context(), a.runner, run, engine.Refusal{Reason: "no"}); err != nil || !ok {
		a.t.Errorf("refused = %v, %v", ok, err)
	}
}

// The refusal holds the round while it waits for the session, and the approval
// waits for the round. With the session ended first, the two would deadlock.
func TestAnApprovalAndARefusalAtTheSameTime(t *testing.T) {
	t.Parallel()
	a := newApprovalEnv(t, "")
	a.concept("Text.")
	run := a.runs(2)[0].RunID
	// A runner refuses only a run it has not started.
	a.exec("UPDATE runs SET state = 'starting', started_at = NULL WHERE id = $1", run)
	watch := a.conn()
	held := a.lockTx(sessionOfRun, run)

	refusal := async(func() { a.refuse(run) })
	a.waitForLocks(watch, 1)
	body := map[string]any{"request_id": a.task.PendingRequest.Id, "outcome": "approve"}
	approval := async(func() {
		if rec := a.do(http.MethodPost, respondPath(a.task), body); rec.Code != http.StatusOK {
			t.Errorf("approve = %d: %s", rec.Code, rec.Body.String())
		}
	})
	a.waitForLocks(watch, 2)
	commit(t, held)
	await(t, refusal, approval)
	if r := a.rounds()[0]; r.State != gen.OpinionRoundStateCanceled {
		t.Errorf("round = %+v", r)
	}
}

// The refusal of the first run arrives while the tick starts the next one of the
// same round on the same runner. A start locks the runner before the round, so
// the refusal does too.
func TestARefusalWhileTheNextRunOfTheRoundStarts(t *testing.T) {
	t.Parallel()
	a := newApprovalEnv(t, "")
	a.exec("UPDATE runner_capacities SET slots = 1 WHERE runner_id = $1", a.runner)
	a.concept("Text.")
	run := a.runs(1)[0].RunID
	a.exec("UPDATE runs SET state = 'starting', started_at = NULL WHERE id = $1", run)
	a.exec("UPDATE runner_capacities SET slots = 4 WHERE runner_id = $1", a.runner)
	watch := a.conn()
	held := a.lockTx(sessionOfRun, run)

	refusal := async(func() { a.refuse(run) })
	a.waitForLocks(watch, 1)
	tick := async(a.tick)
	a.waitForLocks(watch, 2)
	commit(t, held)
	await(t, refusal, tick)
	if n := a.count("SELECT count(*) FROM opinion_jobs WHERE state = 'pending'"); n != 2 {
		t.Errorf("%d jobs wait, want both until the runner takes runs again", n)
	}
}

// A start frame that cannot be sent takes the round before the session, as a
// cancellation does.
func TestAStartThatFailsLocksTheRoundBeforeTheSession(t *testing.T) {
	t.Parallel()
	a := newApprovalEnv(t, "")
	a.concept("Text.")
	// Connected here: the hook runs on the goroutine of the tick.
	watch, holder, other := a.conn(), a.conn(), a.conn()
	type lockResult struct {
		tx  pgx.Tx
		err error
	}
	locked := make(chan lockResult, 1)
	var once sync.Once
	a.hub.failStart = errors.New("gone")
	a.hub.onStart = func() {
		once.Do(func() {
			tx, err := a.lock(holder, "SELECT 1 FROM opinion_rounds FOR UPDATE")
			locked <- lockResult{tx, err}
		})
	}
	tick := async(a.tick)
	var held lockResult
	select {
	case held = <-locked:
	case <-time.After(waitLimit):
		t.Fatal("the tick sends no start")
	}
	if held.err != nil {
		t.Fatal(held.err)
	}
	a.waitForLocks(watch, 1)
	// Fails at once when the session is locked already.
	free, err := a.lock(other, "SELECT 1 FROM sessions WHERE opinion_job_id IS NOT NULL FOR UPDATE NOWAIT")
	if err != nil {
		t.Fatal(err)
	}
	commit(t, free)
	commit(t, held.tx)
	await(t, tick)
}

// A rename of an account runs while the round of an approval is not committed.
func TestARenameWhileARoundStarts(t *testing.T) {
	t.Parallel()
	a := newApprovalEnv(t, "")
	decode[gen.ProviderAccount](t, a.do(http.MethodPost, "/provider-accounts", providerBody("oldname", "anthropic", "subscription", 20)), http.StatusCreated)
	a.exec(`UPDATE settings SET opinion_runs = '[{"provider": "claude", "model": "alpha", "account": "oldname"}, {"provider": "claude", "model": "beta", "account": "oldname"}]'`)
	a.apply(a.task.Id, engine.Command{Kind: engine.CmdStart})
	a.stepRun(map[string]any{"outcome": "no_questions", "comment": "None."})
	// The message about the approval is written after the round.
	watch := a.conn()
	held := a.lockTx("LOCK TABLE notifications IN EXCLUSIVE MODE")

	// write can stop the test, which on this goroutine only ends the side.
	report := async(func() { a.write("Text.") })
	a.waitForLocks(watch, 1)
	rename := async(func() {
		if rec := a.do(http.MethodPatch, "/provider-accounts/oldname", map[string]any{"name": "newname"}); rec.Code != http.StatusOK {
			t.Errorf("rename = %d: %s", rec.Code, rec.Body.String())
		}
	})
	a.waitForLocks(watch, 2)
	commit(t, held)
	await(t, report, rename)
	if n := a.count("SELECT count(*) FROM opinion_jobs WHERE choice ->> 'account' = 'newname'"); n != 2 {
		t.Errorf("%d jobs name the new account, want 2", n)
	}
}

// A new level of the approval sends a new message, which waits for the round as
// the first one does.
func TestANewLevelWaitsForTheRoundToo(t *testing.T) {
	t.Parallel()
	a := newApprovalEnv(t, "")
	a.concept("Text.")
	a.clock.Advance(time.Minute)
	a.apply(a.task.Id, engine.Command{Kind: engine.CmdSetLevel, Level: engine.LevelNormal})
	if n := a.deliveries(); n != 0 {
		t.Fatalf("deliveries = %d, want the messages to wait", n)
	}
	for _, s := range a.runs(2) {
		a.finishRun(s.RunID, opinionText("Yes."))
	}
	a.finishRun(a.runs(1)[0].RunID, summary(false))
	// Push and webhook of the first message, the webhook of the second one.
	if n := a.deliveries(); n != 3 {
		t.Errorf("deliveries = %d, want 3", n)
	}
}

// A message that is never sent takes no place of the urgent ones of the day.
func TestADroppedUrgentMessageIsNotCounted(t *testing.T) {
	t.Parallel()
	a := newApprovalEnv(t, "")
	a.concept("Text.")
	a.clock.Advance(time.Minute)
	a.apply(a.task.Id, engine.Command{Kind: engine.CmdSetLevel, Level: engine.LevelUrgent})
	a.answerTask("approve")
	if n := a.count("SELECT count(*) FROM notifications WHERE level = 'urgent'"); n != 0 {
		t.Errorf("%d notifications count as urgent", n)
	}
}
