// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
)

// conversationEnv is an installation with the built-in orchestrator on.
type conversationEnv struct {
	*turnEnv
	// tokens accepts the read token of a run, which the hub checks.
	tokens http.Handler
}

func newConversationEnv(t *testing.T) *conversationEnv {
	t.Helper()
	e := &conversationEnv{turnEnv: newTurnEnv(t)}
	e.mode("built-in")
	store, err := runnerhub.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	shutdown := make(chan struct{})
	t.Cleanup(func() { close(shutdown) })
	hub, err := runnerhub.New(runnerhub.Options{
		Pool: e.pool, Reports: e.svc.Reports(), Store: store, Bus: e.bus, Logger: e.logger, Shutdown: shutdown,
	})
	if err != nil {
		t.Fatal(err)
	}
	e.tokens, err = httpserver.New(httpserver.Options{
		Logger: e.logger, Metrics: httpserver.NewMetrics(), Database: e.pool,
		AllowedOrigins: []string{origin}, AllowedHosts: []string{host},
		API: e.api, Events: e.bus, Sessions: noSessions{}, RunReadAuth: hub, Orchestrator: e.api.Orchestrator(),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return e
}

func (e *conversationEnv) mode(mode string) {
	e.t.Helper()
	decode[gen.Orchestrator](e.t, e.do(http.MethodPatch, "/orchestrator", map[string]any{"mode": mode}), http.StatusOK)
}

func (e *conversationEnv) say(text string) gen.OrchestratorMessage {
	e.t.Helper()
	return decode[gen.OrchestratorMessage](e.t, e.do(http.MethodPost, "/orchestrator/messages", map[string]any{"body": text}), http.StatusCreated)
}

func (e *conversationEnv) message(id uuid.UUID) gen.OrchestratorMessage {
	e.t.Helper()
	return decode[gen.OrchestratorMessage](e.t, e.do(http.MethodGet, "/orchestrator/messages/"+id.String(), nil), http.StatusOK)
}

func (e *conversationEnv) conversation() []gen.OrchestratorMessage {
	e.t.Helper()
	return decode[gen.OrchestratorMessageList](e.t, e.do(http.MethodGet, "/orchestrator/messages", nil), http.StatusOK).Items
}

func (e *conversationEnv) turns() []gen.OrchestratorTurn {
	e.t.Helper()
	return decode[gen.OrchestratorTurnList](e.t, e.do(http.MethodGet, "/orchestrator/turns", nil), http.StatusOK).Items
}

func (e *conversationEnv) starts() []engine.RunStart {
	e.hub.mu.Lock()
	defer e.hub.mu.Unlock()
	var out []engine.RunStart
	for _, s := range e.hub.starts {
		if s.TurnID != uuid.Nil {
			out = append(out, s)
		}
	}
	return out
}

// turn runs a tick and returns the run of a turn that started.
func (e *conversationEnv) turn() engine.RunStart {
	e.t.Helper()
	before := len(e.starts())
	e.tick()
	all := e.starts()
	if len(all) != before+1 {
		e.t.Fatalf("%d runs of turns started, want 1", len(all)-before)
	}
	return all[len(all)-1]
}

func (e *conversationEnv) noTurn() {
	e.t.Helper()
	before := len(e.starts())
	e.tick()
	e.tick()
	if n := len(e.starts()) - before; n != 0 {
		e.t.Fatalf("%d runs of turns started, want none: %s", n, e.starts()[len(e.starts())-1].Brief)
	}
}

// finish ends the run of a turn with a result and performs what it holds.
func (e *conversationEnv) finish(start engine.RunStart, result map[string]any) {
	e.t.Helper()
	raw, err := json.Marshal(result)
	if err != nil {
		e.t.Fatal(err)
	}
	e.finishRun(start.RunID, string(raw))
	e.tick()
}

func notes(text string) map[string]any {
	return map[string]any{"text": text, "open": []any{}, "closed": []any{}}
}

func done(extra map[string]any) map[string]any {
	out := map[string]any{"outcome": "done", "comment": "Sorted.", "notes": notes("Nothing is open.")}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// decide posts a message and hands it to the strong model.
func (e *conversationEnv) decide(text string) (gen.OrchestratorMessage, engine.RunStart) {
	e.t.Helper()
	m := e.say(text)
	e.finish2(e.turn(), `{"outcome":"decide","comment":"Needs a look."}`)
	all := e.starts()
	return m, all[len(all)-1]
}

// finish2 ends a run of the small model that hands over: the next run starts
// with the tick.
func (e *conversationEnv) finish2(start engine.RunStart, result string) {
	e.t.Helper()
	n := len(e.starts())
	e.finishRun(start.RunID, result)
	e.tick()
	if len(e.starts()) != n+1 {
		e.t.Fatalf("the strong model did not start: %d runs, want %d", len(e.starts()), n+1)
	}
}

func (e *conversationEnv) create(title string) map[string]any {
	return map[string]any{
		"operation": "createTask", "reason": "No open task covers it.",
		"body": map[string]any{"project_id": e.project.Id, "title": title},
	}
}

func (e *conversationEnv) taskCount() int {
	e.t.Helper()
	return e.countRows("SELECT count(*) FROM tasks")
}

func TestAMessageBecomesATaskThroughTheSmallModel(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	m := e.say("Fix the typo in the login hint")
	if m.Author != gen.AuthorPerson || m.TurnId != nil {
		t.Fatalf("message = %+v", m)
	}
	start := e.turn()
	for _, want := range []string{"Fix the typo in the login hint", e.project.Id.String(), "the first of two stages"} {
		if !strings.Contains(start.Brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, start.Brief)
		}
	}
	if start.StepKey != "orchestrator" || start.RepositoryURL != "" || start.TaskID != uuid.Nil || start.ReadToken == "" {
		t.Errorf("start = %+v", start)
	}
	e.finish(start, map[string]any{
		"outcome": "done", "comment": "A small fix.", "message": map[string]any{"body": "I created the task."},
		"actions": []any{e.create("Fix the typo")},
	})

	got := e.message(m.Id)
	if len(got.Actions) != 1 || got.Actions[0].State != gen.ActionDone || got.Actions[0].Task == nil || got.Actions[0].Entry == nil {
		t.Fatalf("what came of it = %+v", got.Actions)
	}
	list := e.conversation()
	if len(list) != 2 || list[0].Author != gen.AuthorOrchestrator || list[0].Body != "I created the task." || list[0].TurnId == nil || *list[0].TurnId != *got.TurnId {
		t.Errorf("conversation = %+v", list)
	}
	turns := e.turns()
	if len(turns) != 1 || turns[0].State != gen.TurnDone || turns[0].Stage != gen.StageSort || turns[0].Notes != nil {
		t.Errorf("turns = %+v", turns)
	}
	// Its own action wakes nobody.
	e.noTurn()
}

func TestTheStrongModelTakesOverAndKeepsNotes(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	_, start := e.decide("We need billing per project.")
	for _, want := range []string{"We need billing per project.", "Your notes:", "there are no notes yet"} {
		if !strings.Contains(start.Brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, start.Brief)
		}
	}
	first := done(nil)
	first["notes"] = map[string]any{"text": "Billing is a new subject.", "open": []any{map[string]any{"id": "billing", "text": "Ask about the cost."}}, "closed": []any{}}
	e.finish(start, first)

	// A person corrects a message: the small model is skipped.
	m := e.say("Also per account.")
	next := e.turn()
	if !strings.Contains(next.Brief, "the first of two stages") {
		t.Errorf("a new message goes to the small model:\n%s", next.Brief)
	}
	e.finish2(next, `{"outcome":"decide","comment":"Belongs to billing."}`)
	start = e.starts()[len(e.starts())-1]
	if !strings.Contains(start.Brief, "Ask about the cost.") || !strings.Contains(start.Brief, m.Id.String()) {
		t.Errorf("the brief lacks the notes or the message:\n%s", start.Brief)
	}
	// Notes that drop an open point are refused and the run repeats once.
	raw, _ := json.Marshal(done(nil))
	e.finishRun(start.RunID, string(raw))
	e.tick()
	repeat := e.starts()[len(e.starts())-1]
	if repeat.RunID == start.RunID || !strings.Contains(repeat.Brief, "billing") || !strings.Contains(repeat.Brief, "The run before of this turn failed") {
		t.Errorf("the repeat does not say what was wrong:\n%s", repeat.Brief)
	}
}

func TestActionsKeepWhatCameOfThem(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	m, start := e.decide("Three things.")
	blocked := e.create("Second")
	blocked["blocked_by_new"] = []int{1}
	bad := e.create("No project")
	bad["body"] = map[string]any{"project_id": uuid.New(), "title": "No project"}
	before := e.taskCount()
	e.finish(start, done(map[string]any{"actions": []any{
		e.create("First"), bad, blocked,
		map[string]any{"operation": "retryTask", "task_id": uuid.New(), "reason": "It failed."},
	}}))
	got := e.message(m.Id).Actions
	states := []gen.OrchestratorActionState{}
	for _, a := range got {
		states = append(states, a.State)
	}
	if !slices.Equal(states, []gen.OrchestratorActionState{gen.ActionDone, gen.ActionFailed, gen.ActionFailed, gen.ActionFailed}) {
		t.Fatalf("states = %v: %+v", states, got)
	}
	if got[2].Detail == nil || !strings.Contains(*got[2].Detail, "was not created") || e.taskCount() != before+1 {
		t.Errorf("detail = %v, tasks = %d", got[2].Detail, e.taskCount())
	}
	// A refusal alone wakes no turn, and the next brief names it.
	e.noTurn()
	_, next := e.decide("And now?")
	for _, want := range []string{"retryTask", "was failed"} {
		if !strings.Contains(next.Brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, next.Brief)
		}
	}
}

