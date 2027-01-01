// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// silentEnv has an external orchestrator that a test keeps calling or not.
type silentEnv struct {
	*holdEnv
	token string
}

func newSilentEnv(t *testing.T) *silentEnv {
	t.Helper()
	e := newHoldEnv(t)
	return &silentEnv{holdEnv: e, token: e.orchestratorToken()}
}

// pass moves the clock while the session keeps calling, then ticks.
func (e *silentEnv) pass(d time.Duration) {
	e.t.Helper()
	e.clock.Advance(d)
	e.exec("UPDATE orchestrator SET token_last_used_at = $1", e.clock.Now())
	e.tick()
}

// silence moves the clock without a call, then ticks.
func (e *silentEnv) silence(d time.Duration) {
	e.t.Helper()
	e.clock.Advance(d)
	e.tick()
}

func (e *env) stands(task uuid.UUID, want gen.AttentionAudience, reason gen.PersonReason) {
	e.t.Helper()
	got := e.getTask(task)
	var actor gen.AttentionAudience
	var why gen.PersonReason
	if got.AttentionAudience != nil {
		actor = *got.AttentionAudience
	}
	if got.PersonReason != nil {
		why = *got.PersonReason
	}
	missed := why == gen.PersonReasonNoReaction || why == gen.PersonReasonOrchestratorLimit
	if actor != want || why != reason || (got.NoReactionSince != nil) != missed {
		e.t.Errorf("the item is with %q (%q, since %v), want %q (%q)", actor, why, got.NoReactionSince, want, reason)
	}
}

func (e *env) notReacting() *gen.OrchestratorNotReacting {
	e.t.Helper()
	return decode[gen.Orchestrator](e.t, e.do(http.MethodGet, "/orchestrator", nil), http.StatusOK).NotReacting
}

func (e *env) silentNotifications() int {
	e.t.Helper()
	return e.count("SELECT count(*) FROM notifications WHERE reason = 'orchestrator_not_reacting'")
}

func TestAnItemWithoutAReactionGoesToAPerson(t *testing.T) {
	t.Parallel()
	e := newSilentEnv(t)
	task := e.waiting(gen.AttentionAudienceOrchestrator)

	e.pass(59 * time.Minute)
	e.stands(task, gen.AttentionAudienceOrchestrator, "")
	e.pass(2 * time.Minute)
	e.stands(task, gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)
	if n := e.count("SELECT count(*) FROM notifications WHERE kind = 'needs_person' AND task_id = $1", task); n != 1 {
		t.Errorf("notifications of the item = %d", n)
	}
	// One item without a reaction does not say that the orchestrator is gone.
	if s := e.notReacting(); s != nil || e.silentNotifications() != 0 {
		t.Errorf("state = %+v", s)
	}
}

func TestTheSettingOfTheClock(t *testing.T) {
	t.Parallel()
	e := newSilentEnv(t)
	for _, minutes := range []int{4, 10081} {
		rec := e.do(http.MethodPatch, "/orchestrator", map[string]any{"no_reaction_minutes": minutes})
		expectProblem(t, rec, http.StatusBadRequest, gen.ValidationFailed)
	}
	decode[gen.Orchestrator](t, e.do(http.MethodPatch, "/orchestrator", map[string]any{"no_reaction_minutes": 5}), http.StatusOK)
	task := e.waiting(gen.AttentionAudienceOrchestrator)
	e.pass(6 * time.Minute)
	e.stands(task, gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)
}

