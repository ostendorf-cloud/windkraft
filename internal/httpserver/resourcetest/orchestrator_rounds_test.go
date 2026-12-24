// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// roundEnv is a conversation in which the orchestrator asks several models.
type roundEnv struct {
	*conversationEnv
	seen int
}

func newRoundEnv(t *testing.T, authority string) *roundEnv {
	t.Helper()
	e := &roundEnv{conversationEnv: newConversationEnv(t)}
	decode[gen.Orchestrator](t, e.do(http.MethodPatch, "/orchestrator", map[string]any{
		"authority": []map[string]any{{"key": "opinions", "mode": authority}},
	}), http.StatusOK)
	return e
}

// models ticks and returns the runs of rounds that started since the last call.
func (e *roundEnv) models(want int) []engine.RunStart {
	e.t.Helper()
	all := func() []engine.RunStart {
		e.hub.mu.Lock()
		defer e.hub.mu.Unlock()
		var out []engine.RunStart
		for _, s := range e.hub.starts {
			if s.OpinionJobID != uuid.Nil {
				out = append(out, s)
			}
		}
		return out
	}
	if len(all()) < e.seen+want {
		e.tick()
	}
	got := all()[e.seen:]
	if len(got) != want {
		e.t.Fatalf("%d runs of rounds started, want %d", len(got), want)
	}
	e.seen += want
	return got
}

// answer lets two models and the summary of a round without a dispute end.
func (e *roundEnv) answer() {
	e.t.Helper()
	starts := e.models(2)
	e.finishRun(starts[0].RunID, opinionText("Alpha says yes."))
	e.finishRun(starts[1].RunID, opinionText("Beta says yes."))
	e.finishRun(e.models(1)[0].RunID, summary(false))
}

func (e *roundEnv) roundsOf(task uuid.UUID) []gen.OpinionRound {
	e.t.Helper()
	return decode[gen.OpinionRoundList](e.t, e.do(http.MethodGet, "/tasks/"+task.String()+"/opinions", nil), http.StatusOK).Items
}

func (e *roundEnv) wakes() int {
	e.t.Helper()
	return e.count("SELECT count(*) FROM orchestrator_events WHERE kind = 'round_ended'")
}

func roundAfter(position int) map[string]any {
	return map[string]any{
		"operation": "requestTaskOpinions", "after": position, "reason": "A person asked for it.",
		"body": models("alpha", "beta"),
	}
}

func (e *roundEnv) backlog(title string) map[string]any {
	a := e.create(title)
	a["body"].(map[string]any)["state"] = "backlog"
	a["body"].(map[string]any)["description"] = "Should we do it?"
	return a
}

func TestARoundAskedInTheConversationIsAnswered(t *testing.T) {
	t.Parallel()
	e := newRoundEnv(t, "alone")
	m, start := e.decide("Discuss with the others whether we should do X.")
	for _, want := range []string{"Your authority for opinions: alone", "Program claude, known models: ", "requestTaskOpinions"} {
		if !strings.Contains(start.Brief, want) {
			t.Errorf("the brief lacks %q", want)
		}
	}
	e.finish(start, done(map[string]any{"actions": []any{e.backlog("Do X?"), roundAfter(0)}}))

	actions := e.message(m.Id).Actions
	if len(actions) != 2 || actions[1].State != gen.ActionDone || actions[1].Task == nil || actions[0].Task == nil ||
		actions[1].Task.Id != actions[0].Task.Id || actions[1].Round == nil || *actions[1].Round != gen.OpinionRoundStateRunning || actions[0].Round != nil {
		t.Fatalf("actions = %+v", actions)
	}
	task := actions[0].Task.Id
	if got := e.getTask(task); got.State != gen.TaskStateBacklog || got.CurrentRunId != nil {
		t.Errorf("the discussion started the task: %+v", got)
	}

	starts := e.models(2)
	e.finishRun(starts[0].RunID, opinionText("Alpha says yes."))
	e.finishRun(starts[1].RunID, opinionText("Beta says no."))
	e.finishRun(e.models(1)[0].RunID, summary(true))
	for _, s := range e.models(2) {
		e.finishRun(s.RunID, reactions("disagree", "open"))
	}
	if n := e.wakes(); n != 0 {
		t.Fatalf("%d events before the round ended", n)
	}
	e.finishRun(e.models(1)[0].RunID, `{"outcome":"recommendation","comment":"c","recommendation":"Make it a setting.","decision":"Which number?"}`)
	if n := e.wakes(); n != 1 {
		t.Fatalf("%d events, want 1", n)
	}

	// The turn starts at once and skips the small model.
	answer := e.turn()
	for _, want := range []string{
		"A round of opinions ended", "State of the round: done", "Opinion 1 is of claude alpha", "Opinion 2 is of claude beta",
		"Recommendation: Make it a setting.", "Decision to take: Which number?", "Disputed points: 2", "It needs a default.",
		"reaction: disagree", "You asked for it because: A person asked for it.",
	} {
		if !strings.Contains(answer.Brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, answer.Brief)
		}
	}
	if strings.Contains(answer.Brief, "the first of two stages") {
		t.Error("the small model got the round")
	}
	e.finish(answer, done(map[string]any{"message": map[string]any{"body": "They disagree on the default."}}))
	if list := e.conversation(); list[0].Body != "They disagree on the default." {
		t.Errorf("conversation = %+v", list[0])
	}
	if got := e.message(m.Id).Actions[1]; got.Round == nil || *got.Round != gen.OpinionRoundStateDone {
		t.Errorf("action = %+v", got)
	}
	e.noTurn()
}