func TestPerformingContinuesAfterARestart(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	_, start := e.decide("Three tasks.")
	raw, _ := json.Marshal(done(map[string]any{"actions": []any{e.create("One"), e.create("Two"), e.create("Three")}}))
	e.finishRun(start.RunID, string(raw))
	// The first two were performed before the server stopped.
	e.exec("UPDATE orchestrator_turn_actions SET state = 'done' WHERE position < 2")
	before := e.taskCount()
	e.tick()
	e.tick()
	if got := e.taskCount() - before; got != 1 {
		t.Errorf("%d tasks were created, want the third only", got)
	}
	if turns := e.turns(); turns[0].State != gen.TurnDone {
		t.Errorf("turn = %+v", turns[0])
	}
}

func TestResultsTheRulesRefuse(t *testing.T) {
	t.Parallel()
	for name, result := range map[string]func(e *conversationEnv) map[string]any{
		"21 actions": func(e *conversationEnv) map[string]any {
			actions := make([]any, 21)
			for i := range actions {
				actions[i] = e.create(fmt.Sprintf("Task %d", i))
			}
			return done(map[string]any{"actions": actions})
		},
		"an unknown field": func(*conversationEnv) map[string]any { return done(map[string]any{"extra": 1}) },
		"an unknown operation": func(*conversationEnv) map[string]any {
			return done(map[string]any{"actions": []any{map[string]any{"operation": "deleteProject", "reason": "r"}}})
		},
		"no notes": func(*conversationEnv) map[string]any { return map[string]any{"outcome": "done", "comment": "c"} },
		"a time too soon": func(e *conversationEnv) map[string]any {
			return done(map[string]any{"set_times": []any{map[string]any{"at": e.clock.Now().Add(time.Minute), "note": "n"}}})
		},
		"a time too far": func(e *conversationEnv) map[string]any {
			return done(map[string]any{"set_times": []any{map[string]any{"at": e.clock.Now().Add(8 * 24 * time.Hour), "note": "n"}}})
		},
		"a foreign message": func(e *conversationEnv) map[string]any {
			a := e.create("x")
			a["message_id"] = uuid.New()
			return done(map[string]any{"actions": []any{a}})
		},
		"an effect on no request": func(e *conversationEnv) map[string]any {
			task := e.taskOfPriority(e.project.Id, "Waits for nothing", "normal")
			return done(map[string]any{"message": map[string]any{"body": "?", "questions": []any{map[string]any{
				"title": "Go?", "body": "b", "options": []any{
					map[string]any{"label": "Yes", "effects": []any{map[string]any{"task_id": task.Id, "outcome": "approve"}}},
					map[string]any{"label": "No"},
				},
			}}}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newConversationEnv(t)
			_, start := e.decide("Go.")
			raw, _ := json.Marshal(result(e))
			tasks := e.taskCount()
			e.finishRun(start.RunID, string(raw))
			var failure string
			if err := e.pool.QueryRow(t.Context(), "SELECT failure FROM runs WHERE id = $1", start.RunID).Scan(&failure); err != nil || failure != "invalid_result" {
				t.Errorf("run failure = %q, %v", failure, err)
			}
			if e.taskCount() != tasks || len(e.conversation()) != 1 {
				t.Error("a refused result stored something")
			}
		})
	}
}

func TestAFailedTurnRepeatsOnceAndCanBeTriedAgain(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	e.say("Fix it")
	fail := func() {
		start := e.turn()
		e.finishRun(start.RunID, "not json")
		e.finishRun(e.turn().RunID, "not json")
		e.noTurn()
	}
	fail()
	o := decode[gen.Orchestrator](t, e.do(http.MethodGet, "/orchestrator", nil), http.StatusOK)
	if o.LastFailure == nil || !strings.Contains(o.LastFailure.Detail, "not valid JSON") || len(o.FailedEvents) != 0 {
		t.Fatalf("state = %+v", o)
	}
	retry := func() {
		id := e.turns()[0].Id
		decode[gen.OrchestratorTurn](t, e.do(http.MethodPost, "/orchestrator/turns/"+id.String()+"/retry", nil), http.StatusOK)
	}
	retry()
	fail()
	retry()
	fail()
	// After three failed turns the event is closed and stays visible.
	o = decode[gen.Orchestrator](t, e.do(http.MethodGet, "/orchestrator", nil), http.StatusOK)
	if len(o.FailedEvents) != 1 || o.FailedEvents[0].Kind != "message" {
		t.Fatalf("failed events = %+v", o.FailedEvents)
	}
	expectProblem(t, e.do(http.MethodPost, "/orchestrator/turns/"+e.turns()[0].Id.String()+"/retry", nil), http.StatusConflict, gen.Conflict)
}

func TestTheDailyLimitStopsTurns(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	patch := func(limit any) gen.Orchestrator {
		return decode[gen.Orchestrator](t, e.do(http.MethodPatch, "/orchestrator", map[string]any{"daily_limit_usd": limit}), http.StatusOK)
	}
	patch(1.0)
	e.say("Fix it")
	start := e.turn()
	e.finish(start, map[string]any{"outcome": "done", "comment": "Nothing to do."})
	e.exec("UPDATE runs SET usage_cost_micros = 2000000 WHERE id = $1", start.RunID)
	e.say("And this")
	e.noTurn()
	o := decode[gen.Orchestrator](t, e.do(http.MethodGet, "/orchestrator", nil), http.StatusOK)
	if o.DailyLimitReachedUntil == nil || o.DailyLimitUsd == nil || *o.DailyLimitUsd != 1 {
		t.Fatalf("state = %+v", o)
	}
	if got := patch(5.0); got.DailyLimitReachedUntil != nil {
		t.Errorf("a raised limit is still reached: %+v", got)
	}
	e.turn()
}

func TestTurningTheOrchestratorOffEndsTheTurn(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	e.say("Fix it")
	start := e.turn()
	e.mode("off")
	if turns := e.turns(); turns[0].State != gen.TurnDropped {
		t.Fatalf("turn = %+v", turns[0])
	}
	tasks := e.taskCount()
	raw, _ := json.Marshal(map[string]any{"outcome": "done", "comment": "c", "actions": []any{e.create("Late")}})
	e.finishRun(start.RunID, string(raw))
	e.tick()
	if e.taskCount() != tasks {
		t.Error("a turn of an orchestrator that is off acted")
	}
	expectProblem(t, e.do(http.MethodPost, "/orchestrator/messages", map[string]any{"body": "Hello"}), http.StatusConflict, gen.Conflict)
	// With a session outside, a message is stored and no turn answers.
	e.mode("external")
	e.say("Hello")
	e.noTurn()
}

func TestWhoReadsAndWritesTheConversation(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	m := e.say("Fix it")
	start := e.turn()
	reads := []string{"/orchestrator/messages", "/orchestrator/messages/" + m.Id.String(), "/orchestrator/turns", "/orchestrator/rules"}
	task := e.taskOfPriority(e.project.Id, "A task", "normal")
	e.tick()
	asRun := func(token, method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, "/v1"+path, strings.NewReader("{}"))
		req.Host = host
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		e.tokens.ServeHTTP(rec, req)
		return rec
	}
	var other string
	for _, s := range e.hub.starts {
		if s.TaskID == task.Id {
			other = s.ReadToken
		}
	}
	for _, path := range reads {
		if rec := asRun(start.ReadToken, http.MethodGet, path); rec.Code != http.StatusOK {
			t.Errorf("the turn reads %s: %d %s", path, rec.Code, rec.Body)
		}
	}
	for _, path := range append(reads, "/runs/"+start.RunID.String()+"/recording") {
		expectProblem(t, asRun(other, http.MethodGet, path), http.StatusForbidden, gen.Forbidden)
	}
	writes := map[string]string{
		"/orchestrator/messages": http.MethodPost,
		"/orchestrator/rules":    http.MethodPost,
	}
	for path, method := range writes {
		if rec := asRun(start.ReadToken, method, path); rec.Code != http.StatusForbidden {
			t.Errorf("the turn writes %s: %d %s", path, rec.Code, rec.Body)
		}
	}
	// A session outside works with the same conversation, so it reads it and
	// what failed. It writes a message with its turn only, and never into a run.
	e.mode("off")
	outside := e.orchestratorToken()
	for _, path := range reads {
		if rec := e.asToken(outside, http.MethodGet, path, "", nil); rec.Code != http.StatusOK {
			t.Errorf("the session reads %s: %d %s", path, rec.Code, rec.Body)
		}
	}
	expectProblem(t, e.asToken(outside, http.MethodGet, "/runs/"+start.RunID.String()+"/recording", "", nil), http.StatusForbidden, gen.Forbidden)
	expectProblem(t, e.asToken(outside, http.MethodPost, "/orchestrator/messages", "why", map[string]any{"body": "x"}), http.StatusForbidden, gen.Forbidden)
	e.exec("UPDATE orchestrator_events SET state = 'failed', detail = 'WHAT-A-PERSON-WROTE'")
	e.exec("UPDATE orchestrator_turns SET state = 'failed', failure_detail = 'WHAT-THE-TURN-SAID'")
	body := e.asToken(outside, http.MethodGet, "/orchestrator", "", nil).Body.String()
	for _, detail := range []string{"WHAT-A-PERSON-WROTE", "WHAT-THE-TURN-SAID"} {
		if !strings.Contains(body, detail) {
			t.Errorf("the session does not see %s: %s", detail, body)
		}
	}
}