// Each entry of the log that acts on a task, or asks to, is a reaction. A
// refused or failed action and an entry from before the clock are none.
func TestWhatCountsAsAReaction(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		state  string
		op     string
		before bool
		moves  bool
	}{
		{state: "proposed"},
		{state: "done"},
		{state: "declined"},
		{state: "taken_back"},
		{state: "refused", moves: true},
		{state: "failed", moves: true},
		{state: "done", before: true, moves: true},
		// The entries that ended a hold are no reaction.
		{state: "done", op: "endTaskHold", moves: true},
		{state: "taken_back", op: "holdTask", moves: true},
	} {
		t.Run(fmt.Sprintf("%s %s before=%v", c.state, c.op, c.before), func(t *testing.T) {
			t.Parallel()
			e := newSilentEnv(t)
			task := e.waiting(gen.AttentionAudienceOrchestrator)
			// An entry of a real action, in the state of the case.
			decode[gen.Task](t, e.asToken(e.token, http.MethodPost, "/tasks/"+task.String()+"/hold", "why", holdBody("x", nil)), http.StatusOK)
			e.exec("DELETE FROM task_holds")
			e.exec("UPDATE orchestrator_log SET state = $1, operation = $2", c.state, cmp.Or(c.op, "retryTask"))
			if c.before {
				e.exec("UPDATE orchestrator_log SET created_at = created_at - interval '1 day'")
			}
			e.pass(61 * time.Minute)
			if c.moves {
				e.stands(task, gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)
			} else {
				e.stands(task, gen.AttentionAudienceOrchestrator, "")
			}
		})
	}
}

// A held item is not moved, and its clock starts again when the hold ends.
func TestTheClockOfAHeldItem(t *testing.T) {
	t.Parallel()
	for _, by := range []string{"a person", "the orchestrator"} {
		t.Run(by, func(t *testing.T) {
			t.Parallel()
			e := newSilentEnv(t)
			task := e.waiting(gen.AttentionAudienceOrchestrator)
			path := "/tasks/" + task.String() + "/hold"
			// The orchestrator ends only a hold of its own.
			if by == "a person" {
				e.hold(task, "Waits.", nil)
			} else {
				decode[gen.Task](t, e.asToken(e.token, http.MethodPost, path, "why", gen.TaskHoldCreate{Reason: "Waits."}), http.StatusOK)
			}
			e.pass(3 * time.Hour)
			e.stands(task, gen.AttentionAudienceOrchestrator, "")
			if by == "a person" {
				decode[gen.Task](t, e.do(http.MethodDelete, path, nil), http.StatusOK)
			} else {
				decode[gen.Task](t, e.asToken(e.token, http.MethodDelete, path, "why", nil), http.StatusOK)
			}
			e.pass(59 * time.Minute)
			e.stands(task, gen.AttentionAudienceOrchestrator, "")
			e.pass(2 * time.Minute)
			e.stands(task, gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)
		})
	}
}

func TestAnExternalSessionThatDoesNotCall(t *testing.T) {
	t.Parallel()
	e := newSilentEnv(t)
	// A long quiet time alone says nothing: an item that just began to wait
	// has its own clock.
	e.silence(5 * time.Hour)
	task := e.waiting(gen.AttentionAudienceOrchestrator)
	e.silence(29 * time.Minute)
	e.stands(task, gen.AttentionAudienceOrchestrator, "")
	if s := e.notReacting(); s != nil {
		t.Fatalf("state after 29 minutes = %+v", s)
	}
	e.silence(2 * time.Minute)
	if s := e.notReacting(); s == nil || s.Cause != gen.CauseNoCall {
		t.Fatalf("state = %+v", s)
	}
	e.stands(task, gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)
	if n := e.silentNotifications(); n != 1 {
		t.Errorf("notifications = %d", n)
	}

	// A new item goes to a person, without a second notification.
	e.stands(e.failedTask(), gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)
	e.tick()
	if n := e.silentNotifications(); n != 1 {
		t.Errorf("notifications after another item = %d", n)
	}

	// One call, and it reacts again. What went to a person stays there.
	decode[gen.OrchestratorLogList](t, e.asToken(e.token, http.MethodGet, "/orchestrator/log", "", nil), http.StatusOK)
	if s := e.notReacting(); s != nil {
		t.Errorf("state after a call = %+v", s)
	}
	e.tick()
	e.stands(task, gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)
	// It works again: a new item goes to the orchestrator.
	e.stands(e.failedTask(), gen.AttentionAudienceOrchestrator, "")
}

// failedTask is a new item whose list the server decides.
func (e *silentEnv) failedTask() uuid.UUID {
	e.t.Helper()
	task := e.newTask(e.project.Id, "new")
	e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
	e.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: engine.ReasonRunFailed})
	return task.Id
}