func TestAFailedRoundIsAnsweredToo(t *testing.T) {
	t.Parallel()
	e := newRoundEnv(t, "alone")
	_, start := e.decide("Discuss it.")
	e.finish(start, done(map[string]any{"actions": []any{e.backlog("Do X?"), roundAfter(0)}}))
	for _, s := range e.models(2) {
		e.finishRun(s.RunID, "not json")
	}
	if n := e.wakes(); n != 1 {
		t.Fatalf("%d events, want 1", n)
	}
	brief := e.turn().Brief
	for _, want := range []string{"State of the round: failed", "Fewer than 2 models answered", "left out (failed)"} {
		if !strings.Contains(brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, brief)
		}
	}
}

// The comment that carries the question is the other action a round can follow.
// An earlier action that did not reach its task starts no round.
func TestARoundFollowsOnlyAnActionThatReachedItsTask(t *testing.T) {
	t.Parallel()
	e := newRoundEnv(t, "alone")
	task := e.taskOfPriority(e.project.Id, "Pick a format", "normal")
	comment := map[string]any{"operation": "createComment", "task_id": task.Id, "reason": "The question.", "body": map[string]any{"body": "JSON or YAML?"}}
	m, start := e.decide("Ask the others.")
	e.finish(start, done(map[string]any{"actions": []any{comment, roundAfter(0)}}))
	if got := e.roundsOf(task.Id); len(got) != 1 || !got[0].ByOrchestrator {
		t.Fatalf("rounds = %+v", got)
	}
	if got := e.message(m.Id).Actions; got[1].State != gen.ActionDone {
		t.Fatalf("actions = %+v", got)
	}

	bad := e.create("No project")
	bad["body"] = map[string]any{"project_id": uuid.New(), "title": "No project"}
	both := roundAfter(0)
	both["task_id"] = task.Id
	onComment := e.create("Carries after")
	onComment["after"] = 0
	for name, c := range map[string]struct {
		actions []any
		want    string
	}{
		"a failed action":      {[]any{bad, roundAfter(0)}, "action 1 was not performed"},
		"itself":               {[]any{roundAfter(0)}, "no earlier action"},
		"a later action":       {[]any{roundAfter(1), e.backlog("Later")}, "no earlier action"},
		"a negative position":  {[]any{roundAfter(-1)}, "no earlier action"},
		"a position past all":  {[]any{roundAfter(99)}, "no earlier action"},
		"another kind":         {[]any{map[string]any{"operation": "retryTask", "task_id": task.Id, "reason": "r"}, roundAfter(0)}, "creates no task and no comment"},
		"a task_id beside it":  {[]any{comment, both}, "either task_id or after"},
		"after on another one": {[]any{comment, onComment}, "only a round of opinions takes after"},
	} {
		t.Run(name, func(t *testing.T) {
			e.t = t
			rounds := e.count("SELECT count(*) FROM opinion_rounds")
			m, start := e.decide("Again: " + name)
			e.finish(start, done(map[string]any{"actions": c.actions}))
			got := e.message(m.Id).Actions
			i := slices.IndexFunc(got, func(a gen.OrchestratorMessageAction) bool {
				return a.Detail != nil && strings.Contains(*a.Detail, c.want)
			})
			if i < 0 || got[i].State != gen.ActionFailed {
				t.Errorf("actions = %+v", got)
			}
			if n := e.count("SELECT count(*) FROM opinion_rounds"); n != rounds {
				t.Errorf("%d rounds started", n-rounds)
			}
		})
	}
}

