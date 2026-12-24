// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// sessionEnv is an installation with a session outside that acts.
type sessionEnv struct {
	*conversationEnv
	token string
}

func newSessionEnv(t *testing.T) *sessionEnv {
	t.Helper()
	e := &sessionEnv{conversationEnv: newConversationEnv(t)}
	e.token = e.orchestratorToken()
	return e
}

func (e *sessionEnv) call(method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.asToken(e.token, method, path, "Work in the conversation.", body)
}

// named creates a task through the gate and names a message.
func (e *sessionEnv) named(message string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequestWithContext(e.t.Context(), http.MethodPost, "/v1/tasks", jsonBody(body))
	req.Host = host
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Windkraft-Log-Reason", "The person asked.")
	req.Header.Set("Windkraft-Message", message)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e *sessionEnv) ask(wait *uuid.UUID) *httptest.ResponseRecorder {
	e.t.Helper()
	body := map[string]any{}
	if wait != nil {
		body["wait_id"] = wait
	}
	return e.call(http.MethodPost, "/orchestrator/turns", body)
}

func (e *sessionEnv) delivery(wait *uuid.UUID) gen.OrchestratorDelivery {
	e.t.Helper()
	return decode[gen.OrchestratorDelivery](e.t, e.ask(wait), http.StatusOK)
}

// start registers a new wait and asks once.
func (e *sessionEnv) start() gen.OrchestratorDelivery {
	e.t.Helper()
	first := e.delivery(nil)
	if first.Turn != nil {
		e.t.Fatal("the first question of a wait delivers a turn")
	}
	return e.delivery(&first.WaitId)
}

// take waits like a new command and expects a turn.
func (e *sessionEnv) take() *gen.OrchestratorDeliveredTurn {
	e.t.Helper()
	d := e.start()
	if d.Turn == nil {
		e.t.Fatal("no turn was delivered")
	}
	return d.Turn
}

func turnPath(turn uuid.UUID, rest string) string {
	return "/orchestrator/turns/" + turn.String() + "/" + rest
}

func (e *sessionEnv) saveNotes(turn uuid.UUID, body map[string]any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.call(http.MethodPut, turnPath(turn, "notes"), body)
}

func (e *sessionEnv) end(turn uuid.UUID) {
	e.t.Helper()
	decode[gen.OrchestratorTurn](e.t, e.saveNotes(turn, notes("Nothing is open.")), http.StatusOK)
}

func (e *sessionEnv) session() gen.OrchestratorSessionState {
	e.t.Helper()
	o := decode[gen.Orchestrator](e.t, e.do(http.MethodGet, "/orchestrator", nil), http.StatusOK)
	if o.Session == nil {
		e.t.Fatal("no session in the mode external")
	}
	return o.Session.State
}

func (e *sessionEnv) newTask(title string) map[string]any {
	return map[string]any{"project_id": e.project.Id, "title": title, "state": "backlog"}
}

func TestASessionGetsWhatWaitsAsOneTurn(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)

	if got := e.session(); got != gen.SessionNone {
		t.Errorf("before a wait the session is %s", got)
	}
	if d := e.start(); d.Turn != nil {
		t.Fatal("a turn without an event")
	}
	if got := e.session(); got != gen.SessionWaiting {
		t.Errorf("a wait that asked is %s", got)
	}
	e.clock.Advance(3 * time.Minute)
	if got := e.session(); got != gen.SessionNone {
		t.Errorf("a wait that stopped asking is %s", got)
	}

	m := e.say("Fix the typo on the login page")
	turn := e.take()
	if len(turn.Events) != 1 || turn.Events[0].Kind != "message" || *turn.Events[0].MessageId != m.Id {
		t.Errorf("events = %+v", turn.Events)
	}
	for _, want := range []string{"Fix the typo on the login page", turn.Id.String(), "windkraft orchestrator wait", "--message-id", "your own login"} {
		if !strings.Contains(turn.Brief, want) {
			t.Errorf("the brief misses %q", want)
		}
	}
	if got := e.session(); got != gen.SessionWorking {
		t.Errorf("with an open turn the session is %s", got)
	}
	// What arrives while a turn is open waits for the next one.
	e.say("And another thing")
	brief := decode[gen.OrchestratorBrief](t, e.call(http.MethodGet, "/orchestrator/brief", nil), http.StatusOK)
	if brief.WaitingEvents != 1 || brief.TurnId == nil || *brief.TurnId != turn.Id {
		t.Errorf("brief = %d events wait, turn %v", brief.WaitingEvents, brief.TurnId)
	}
	e.end(turn.Id)
	if got := e.session(); got != gen.SessionNone {
		t.Errorf("after the turn and without a new wait the session is %s", got)
	}
	next := e.take()
	if len(next.Events) != 1 || !strings.Contains(next.Brief, "And another thing") {
		t.Errorf("next = %+v", next.Events)
	}
	list := e.turns()
	if len(list) != 2 || list[1].State != gen.TurnDone || list[1].Source != gen.TurnExternal || list[1].CostUsd != nil {
		t.Errorf("turns = %+v", list)
	}
	// The scheduler starts no run for a session outside.
	e.noTurn()
}