// notReadyRunner is a runner that is not ready and waits with the orchestrator.
func (e *silentEnv) notReadyRunner() uuid.UUID {
	e.t.Helper()
	runner := e.runnerOf("broken", "a", 1, true)
	e.exec(`UPDATE runners SET not_ready_cause = 'login', not_ready_reason = 'x', not_ready_since = $2,
		not_ready_repository_url = 'https://github.com/acme/shop', not_ready_audience = 'orchestrator' WHERE id = $1`, runner, e.clock.Now())
	return runner
}

// A runner that is not ready has no entry of the log: after the usual time a
// person hears of it, once.
func TestARunnerThatIsNotReadyGoesToAPersonOnce(t *testing.T) {
	t.Parallel()
	e := newSilentEnv(t)
	runner := e.notReadyRunner()
	told := func() int {
		return e.count("SELECT count(*) FROM notifications WHERE kind = 'runner_not_ready' AND audience = 'person' AND runner_id = $1", runner)
	}
	e.pass(59 * time.Minute)
	if n := told(); n != 0 {
		t.Fatalf("notifications after 59 minutes = %d", n)
	}
	e.pass(2 * time.Minute)
	e.pass(2 * time.Hour)
	if n := told(); n != 1 {
		t.Errorf("notifications = %d, want 1", n)
	}
}

// A runner that is not ready waits for the orchestrator like an item. With all
// items it is counted, without a notification of its own.
func TestARunnerAloneShowsThatTheSessionIsGone(t *testing.T) {
	t.Parallel()
	e := newSilentEnv(t)
	e.notReadyRunner()
	e.silence(29 * time.Minute)
	if s := e.notReacting(); s != nil {
		t.Fatalf("state after 29 minutes = %+v", s)
	}
	e.silence(2 * time.Minute)
	if s := e.notReacting(); s == nil || s.Cause != gen.CauseNoCall {
		t.Fatalf("state = %+v", s)
	}
	if n := e.count("SELECT count(*) FROM notifications WHERE reason = 'orchestrator_not_reacting' AND (orchestrator->>'moved')::int = 1"); n != 1 {
		t.Errorf("notifications that count the runner = %d", n)
	}
	e.silence(2 * time.Hour)
	if n := e.count("SELECT count(*) FROM notifications WHERE kind = 'runner_not_ready'"); n != 0 {
		t.Errorf("notifications of the runner = %d", n)
	}
}

// disconnectedRunner is reported as not connected while the orchestrator is on.
// It lost its connection now and the report is the last thing that happened.
func (e *silentEnv) disconnectedRunner() uuid.UUID {
	e.t.Helper()
	runner := e.runnerOf("workstation", "a", 1, false)
	e.pass(10 * time.Minute)
	if n := e.count(`SELECT count(*) FROM notifications WHERE kind = 'runner_disconnected' AND audience = 'orchestrator'
		AND runner_id = $1`, runner); n != 1 {
		e.t.Fatalf("notifications for the orchestrator = %d", n)
	}
	return runner
}

// The clock of a disconnected runner starts when it is reported, also when it
// was away for long before that.
func TestADisconnectedRunnerGoesToAPersonOnce(t *testing.T) {
	t.Parallel()
	e := newSilentEnv(t)
	runner := e.runnerOf("workstation", "a", 1, false)
	e.exec("UPDATE runners SET last_seen_at = $1 WHERE id = $2", e.clock.Now().Add(-48*time.Hour), runner)
	told := func() int {
		return e.count(`SELECT count(*) FROM notifications WHERE kind = 'runner_disconnected' AND audience = 'person'
			AND runner_id = $1 AND title = 'workstation' AND since IS NOT NULL`, runner)
	}
	e.pass(10 * time.Minute)
	e.pass(59 * time.Minute)
	if n := told(); n != 0 {
		t.Fatalf("notifications 59 minutes after the report = %d", n)
	}
	e.pass(2 * time.Minute)
	e.pass(2 * time.Hour)
	if n := told(); n != 1 {
		t.Errorf("notifications = %d, want 1", n)
	}
}