func TestARoundAfterARefusedOrProposedActionIsNotStarted(t *testing.T) {
	t.Parallel()
	for authority, want := range map[string]string{"never": "action 1 was not performed", "ask": "action 1 waits for a person"} {
		t.Run(authority, func(t *testing.T) {
			t.Parallel()
			e := newRoundEnv(t, "alone")
			decode[gen.Orchestrator](t, e.do(http.MethodPatch, "/orchestrator", map[string]any{
				"authority": []map[string]any{{"key": "tasks", "mode": authority}},
			}), http.StatusOK)
			m, start := e.decide("Discuss it.")
			e.finish(start, done(map[string]any{"actions": []any{e.backlog("Do X?"), roundAfter(0)}}))
			got := e.message(m.Id).Actions
			if got[1].Detail == nil || !strings.Contains(*got[1].Detail, want) || e.count("SELECT count(*) FROM opinion_rounds") != 0 {
				t.Errorf("actions = %+v", got)
			}
			if authority != "ask" {
				return
			}
			// The accepted task wakes a turn that knows which one it is.
			entry := e.entries("?state=proposed")[0]
			decode[gen.OrchestratorLogEntry](t, e.decideEntry(entry.Id, "accept"), http.StatusOK)
			brief := e.turn().Brief
			if !strings.Contains(brief, "accepted the proposal of createTask. #") {
				t.Errorf("the brief does not name the task:\n%s", brief)
			}
		})
	}
}

func TestTheAuthorityDecidesARoundOfTheConversation(t *testing.T) {
	t.Parallel()
	ask := newRoundEnv(t, "ask")
	m, start := ask.decide("Discuss it.")
	ask.finish(start, done(map[string]any{"actions": []any{ask.backlog("Do X?"), roundAfter(0)}}))
	if got := ask.message(m.Id).Actions[1]; got.State != gen.ActionProposed || got.Round != nil {
		t.Fatalf("action = %+v", got)
	}
	entry := ask.entries("?state=proposed")[0]
	decode[gen.OrchestratorLogEntry](t, ask.decideEntry(entry.Id, "accept"), http.StatusOK)
	// Accepting wakes a turn, which has nothing to do.
	ask.quiet(ask.turn())
	ask.answer()
	if got := ask.message(m.Id).Actions[1]; got.Round == nil || *got.Round != gen.OpinionRoundStateDone {
		t.Errorf("action = %+v", got)
	}
	if brief := ask.turn().Brief; !strings.Contains(brief, "A round of opinions ended") || !strings.Contains(brief, "Recommendation: Do it.") {
		t.Errorf("the accepted round wakes no turn:\n%s", brief)
	}

	never := newRoundEnv(t, "never")
	m, start = never.decide("Discuss it.")
	never.finish(start, done(map[string]any{"actions": []any{never.backlog("Do X?"), roundAfter(0)}}))
	if got := never.message(m.Id).Actions[1]; got.State != gen.ActionRefused {
		t.Errorf("action = %+v", got)
	}
	if n := never.count("SELECT count(*) FROM opinion_rounds"); n != 0 {
		t.Errorf("%d rounds", n)
	}
}

func TestOnlyRoundsOfTheOrchestratorWakeATurn(t *testing.T) {
	t.Parallel()
	round := func(e *roundEnv) uuid.UUID {
		task := e.taskOfPriority(e.project.Id, "Pick a format", "normal")
		e.exec("UPDATE tasks SET state = 'backlog' WHERE id = $1", task.Id)
		return task.Id
	}
	t.Run("a person", func(t *testing.T) {
		t.Parallel()
		e := newRoundEnv(t, "alone")
		task := round(e)
		decode[gen.OpinionRound](t, e.do(http.MethodPost, "/tasks/"+task.String()+"/opinions", models("alpha", "beta")), http.StatusCreated)
		e.answer()
		if n := e.wakes(); n != 0 {
			t.Errorf("%d events", n)
		}
		e.noTurn()
	})
	// An outside session gets the event, stored for it to read; off stores none.
	for mode, want := range map[string]int{"external": 1, "off": 0} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			e := newRoundEnv(t, "alone")
			task := round(e)
			e.mode("external")
			token := e.orchestratorToken()
			decode[gen.OpinionRound](t, e.asToken(token, http.MethodPost, "/tasks/"+task.String()+"/opinions", "why", models("alpha", "beta")), http.StatusCreated)
			e.mode(mode)
			e.answer()
			if n := e.wakes(); n != want {
				t.Errorf("%d events, want %d", n, want)
			}
		})
	}
	t.Run("taken back", func(t *testing.T) {
		t.Parallel()
		e := newRoundEnv(t, "alone")
		task := round(e)
		m, start := e.decide("Ask the others.")
		e.finish(start, done(map[string]any{"actions": []any{
			map[string]any{"operation": "requestTaskOpinions", "task_id": task, "reason": "r", "body": models("alpha", "beta")},
		}}))
		entry := e.message(m.Id).Actions[0].Entry
		e.models(2)
		decode[gen.OrchestratorLogEntry](t, e.decideEntry(entry.Id, "take-back"), http.StatusOK)
		if n := e.wakes(); n != 0 {
			t.Errorf("%d events besides the one of the take back", n)
		}
		if got := e.message(m.Id).Actions[0]; got.State != gen.ActionTakenBack || got.Round == nil || *got.Round != gen.OpinionRoundStateCanceled {
			t.Errorf("action = %+v", got)
		}
	})
}