func TestAnEventInsideItsMinuteStartsNoTurnAlone(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	task := decode[gen.Task](t, e.do(http.MethodPost, "/tasks", e.newTask("Release notes")), http.StatusCreated)
	e.exec("INSERT INTO orchestrator_events (kind, task_id, dedupe, due_at) VALUES ('task_done', $1, 'later', $2)",
		task.Id, e.clock.Now().Add(time.Minute))
	if d := e.start(); d.Turn != nil {
		t.Fatal("an event inside its window delivered a turn")
	}
	e.say("Now")
	if turn := e.take(); len(turn.Events) != 2 {
		t.Errorf("events = %+v, want the due one and the young one", turn.Events)
	}
}

func TestInputThatSpillsGoesIntoTheNextTurn(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	for range 4 {
		e.say(strings.Repeat("word ", 700))
	}
	first := e.take()
	if len(first.Events) >= 4 || len(first.Events) == 0 {
		t.Fatalf("the first turn took %d of 4", len(first.Events))
	}
	e.end(first.Id)
	if second := e.take(); len(first.Events)+len(second.Events) != 4 {
		t.Errorf("took %d and %d of 4", len(first.Events), len(second.Events))
	}
}

func TestNothingIsLostWhenASessionEndsEarly(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	m := e.say("File a task for the typo")

	d := e.start()
	first := d.Turn
	// The answer got lost: the same wait gets the same turn again.
	if again := e.delivery(&d.WaitId); again.Turn == nil || again.Turn.Id != first.Id {
		t.Fatalf("the same wait got %+v", again.Turn)
	}
	decode[gen.Task](t, e.named(m.Id.String(), e.newTask("The typo task")), http.StatusCreated)
	decode[gen.OrchestratorMessage](t, e.call(http.MethodPost, turnPath(first.Id, "message"),
		map[string]any{"body": "I filed it."}), http.StatusCreated)

	second := e.take()
	if second.Id == first.Id || len(second.Events) != 1 || *second.Events[0].MessageId != m.Id {
		t.Fatalf("second = %+v", second)
	}
	for _, want := range []string{"The turn before was not finished", "createTask", "I filed it."} {
		if !strings.Contains(second.Brief, want) {
			t.Errorf("the brief misses %q: %s", want, second.Brief)
		}
	}
	// Taking over is no failure, however often it happens.
	last := second
	for range 5 {
		last = e.take()
	}
	if !strings.Contains(last.Brief, "createTask") || len(last.Events) != 1 {
		t.Errorf("after 5 takeovers: %s", last.Brief)
	}
	if n := e.countRows("SELECT count(*) FROM orchestrator_events WHERE state = 'failed' OR failures > 0"); n != 0 {
		t.Errorf("%d events count a failure", n)
	}
	o := decode[gen.Orchestrator](t, e.do(http.MethodGet, "/orchestrator", nil), http.StatusOK)
	if o.NotReacting != nil || o.LastFailure != nil {
		t.Errorf("state = %+v", o)
	}
	if n := e.countRows("SELECT count(*) FROM orchestrator_turns WHERE state = 'dropped'"); n != 6 {
		t.Errorf("%d dropped turns, want 6", n)
	}
}