func TestATurnSteersProjectsAndRunners(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	flow := e.flowOf(nil)
	group := decode[gen.PriorityGroup](t, e.do(http.MethodPost, "/priority-groups", map[string]any{"name": "first"}), http.StatusCreated).Id
	runner := decode[gen.RunnerList](t, e.do(http.MethodGet, "/runners", nil), http.StatusOK).Items[0]
	_, start := e.decide("Use the small workflow and more slots.")
	for _, want := range []string{"Runners (ID, name", runner.Id.String(), "Authority: projects ask, runners ask.", "Only one runner is enabled"} {
		if !strings.Contains(start.Brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, start.Brief)
		}
	}
	e.authorityOf(gen.KeyRunners, gen.AuthorityAlone)
	body := runnerBodyOf(runner)
	body.Capacity[0].Slots = 7
	action := func(operation, target string, id uuid.UUID, body any) map[string]any {
		return map[string]any{"operation": operation, target: id, "reason": "Asked for it.", "body": body}
	}
	e.finish(start, done(map[string]any{"actions": []any{
		action("updateProject", "project_id", e.project.Id, map[string]any{"workflow_id": flow.Id}),
		action("setProjectPriorityGroup", "project_id", e.project.Id, map[string]any{"priority_group_id": group}),
		action("replaceRunner", "runner_id", runner.Id, body),
	}}))

	if got := e.getRunner(runner.Id); got.Capacity[0].Slots != 7 {
		t.Errorf("slots = %+v", got.Capacity)
	}
	log := e.entries("")
	if len(log) != 3 {
		t.Fatalf("log = %+v", log)
	}
	for _, entry := range log {
		if entry.Operation == "replaceRunner" {
			continue
		}
		decode[gen.OrchestratorLogEntry](t, e.env.decide(entry.Id, "accept", nil), http.StatusOK)
	}
	got := e.getProject(e.project.Id)
	if got.WorkflowId != flow.Id || got.PriorityGroupId == nil || *got.PriorityGroupId != group {
		t.Errorf("project = %+v", got)
	}
}