// A turn reads the rounds. An ordinary run and a model of a round do not: a
// model must not read the others.
func TestOnlyATurnReadsTheRoundsWithARunToken(t *testing.T) {
	t.Parallel()
	e := newRoundEnv(t, "alone")
	task := e.taskOfPriority(e.project.Id, "A task", "normal")
	e.tick()
	decode[gen.OpinionRound](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/opinions", models("alpha", "beta")), http.StatusCreated)
	model := e.models(2)[0]
	e.say("Fix it")
	turn := e.turn()
	var run string
	for _, s := range e.hub.starts {
		if s.TaskID == task.Id {
			run = s.ReadToken
		}
	}
	read := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/tasks/"+task.Id.String()+"/opinions", nil)
		req.Host = host
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		e.tokens.ServeHTTP(rec, req)
		return rec
	}
	if rec := read(turn.ReadToken); rec.Code != http.StatusOK {
		t.Errorf("the turn: %d %s", rec.Code, rec.Body)
	}
	for _, token := range []string{run, model.ReadToken} {
		if token == "" {
			t.Fatal("the run has no token")
		}
		expectProblem(t, read(token), http.StatusForbidden, gen.Forbidden)
	}
}

func (e *roundEnv) decideEntry(id uuid.UUID, what string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.schedEnv.decide(id, what, nil)
}

// A session outside gets an ended round with its content, and the fit counts it:
// a second round that does not fit waits for the next turn.
func TestASessionOutsideGetsAnEndedRound(t *testing.T) {
	t.Parallel()
	e := newRoundEnv(t, "alone")
	e.mode("external")
	token := e.orchestratorToken()
	long := strings.Repeat("y", 1400)
	// Both summaries are full of long points, so one round nearly fills its limit.
	var points []string
	for i := range 20 {
		points = append(points, fmt.Sprintf(`{"id":"p%d","statement":"%s","positions":[{"number":1,"position":"%s"},{"number":2,"position":"No."}]}`, i+1, long[:300], long[:300]))
	}
	var tasks []uuid.UUID
	for _, title := range []string{"First question", "Second question"} {
		task := e.taskOfPriority(e.project.Id, title, "normal")
		e.exec("UPDATE tasks SET state = 'backlog' WHERE id = $1", task.Id)
		decode[gen.OpinionRound](t, e.asToken(token, http.MethodPost, "/tasks/"+task.Id.String()+"/opinions", "why", models("alpha", "beta")), http.StatusCreated)
		starts := e.models(2)
		e.finishRun(starts[0].RunID, opinionText("Yes."))
		e.finishRun(starts[1].RunID, opinionText("No."))
		e.finishRun(e.models(1)[0].RunID, `{"outcome":"summary","comment":"c","agreed":[],"disputed":[`+strings.Join(points, ",")+
			`],"recommendation":"RECOMMENDED `+long+`","decision":"`+long+`"}`)
		for _, s := range e.models(2) {
			e.finishRun(s.RunID, "not json")
		}
		tasks = append(tasks, task.Id)
	}
	if n := e.wakes(); n != 2 {
		t.Fatalf("%d events, want 2", n)
	}

	session := &sessionEnv{conversationEnv: e.conversationEnv, token: token}
	turn := session.take()
	if len(turn.Events) != 1 {
		t.Fatalf("events = %+v", turn.Events)
	}
	for _, want := range []string{"A round of opinions ended", "Recommendation: RECOMMENDED", "disputed points are missing", tasks[0].String(), "Models for opinions:", "tasks ask-models"} {
		if !strings.Contains(turn.Brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, turn.Brief)
		}
	}
	for _, not := range []string{tasks[1].String() + "/opinions", "requestTaskOpinions"} {
		if strings.Contains(turn.Brief, not) {
			t.Errorf("the brief holds %q", not)
		}
	}
	// The brief asked for on its own says the same.
	again := decode[gen.OrchestratorBrief](t, session.call(http.MethodGet, "/orchestrator/brief", nil), http.StatusOK)
	if !strings.Contains(again.Brief, "Recommendation: RECOMMENDED") {
		t.Errorf("the brief lacks the recommendation:\n%s", again.Brief)
	}
	// The second round comes with the next turn.
	session.end(turn.Id)
	if next := session.take(); len(next.Events) != 1 || !strings.Contains(next.Brief, tasks[1].String()) || !strings.Contains(next.Brief, "Recommendation: RECOMMENDED") {
		t.Errorf("next = %+v", next)
	}
}