func TestTheNewestWaitWins(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	e.say("Fix it")
	older := e.start()
	newer := e.start()
	expectProblem(t, e.ask(&older.WaitId), http.StatusConflict, gen.Conflict)
	if newer.Turn == nil || newer.Turn.Id == older.Turn.Id {
		t.Fatalf("newer = %+v", newer.Turn)
	}
	// Nothing of the older session reaches the conversation any more.
	at := e.clock.Now().Add(time.Hour)
	for _, rec := range []*httptest.ResponseRecorder{
		e.call(http.MethodPost, turnPath(older.Turn.Id, "message"), map[string]any{"body": "Done."}),
		e.saveNotes(older.Turn.Id, notes("Old.")),
		e.call(http.MethodPost, turnPath(older.Turn.Id, "times"), map[string]any{"at": at, "note": "Look."}),
	} {
		expectProblem(t, rec, http.StatusConflict, gen.InvalidState)
	}
	if n := e.countRows("SELECT (SELECT count(*) FROM orchestrator_messages WHERE author = 'orchestrator') + (SELECT count(*) FROM orchestrator_times)"); n != 0 {
		t.Errorf("%d rows of the older session", n)
	}
}

func TestTwoFirstQuestionsOpenOneTurn(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	e.say("Fix it")
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			rec := e.ask(nil)
			if rec.Code != http.StatusOK {
				t.Errorf("first question: %d %s", rec.Code, rec.Body)
				return
			}
			wait := decode[gen.OrchestratorDelivery](t, rec, http.StatusOK).WaitId
			// The one that registered first may be refused.
			if rec := e.ask(&wait); rec.Code != http.StatusOK && rec.Code != http.StatusConflict {
				t.Errorf("second question: %d %s", rec.Code, rec.Body)
			}
		})
	}
	wg.Wait()
	if n := e.countRows("SELECT count(*) FROM orchestrator_turns WHERE state = 'running'"); n != 1 {
		t.Errorf("%d open turns", n)
	}
}

// refused is one write of a turn that must not be taken: a message, a time or
// the notes, and what the refusal says when the check has its own words.
type refused struct {
	message map[string]any
	time    map[string]any
	notes   map[string]any
	says    string
}

// earlierTurn stores a finished turn with notes, as the state before a case.
func (e *conversationEnv) earlierTurn(open string) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(e.t.Context(), `INSERT INTO orchestrator_turns (stage, state, notes) VALUES ('decide', 'done', $1) RETURNING id`,
		`{"text":"Before.","open":[`+open+`],"closed":[]}`).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// waitingForOnlyAPerson makes a task that waits for an approval that only a
// person gives.
func (e *conversationEnv) waitingForOnlyAPerson() uuid.UUID {
	e.t.Helper()
	approve := personStep("approve", "approval", "approve")
	approve["human"].(map[string]any)["person_only"] = true
	flow := decode[gen.Workflow](e.t, e.do(http.MethodPost, "/workflows",
		map[string]any{"name": "concepts", "steps": []map[string]any{approve, agentStep("build")}}), http.StatusCreated)
	task := e.newTask(e.env.project("concepts", flow.Id).Id, "A concept")
	e.tick()
	if n := e.countRows("SELECT count(*) FROM tasks WHERE id = $1 AND step_status = 'waiting_for_person'", task.Id); n != 1 {
		e.t.Fatal("the task does not wait for its approval")
	}
	return task.Id
}