func TestADisconnectedRunnerShowsThatTheSessionIsGone(t *testing.T) {
	t.Parallel()
	e := newSilentEnv(t)
	runner := e.disconnectedRunner()
	e.silence(31 * time.Minute)
	if s := e.notReacting(); s == nil || s.Cause != gen.CauseNoCall {
		t.Fatalf("state = %+v", s)
	}
	if n := e.count("SELECT count(*) FROM notifications WHERE reason = 'orchestrator_not_reacting' AND (orchestrator->>'moved')::int = 1"); n != 1 {
		t.Errorf("notifications that count the runner = %d", n)
	}
	if n := e.count("SELECT count(*) FROM runners WHERE id = $1 AND disconnected_audience = 'person'", runner); n != 1 {
		t.Error("the runner stayed with the orchestrator")
	}
}

func TestHeldItemsAloneDoNotShowThatTheSessionIsGone(t *testing.T) {
	t.Parallel()
	e := newSilentEnv(t)
	task := e.waiting(gen.AttentionAudienceOrchestrator)
	e.hold(task, "Waits.", nil)
	e.silence(3 * time.Hour)
	if s := e.notReacting(); s != nil {
		t.Errorf("state = %+v", s)
	}
}

// builtInEnv is a server whose orchestrator it runs itself. No server offers
// that yet, so the test stores the mode.
func builtInEnv(t *testing.T) *holdEnv {
	t.Helper()
	e := newHoldEnv(t)
	e.orchestratorToken()
	e.exec("UPDATE orchestrator SET mode = 'built-in', token_hash = NULL, token_created_at = NULL, token_created_by = NULL")
	return e
}

func (e *env) turn(ok bool) {
	e.t.Helper()
	if err := e.svc.Do(e.t.Context(), func(tx *engine.Tx) error { return tx.TurnEnded(e.t.Context(), ok) }); err != nil {
		e.t.Fatalf("TurnEnded: %v", err)
	}
}

func (e *env) dailyLimit(reached bool) {
	e.t.Helper()
	if err := e.svc.Do(e.t.Context(), func(tx *engine.Tx) error { return tx.DailyLimit(e.t.Context(), reached) }); err != nil {
		e.t.Fatalf("DailyLimit: %v", err)
	}
}

// Three failed turns in a row: every item goes to a person at once, a held one
// stays, and one notification says all of it.
func TestFailedTurnsHandEverythingOver(t *testing.T) {
	t.Parallel()
	e := builtInEnv(t)
	var items, held []uuid.UUID
	for range 3 {
		items = append(items, e.waiting(gen.AttentionAudienceOrchestrator))
	}
	for range 11 {
		id := e.waiting(gen.AttentionAudienceOrchestrator)
		e.hold(id, "Waits.", nil)
		held = append(held, id)
	}
	runner := e.runnerOf("broken", "a", 1, true)
	e.exec(`UPDATE runners SET not_ready_cause = 'login', not_ready_reason = 'x', not_ready_since = $2,
		not_ready_repository_url = 'https://github.com/acme/shop', not_ready_audience = 'orchestrator' WHERE id = $1`, runner, e.clock.Now())

	e.turn(false)
	e.turn(false)
	e.turn(true)
	e.turn(false)
	e.turn(false)
	if s := e.notReacting(); s != nil {
		t.Fatalf("state after two failed turns in a row = %+v", s)
	}
	e.turn(false)
	e.turn(false)

	if s := e.notReacting(); s == nil || s.Cause != gen.CauseFailedTurns {
		t.Fatalf("state = %+v", s)
	}
	for _, id := range items {
		e.stands(id, gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)
	}
	for _, id := range held {
		e.stands(id, gen.AttentionAudienceOrchestrator, "")
	}
	if n := e.silentNotifications(); n != 1 {
		t.Fatalf("notifications = %d", n)
	}
	if n := e.count(`SELECT count(*) FROM notifications WHERE reason = 'orchestrator_not_reacting' AND audience = 'person'
		AND (orchestrator->>'moved')::int = 4 AND (orchestrator->>'held_total')::int = 11 AND jsonb_array_length(orchestrator->'held') = 10`); n != 1 {
		t.Error("the notification does not count 4 moved and 11 held items")
	}
	if n := e.count("SELECT count(*) FROM runners WHERE id = $1 AND not_ready_audience = 'person'", runner); n != 1 {
		t.Error("the runner stayed with the orchestrator")
	}

	// A new item goes to a person. A hold that ends now keeps its item with
	// the orchestrator, for the usual time.
	freed := held[0]
	decode[gen.Task](t, e.do(http.MethodDelete, "/tasks/"+freed.String()+"/hold", nil), http.StatusOK)
	e.clock.Advance(59 * time.Minute)
	e.tick()
	e.stands(freed, gen.AttentionAudienceOrchestrator, "")
	e.clock.Advance(2 * time.Minute)
	e.tick()
	e.stands(freed, gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)

	// It works again: nothing moves back.
	e.turn(true)
	if s := e.notReacting(); s != nil {
		t.Errorf("state = %+v", s)
	}
	e.stands(items[0], gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)
}