// The writes of a session are checked like the result of a built-in turn: each
// case is refused by both.
func TestTheChecksOfATurnHoldForASessionToo(t *testing.T) {
	t.Parallel()
	question := func(extra map[string]any) map[string]any {
		out := map[string]any{"title": "Which?", "body": "", "options": []map[string]any{{"label": "a"}, {"label": "b"}}}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	message := func(questions ...any) map[string]any {
		return map[string]any{"body": "x", "questions": questions}
	}
	in := func(d time.Duration) map[string]any {
		return map[string]any{"at": time.Now().Add(d), "note": "x"}
	}
	static := func(r refused) func(*conversationEnv) refused {
		return func(*conversationEnv) refused { return r }
	}
	cases := []struct {
		name  string
		setup func(e *conversationEnv) refused
	}{
		{"6 questions", static(refused{message: message(question(nil), question(nil), question(nil), question(nil), question(nil), question(nil))})},
		{"recommends no option", static(refused{message: message(question(map[string]any{"recommended": 4}))})},
		{"a task that does not exist", static(refused{message: map[string]any{"body": "x", "cards": []any{
			map[string]any{"title": "Do", "body": "", "task_ids": []uuid.UUID{uuid.New()}},
		}}})},
		{"an effect on a step only a person approves", func(e *conversationEnv) refused {
			task := e.waitingForOnlyAPerson()
			effect := []any{map[string]any{"task_id": task, "outcome": "approve"}}
			return refused{message: message(question(map[string]any{
				"options": []any{map[string]any{"label": "a", "effects": effect}, map[string]any{"label": "b"}},
			})), says: "only a person gives"}
		}},
		{"the 21st open question", func(e *conversationEnv) refused {
			e.exec(`WITH m AS (INSERT INTO orchestrator_messages (author, turn_id, body) VALUES ('orchestrator', $1, 'x') RETURNING id)
				INSERT INTO orchestrator_questions (message_id, kind, title, body) SELECT m.id, 'card', 'x', '' FROM m, generate_series(1, 20)`, e.earlierTurn(""))
			return refused{message: map[string]any{"body": "x", "cards": []any{map[string]any{"title": "Do", "body": ""}}}, says: "20"}
		}},
		{"a time of 4 minutes", static(refused{time: in(4 * time.Minute)})},
		{"a time of 8 days", static(refused{time: in(8 * 24 * time.Hour)})},
		{"the 11th time", func(e *conversationEnv) refused {
			e.exec(`INSERT INTO orchestrator_times (at, note, turn_id) SELECT now() + interval '1 day', 'x', $1 FROM generate_series(1, 10)`, e.earlierTurn(""))
			return refused{time: in(time.Hour), says: "10"}
		}},
		{"a dropped open point", func(e *conversationEnv) refused {
			e.earlierTurn(`{"id":"typo","text":"The typo"}`)
			return refused{notes: notes("x"), says: "typo"}
		}},
		{"notes that are too long", static(refused{notes: map[string]any{"text": strings.Repeat("ü", 3500), "open": []any{}, "closed": []any{}}})},
		{"an id that is open and closed", static(refused{notes: map[string]any{
			"text": "x",
			"open": []any{map[string]any{"id": "a", "text": "A"}}, "closed": []any{map[string]any{"id": "a", "reason": "r"}},
		}})},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newSessionEnv(t)
			write := c.setup(e.conversationEnv)
			e.say("Fix it")
			turn := e.take()
			var rec *httptest.ResponseRecorder
			switch {
			case write.message != nil:
				rec = e.call(http.MethodPost, turnPath(turn.Id, "message"), write.message)
			case write.time != nil:
				rec = e.call(http.MethodPost, turnPath(turn.Id, "times"), write.time)
			default:
				rec = e.saveNotes(turn.Id, write.notes)
			}
			p := expectProblem(t, rec, http.StatusBadRequest, gen.ValidationFailed)
			if write.says != "" && (p.Detail == nil || !strings.Contains(*p.Detail, write.says)) {
				t.Errorf("the route does not say %q: %s", write.says, rec.Body)
			}

			b := newConversationEnv(t)
			write = c.setup(b)
			b.say("Fix it")
			b.finish2(b.turn(), `{"outcome":"decide","comment":"Needs a look."}`)
			all := b.starts()
			result := done(nil)
			switch {
			case write.message != nil:
				result["message"] = write.message
			case write.time != nil:
				result["set_times"] = []any{write.time}
			default:
				result["notes"] = write.notes
			}
			b.finish(all[len(all)-1], result)
			// The newest turn is the one of the message.
			got := b.turns()[0]
			if got.State == gen.TurnDone || got.State == gen.TurnPerforming {
				t.Errorf("a built-in turn takes it: %+v", got)
			}
			if write.says != "" && (got.FailureDetail == nil || !strings.Contains(*got.FailureDetail, write.says)) {
				t.Errorf("the built-in turn does not say %q: %v", write.says, got.FailureDetail)
			}
		})
	}
}