func TestTheDailyLimit(t *testing.T) {
	t.Parallel()
	e := builtInEnv(t)
	task := e.waiting(gen.AttentionAudienceOrchestrator)

	e.dailyLimit(true)
	e.dailyLimit(true)
	// A turn that succeeds does not lift the limit.
	e.turn(true)
	if s := e.notReacting(); s == nil || s.Cause != gen.CauseDailyLimit {
		t.Fatalf("state = %+v", s)
	}
	e.stands(task, gen.AttentionAudiencePerson, gen.PersonReasonOrchestratorLimit)
	if n := e.silentNotifications(); n != 1 {
		t.Errorf("notifications = %d", n)
	}
	e.dailyLimit(false)
	if s := e.notReacting(); s != nil {
		t.Errorf("state = %+v", s)
	}
}

// Without anything to move, the one notification still says that the
// orchestrator does not react, and a change of the mode forgets it.
func TestNotReactingWithoutItemsAndAChangeOfTheMode(t *testing.T) {
	t.Parallel()
	e := builtInEnv(t)
	for range 3 {
		e.turn(false)
	}
	if n := e.silentNotifications(); n != 1 {
		t.Errorf("notifications = %d", n)
	}
	decode[gen.Orchestrator](t, e.do(http.MethodPatch, "/orchestrator", map[string]any{"mode": "off"}), http.StatusOK)
	if s := e.notReacting(); s != nil || e.count("SELECT count(*) FROM orchestrator WHERE failed_turns = 0") != 1 {
		t.Errorf("state = %+v", s)
	}
}

// What a crash left behind moves with the next tick, without a second
// notification.
func TestTheRestMovesWithTheNextTick(t *testing.T) {
	t.Parallel()
	e := builtInEnv(t)
	task := e.waiting(gen.AttentionAudienceOrchestrator)
	e.exec("UPDATE orchestrator SET not_reacting_since = $1, not_reacting_cause = 'failed_turns', failed_turns = 3", e.clock.Now().Add(time.Second))
	e.tick()
	e.stands(task, gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)
	if n := e.silentNotifications(); n != 0 {
		t.Errorf("notifications = %d", n)
	}
}

func TestAPausedSchedulerStillChecks(t *testing.T) {
	t.Parallel()
	e := newSilentEnv(t)
	task, awaited := e.waiting(gen.AttentionAudienceOrchestrator), e.waiting(gen.AttentionAudiencePerson)
	held := e.waiting(gen.AttentionAudiencePerson)
	e.hold(held, "Waits.", &awaited)
	e.exec("UPDATE settings SET scheduler_paused = true")
	e.exec("UPDATE tasks SET state = 'done', step_key = NULL, attention_reason = NULL WHERE id = $1", awaited)
	e.pass(61 * time.Minute)
	e.stands(task, gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)
	if got := e.holdEndedBy(held); got != "task_done" {
		t.Errorf("the hold ended by %q", got)
	}
}

func TestNothingIsCheckedWhileTheOrchestratorIsOff(t *testing.T) {
	t.Parallel()
	e := newHoldEnv(t)
	task := e.waiting(gen.AttentionAudiencePerson)
	e.hold(task, "Waits.", nil)
	e.clock.Advance(48 * time.Hour)
	e.tick()
	e.stands(task, gen.AttentionAudiencePerson, "")
	if e.holdEndedBy(task) != "" || e.silentNotifications() != 0 {
		t.Error("something was checked while the mode is off")
	}
}