func TestTheLimitsOfASession(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	e.say("Fix it")
	first := e.take()
	open := map[string]any{"text": "x", "open": []any{map[string]any{"id": "typo", "text": "The typo"}}, "closed": []any{}}
	decode[gen.OrchestratorTurn](t, e.saveNotes(first.Id, open), http.StatusOK)
	// The same notes again change nothing, others are refused.
	decode[gen.OrchestratorTurn](t, e.saveNotes(first.Id, open), http.StatusOK)
	expectProblem(t, e.saveNotes(first.Id, notes("Other.")), http.StatusConflict, gen.InvalidState)

	e.say("Again")
	turn := e.take()
	dropped := expectProblem(t, e.saveNotes(turn.Id, notes("x")), http.StatusBadRequest, gen.ValidationFailed)
	if dropped.Detail == nil || !strings.Contains(*dropped.Detail, "typo") {
		t.Errorf("the refusal does not name the point: %+v", dropped)
	}

	at := e.clock.Now().Add(time.Hour)
	var last gen.OrchestratorTimeCreated
	for range 10 {
		last = decode[gen.OrchestratorTimeCreated](t, e.call(http.MethodPost, turnPath(turn.Id, "times"), map[string]any{"at": at, "note": "Look."}), http.StatusCreated)
	}
	expectProblem(t, e.call(http.MethodPost, turnPath(turn.Id, "times"), map[string]any{"at": at, "note": "11"}), http.StatusBadRequest, gen.ValidationFailed)
	for want, status := range []int{http.StatusNoContent, http.StatusNotFound} {
		if rec := e.call(http.MethodDelete, turnPath(turn.Id, "times/"+last.Id.String()), nil); rec.Code != status {
			t.Errorf("drop %d: %d %s", want, rec.Code, rec.Body)
		}
	}

	card := map[string]any{"title": "Do", "body": ""}
	message := decode[gen.OrchestratorMessage](t, e.call(http.MethodPost, turnPath(turn.Id, "message"),
		map[string]any{"body": "Please.", "cards": []any{card}}), http.StatusCreated)
	expectProblem(t, e.call(http.MethodPost, turnPath(turn.Id, "message"), map[string]any{"body": "More."}), http.StatusConflict, gen.Conflict)

	// The 21st open question is one too many.
	e.exec(`INSERT INTO orchestrator_questions (message_id, kind, title, body)
		SELECT $1, 'card', 'x', '' FROM generate_series(1, 19)`, message.Id)
	decode[gen.OrchestratorTurn](t, e.saveNotes(turn.Id, map[string]any{"text": "x", "open": []any{}, "closed": []any{map[string]any{"id": "typo", "reason": "Fixed."}}}), http.StatusOK)
	e.say("More")
	next := e.take()
	expectProblem(t, e.call(http.MethodPost, turnPath(next.Id, "message"), map[string]any{"body": "x", "cards": []any{card}}), http.StatusBadRequest, gen.ValidationFailed)
	closing := turnPath(next.Id, "questions/"+message.Questions[0].Id.String()+"/close")
	if rec := e.call(http.MethodPost, closing, map[string]any{"reason": "Done."}); rec.Code != http.StatusNoContent {
		t.Fatalf("close: %d %s", rec.Code, rec.Body)
	}
	expectProblem(t, e.call(http.MethodPost, closing, map[string]any{"reason": "Done."}), http.StatusConflict, gen.Conflict)
	decode[gen.OrchestratorMessage](t, e.call(http.MethodPost, turnPath(next.Id, "message"), map[string]any{"body": "x", "cards": []any{card}}), http.StatusCreated)
}

func TestWhatASessionDoesShowsUnderTheMessageItNames(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	early := e.say("Not delivered yet")
	expectProblem(t, e.named(early.Id.String(), e.newTask("No")), http.StatusBadRequest, gen.ValidationFailed)
	turn := e.take()
	e.end(turn.Id)
	m := early.Id.String()
	own := e.say("Later")
	for name, id := range map[string]string{"unknown": uuid.NewString(), "no id": "seven", "not delivered": own.Id.String()} {
		p := expectProblem(t, e.named(id, e.newTask("No")), http.StatusBadRequest, gen.ValidationFailed)
		if p.Errors == nil || (*p.Errors)[0].Field != "Windkraft-Message" {
			t.Errorf("%s: %+v", name, p)
		}
	}
	if n := e.taskCount(); n != 0 {
		t.Fatalf("%d tasks were created", n)
	}

	// A message of an earlier turn can be named.
	task := decode[gen.Task](t, e.named(m, e.newTask("Done")), http.StatusCreated)
	decode[gen.Task](t, e.call(http.MethodPost, "/tasks", e.newTask("In the log only")), http.StatusCreated)
	e.authorityOf(gen.KeyTasks, gen.AuthorityAsk)
	entry := decode[gen.OrchestratorLogEntry](t, e.named(m, e.newTask("Proposed")), http.StatusAccepted)
	decode[gen.OrchestratorLogEntry](t, e.named(m, e.newTask("Proposed")), http.StatusAccepted)
	e.authorityOf(gen.KeyTasks, gen.AuthorityNever)
	expectProblem(t, e.named(m, e.newTask("Refused")), http.StatusForbidden, gen.Forbidden)

	states := func() []gen.OrchestratorActionState {
		var out []gen.OrchestratorActionState
		for _, a := range e.message(early.Id).Actions {
			out = append(out, a.State)
		}
		return out
	}
	want := []gen.OrchestratorActionState{gen.ActionDone, gen.ActionProposed, gen.ActionRefused}
	if got := states(); !slices.Equal(got, want) {
		t.Fatalf("states = %v, want %v", got, want)
	}
	if a := e.message(early.Id).Actions[0]; a.Task == nil || a.Task.Id != task.Id || a.Entry == nil {
		t.Errorf("action = %+v", a)
	}

	e.authorityOf(gen.KeyTasks, gen.AuthorityAlone)
	decode[gen.OrchestratorLogEntry](t, e.env.decide(entry.Id, "accept", nil), http.StatusOK)
	decode[gen.OrchestratorLogEntry](t, e.env.decide(e.message(early.Id).Actions[0].Entry.Id, "take-back", nil), http.StatusOK)
	want = []gen.OrchestratorActionState{gen.ActionTakenBack, gen.ActionDone, gen.ActionRefused}
	if got := states(); !slices.Equal(got, want) {
		t.Errorf("states = %v, want %v", got, want)
	}
	if a := e.message(early.Id).Actions[1]; a.Task == nil {
		t.Errorf("an accepted proposal links no task: %+v", a)
	}
}

func TestLeavingTheModeEndsTheTurnAndTheWait(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	e.say("Fix it")
	d := e.start()
	e.mode("built-in")
	expectProblem(t, e.ask(&d.WaitId), http.StatusUnauthorized, gen.Unauthenticated)
	if got := e.turns()[0]; got.State != gen.TurnDropped {
		t.Errorf("turn = %+v", got)
	}
	if n := e.countRows("SELECT count(*) FROM orchestrator WHERE wait_id IS NOT NULL"); n != 0 {
		t.Error("the wait is kept")
	}
	expectProblem(t, e.do(http.MethodGet, "/orchestrator/brief", nil), http.StatusConflict, gen.InvalidState)

	// A built-in turn that still runs holds the deliveries back.
	e.say("Now built in")
	start := e.turn()
	e.mode("external")
	e.say("Now outside")
	if got := e.start(); got.Turn != nil {
		t.Fatal("delivered while the built-in run is alive")
	}
	e.finishRun(start.RunID, "")
	if got := e.start(); got.Turn == nil {
		t.Error("not delivered after the run ended")
	}
}

func TestWhoMayUseTheRoutesOfASession(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	tokens := e.withTokens()
	id := uuid.NewString()
	writes := []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/orchestrator/turns", map[string]any{}},
		{http.MethodPost, "/orchestrator/turns/" + id + "/message", map[string]any{"body": "x"}},
		{http.MethodPut, "/orchestrator/turns/" + id + "/notes", notes("x")},
		{http.MethodPost, "/orchestrator/turns/" + id + "/times", map[string]any{"at": time.Now(), "note": "x"}},
		{http.MethodDelete, "/orchestrator/turns/" + id + "/times/" + id, nil},
		{http.MethodPost, "/orchestrator/turns/" + id + "/questions/" + id + "/close", map[string]any{"reason": "x"}},
	}
	for _, w := range writes {
		for name, rec := range map[string]*httptest.ResponseRecorder{
			"session": e.do(w.method, w.path, w.body),
			"wkp":     doWith(tokens, personalToken, w.method, w.path, w.body),
			"wkt":     doWith(tokens, readToken, w.method, w.path, w.body),
		} {
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s %s as %s = %d %s, want 403", w.method, w.path, name, rec.Code, rec.Body)
			}
		}
		if w.path != "/orchestrator/turns" {
			expectProblem(t, e.call(w.method, w.path, w.body), http.StatusNotFound, gen.NotFound)
		}
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"session": e.do(http.MethodGet, "/orchestrator/brief", nil),
		"wkp":     doWith(tokens, personalToken, http.MethodGet, "/orchestrator/brief", nil),
		"wko":     e.call(http.MethodGet, "/orchestrator/brief", nil),
	} {
		if rec.Code != http.StatusOK {
			t.Errorf("brief as %s = %d %s", name, rec.Code, rec.Body)
		}
	}
	expectProblem(t, doWith(tokens, readToken, http.MethodGet, "/orchestrator/brief", nil), http.StatusForbidden, gen.Forbidden)

	// The turn of the built-in orchestrator has no brief of a session either.
	e.mode("built-in")
	e.say("Fix it")
	start := e.turn()
	for _, w := range writes {
		if rec := doWith(e.tokens, start.ReadToken, w.method, w.path, w.body); rec.Code != http.StatusForbidden {
			t.Errorf("the turn calls %s %s = %d", w.method, w.path, rec.Code)
		}
	}
	expectProblem(t, doWith(e.tokens, start.ReadToken, http.MethodGet, "/orchestrator/brief", nil), http.StatusForbidden, gen.Forbidden)
}