// An action of the gate holds the lock of the task. The hand-over waits for it
// and looks again, so what was done meanwhile keeps the item.
func TestTheHandOverLooksAgainUnderTheLock(t *testing.T) {
	t.Parallel()
	e := newSilentEnv(t)
	ctx := t.Context()
	task := e.failedTask()
	e.stands(task, gen.AttentionAudienceOrchestrator, "")
	e.clock.Advance(61 * time.Minute)
	decode[gen.OrchestratorLogList](t, e.asToken(e.token, http.MethodGet, "/orchestrator/log", "", nil), http.StatusOK)

	var checked <-chan error
	err := e.svc.Do(ctx, func(tx *engine.Tx) error {
		if _, err := tx.Hold(ctx, task, engine.Actor{Orchestrator: true}, "Just now.", nil); err != nil {
			return err
		}
		// The row's xmax identifies the transaction that locked it for the hold.
		var holder uint32
		if err := e.pool.QueryRow(ctx, `SELECT l.pid FROM tasks t JOIN pg_locks l ON l.transactionid = t.xmax
          WHERE t.id = $1 AND l.granted AND l.mode = 'ExclusiveLock'`, task).Scan(&holder); err != nil {
			return fmt.Errorf("find hold transaction: %w", err)
		}
		var waitErr error
		checked, waitErr = dbtest.WaitForBlocked(ctx, e.pool, holder, "GetTaskForUpdate", func() error { return e.svc.CheckReaction(ctx) })
		return waitErr
	})
	if checked != nil {
		if checkErr := recv(t, checked, "reaction check"); checkErr != nil {
			t.Errorf("reaction check: %v", checkErr)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	got := e.getTask(task)
	if got.Hold == nil || got.Hold.Reason != "Just now." || !got.Hold.HeldBy.ByOrchestrator ||
		got.AttentionAudience == nil || *got.AttentionAudience != gen.AttentionAudienceOrchestrator || got.PersonReason != nil || got.NoReactionSince != nil {
		t.Errorf("task after the reaction check = %+v", got)
	}
}

// A change of the mode moves a held item to a person and keeps its hold.
func TestAHoldSurvivesAChangeOfTheMode(t *testing.T) {
	t.Parallel()
	e := newSilentEnv(t)
	task := e.waiting(gen.AttentionAudienceOrchestrator)
	e.hold(task, "Waits.", nil)
	decode[gen.Orchestrator](t, e.do(http.MethodPatch, "/orchestrator", map[string]any{"mode": "off"}), http.StatusOK)
	e.tick()
	if got := e.getTask(task); got.Hold == nil || got.AttentionAudience == nil || *got.AttentionAudience != gen.AttentionAudiencePerson {
		t.Errorf("hold %+v, actor %v", got.Hold, got.AttentionAudience)
	}
}

// The stored notification reaches the webhook with what it says.
func TestTheWebhookOfASilentOrchestrator(t *testing.T) {
	t.Parallel()
	bodies := make(chan []byte, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies <- body
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	e := newEnvNotify(t, nil, nil, nil, nil, srv.Client())
	e.orchestratorToken()
	e.exec("UPDATE orchestrator SET mode = 'built-in', token_hash = NULL, token_created_at = NULL, token_created_by = NULL")
	e.exec("INSERT INTO user_webhooks (user_id, url, secret, enabled) VALUES ($1, $2, 'secret', true)", e.user.ID, srv.URL)
	e.dailyLimit(true)

	select {
	case raw := <-bodies:
		var got gen.NotificationWebhookPayload
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("%v: %s", err, raw)
		}
		if got.Orchestrator == nil || got.Orchestrator.Cause != gen.CauseDailyLimit || got.Orchestrator.Moved != 0 ||
			got.Orchestrator.Held == nil || got.Task != nil {
			t.Errorf("body = %s", raw)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no webhook was sent")
	}
}