func TestReadingTheBriefChangesNothing(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	e.say("Fix it")
	state := func() int {
		return e.countRows(`SELECT hashtext(concat(
			(SELECT string_agg(e::text, ',' ORDER BY e.id) FROM orchestrator_events e),
			(SELECT string_agg(t::text, ',' ORDER BY t.id) FROM orchestrator_turns t),
			(SELECT wait_id FROM orchestrator)))`)
	}
	before := state()
	for range 2 {
		got := decode[gen.OrchestratorBrief](t, e.call(http.MethodGet, "/orchestrator/brief", nil), http.StatusOK)
		if got.TurnId != nil || got.WaitingEvents != 1 || !strings.Contains(got.Brief, "1 events wait") {
			t.Errorf("brief = %+v", got)
		}
	}
	if state() != before {
		t.Error("reading the brief changed a row")
	}
}

func TestARuleOfASessionWaitsForAPerson(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	entry := decode[gen.OrchestratorLogEntry](t, e.call(http.MethodPost, "/orchestrator/rules", map[string]any{"text": "ASK-BEFORE-CANCEL"}), http.StatusAccepted)
	rules := func() string {
		brief := decode[gen.OrchestratorBrief](t, e.call(http.MethodGet, "/orchestrator/brief", nil), http.StatusOK).Brief
		rules, _, _ := strings.Cut(brief, "# Input")
		return rules
	}
	if strings.Contains(rules(), "ASK-BEFORE-CANCEL") {
		t.Error("a proposed rule is in the brief")
	}
	decode[gen.OrchestratorLogEntry](t, e.env.decide(entry.Id, "accept", nil), http.StatusOK)
	if !strings.Contains(rules(), "ASK-BEFORE-CANCEL") {
		t.Error("the accepted rule is not in the brief")
	}
	id := decode[gen.OrchestratorRuleList](t, e.call(http.MethodGet, "/orchestrator/rules", nil), http.StatusOK).Items[0].Id
	decode[gen.OrchestratorLogEntry](t, e.call(http.MethodPatch, "/orchestrator/rules/"+id.String(), map[string]any{"enabled": false}), http.StatusAccepted)
	expectProblem(t, e.call(http.MethodDelete, "/orchestrator/rules/"+id.String(), nil), http.StatusForbidden, gen.SessionRequired)
}

func TestASessionThatWaitsCountsAsReacting(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	task := decode[gen.Task](t, e.do(http.MethodPost, "/tasks", e.newTask("Waits")), http.StatusCreated)
	e.exec(`UPDATE tasks SET state = 'needs_attention', attention_audience = 'orchestrator', attention_reason = 'stopped',
		attention_at = $2 WHERE id = $1`, task.Id, e.clock.Now())
	d := e.start()
	e.exec("UPDATE orchestrator SET token_created_at = $1", e.clock.Now())
	for range 31 {
		e.clock.Advance(time.Minute)
		// The database writes the last use with its own clock.
		e.delivery(&d.WaitId)
		e.exec("UPDATE orchestrator SET token_last_used_at = $1", e.clock.Now())
	}
	e.tick()
	o := decode[gen.Orchestrator](t, e.do(http.MethodGet, "/orchestrator", nil), http.StatusOK)
	if o.NotReacting != nil {
		t.Errorf("a session that waits is reported: %+v", o.NotReacting)
	}

	// The session ends: it asks no more.
	e.clock.Advance(31 * time.Minute)
	e.exec("UPDATE orchestrator SET token_created_at = $1, token_last_used_at = $1", e.clock.Now().Add(-31*time.Minute))
	e.tick()
	o = decode[gen.Orchestrator](t, e.do(http.MethodGet, "/orchestrator", nil), http.StatusOK)
	if o.NotReacting == nil {
		t.Error("a session that ended is not reported")
	}
}
