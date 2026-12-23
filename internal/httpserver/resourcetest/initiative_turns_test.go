// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// turnEnv is a server with a runner, a project and the conversation switched on.
type turnEnv struct {
	*schedEnv
	project gen.Project
	runner  uuid.UUID
}

func newTurnEnv(t *testing.T, on bool) *turnEnv {
	t.Helper()
	e := &turnEnv{schedEnv: newSchedEnv(t)}
	w := e.workflow("flow", "plan")
	e.project = e.schedEnv.project("shop", w.Id)
	e.runner = e.runnerOf("r1", "personal", 4, true)
	if on {
		e.setTurns(true, nil)
	}
	return e
}

// setTurns turns the conversation on or off and sets the choice that runs it.
func (e *turnEnv) setTurns(on bool, run any) gen.Settings {
	e.t.Helper()
	return decode[gen.Settings](e.t, e.do(http.MethodPut, "/settings", map[string]any{
		"suggestion_projects": map[string]any{"tool": nil, "prompt": nil, "skill": nil}, "independent_family": false,
		"initiative_turns": on, "initiative_run": run,
	}), http.StatusOK)
}

func (e *turnEnv) create(title string) gen.Initiative {
	e.t.Helper()
	return decode[gen.Initiative](e.t, e.do(http.MethodPost, "/initiatives", map[string]any{"title": title, "idea": "Let people pay by invoice."}), http.StatusCreated)
}

func (e *turnEnv) get(id uuid.UUID) gen.Initiative {
	e.t.Helper()
	return decode[gen.Initiative](e.t, e.do(http.MethodGet, "/initiatives/"+id.String(), nil), http.StatusOK)
}

func (e *turnEnv) post(id uuid.UUID, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(http.MethodPost, "/initiatives/"+id.String()+"/"+path, body)
}

// message sends a free message and returns the initiative.
func (e *turnEnv) message(id uuid.UUID, text string) gen.Initiative {
	e.t.Helper()
	return decode[gen.Initiative](e.t, e.post(id, "messages", map[string]any{"body": text}), http.StatusCreated)
}

// next runs a tick and returns the turn run that started, which must be the one.
func (e *turnEnv) next(id uuid.UUID) engine.RunStart {
	e.t.Helper()
	before := len(e.hub.starts)
	e.tick()
	e.hub.mu.Lock()
	defer e.hub.mu.Unlock()
	if len(e.hub.starts) != before+1 {
		e.t.Fatalf("%d runs started, want 1", len(e.hub.starts)-before)
	}
	start := e.hub.starts[len(e.hub.starts)-1]
	if start.InitiativeID != id || start.TaskID != uuid.Nil {
		e.t.Fatalf("the run is of initiative %s and task %s, want initiative %s", start.InitiativeID, start.TaskID, id)
	}
	return start
}

func (e *turnEnv) nothingStarts() {
	e.t.Helper()
	before := len(e.hub.starts)
	e.tick()
	if got := len(e.hub.starts); got != before {
		e.t.Fatalf("%d runs started, want none", got-before)
	}
}

func (e *turnEnv) questionsResult(state string) string {
	return fmt.Sprintf(`{"outcome":"questions","comment":"Two choices are open.","working_state":%q,
		"questions":[{"id":"q1","title":"Paging","body":"Which kind?","recommended":"cursor"}]}`, state)
}

func (e *turnEnv) conceptResult(state string) string {
	return fmt.Sprintf(`{"outcome":"concept","comment":"The concept.","working_state":%q,
		"concept":{"concept":"Invoices at checkout.","acceptance_criteria":["An invoice can be chosen."],
		"out_of_scope":[],"cost_frame":{"text":"Small."},"project_ids":[%q]}}`, state, e.project.Id)
}

func turnStates(i gen.Initiative) []string {
	var out []string
	for _, t := range i.Turns {
		out = append(out, t.Trigger+":"+t.State)
	}
	return out
}

func wantTurns(t *testing.T, i gen.Initiative, want ...string) {
	t.Helper()
	if got := turnStates(i); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("turns = %v, want %v", got, want)
	}
}

func TestTurnsConversationFromIdeaToConcept(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	i := e.create("Invoices")
	wantTurns(t, i, "created:pending")

	start := e.next(i.Id)
	if start.StepKey != "converse" || start.RepositoryURL != "" || start.Resume || start.ReadToken == "" || start.TimeoutSeconds < 1 {
		t.Errorf("start = %+v", start)
	}
	if !strings.HasPrefix(start.Brief, "# Rules\n\n") || !strings.Contains(start.Brief, "Invoices") || !strings.Contains(start.Brief, "Let people pay by invoice.") || !strings.Contains(start.Brief, e.project.Id.String()) {
		t.Errorf("the brief lacks the core or the lookup:\n%s", start.Brief)
	}
	got := e.get(i.Id)
	wantTurns(t, got, "created:running")
	if got.Turns[0].BriefBytes == nil || *got.Turns[0].BriefBytes != len(start.Brief) || got.Turns[0].RunId == nil || *got.Turns[0].RunId != start.RunID {
		t.Errorf("turn = %+v", got.Turns[0])
	}

	// The session names the initiative and no task.
	sessions := decode[gen.SessionList](t, e.do(http.MethodGet, "/sessions", nil), http.StatusOK)
	if len(sessions.Items) != 1 {
		t.Fatalf("sessions = %+v", sessions.Items)
	}
	s := sessions.Items[0]
	if s.TaskId != nil || s.TaskTitle != nil || s.InitiativeId == nil || *s.InitiativeId != i.Id || s.InitiativeNumber == nil || *s.InitiativeNumber != i.Number || s.StepKey != "converse" {
		t.Errorf("session = %+v", s)
	}

	// Round 1: questions with a recommendation, and the working state.
	e.finishRun(start.RunID, e.questionsResult("Aim: invoices.\nOpen: paging."))
	got = e.get(i.Id)
	wantTurns(t, got, "created:succeeded")
	if got.State != "asking" || len(got.Rounds) != 1 || len(got.Rounds[0].Questions) != 1 || got.Rounds[0].Questions[0].Recommended == nil ||
		got.WorkingState != "Aim: invoices.\nOpen: paging." || got.CreatedByUserId != e.user.ID {
		t.Fatalf("after the first turn = %+v", got)
	}
	if got.Turns[0].Comment == nil || *got.Turns[0].Comment != "Two choices are open." {
		t.Errorf("comment = %v", got.Turns[0].Comment)
	}
	if v := e.sessionAlive(i.Id); v {
		t.Error("the session of a finished turn is still alive")
	}
	e.nothingStarts()

	// The answer of the round starts the next turn.
	got = decode[gen.Initiative](t, e.post(i.Id, "answers", map[string]any{"round": 1, "answers": []map[string]any{{"question_id": "q1", "answer": "keyset paging"}}}), http.StatusOK)
	wantTurns(t, got, "answered:pending", "created:succeeded")
	start = e.next(i.Id)
	if !strings.Contains(start.Brief, "Aim: invoices.") || !strings.Contains(start.Brief, "keyset paging") || !strings.Contains(start.Brief, "round 1") {
		t.Errorf("the second brief lacks the state or the answer:\n%s", start.Brief)
	}
	e.finishRun(start.RunID, e.conceptResult("Aim: invoices.\nTaken: keyset paging."))
	got = e.get(i.Id)
	wantTurns(t, got, "answered:succeeded", "created:succeeded")
	if got.State != "concept_ready" || got.Concept == nil || got.Concept.Version != 1 || len(got.Rounds) != 2 || got.WorkingState != "Aim: invoices.\nTaken: keyset paging." {
		t.Fatalf("after the concept = %+v", got)
	}

	// A request for changes starts the third turn, which sees the change request and not the old answer.
	got = decode[gen.Initiative](t, e.post(i.Id, "request-changes", map[string]any{"version": 1, "comment": "Name the invoice number format."}), http.StatusOK)
	wantTurns(t, got, "changes_requested:pending", "answered:succeeded", "created:succeeded")
	start = e.next(i.Id)
	if !strings.Contains(start.Brief, "Name the invoice number format.") {
		t.Errorf("the third brief lacks the change request:\n%s", start.Brief)
	}
	if strings.Contains(start.Brief, "Answers to your questions") {
		t.Errorf("the third brief repeats the answers the second turn read:\n%s", start.Brief)
	}
	if !strings.Contains(start.Brief, "Acceptance criteria:") || !strings.Contains(start.Brief, "An invoice can be chosen.") {
		t.Errorf("the third brief lacks the short form of the concept:\n%s", start.Brief)
	}
	e.finishRun(start.RunID, e.questionsResult("Aim: invoices.\nOpen: number format."))
	if got = e.get(i.Id); got.State != "asking" || len(got.Rounds) != 3 {
		t.Fatalf("after the change request = state %s, %d rounds", got.State, len(got.Rounds))
	}
}

func (e *turnEnv) sessionAlive(id uuid.UUID) bool {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), `SELECT count(*) FROM sessions WHERE initiative_id = $1 AND NOT ended`, id).Scan(&n); err != nil {
		e.t.Fatalf("count sessions: %v", err)
	}
	return n > 0
}

// stepClockBack leaves what the conversation has stored so far one hour in the
// future, as a step of the database clock does: the times and the uuidv7 ids.
func (e *turnEnv) stepClockBack(id uuid.UUID) {
	e.t.Helper()
	e.exec(`UPDATE initiative_turns SET id = uuidv7(interval '1 hour'),
	        created_at = created_at + interval '1 hour', input_until = input_until + interval '1 hour' WHERE initiative_id = $1`, id)
	e.exec(`UPDATE initiative_messages SET id = uuidv7(interval '1 hour'), created_at = created_at + interval '1 hour' WHERE initiative_id = $1`, id)
}

func messageBodies(i gen.Initiative) []string {
	var out []string
	for _, m := range i.Messages {
		out = append(out, m.Body)
	}
	return out
}

func TestTurnsInputReachesTheBriefWhenTheClockStepsBack(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	i := e.create("Invoices")
	e.message(i.Id, "First thought.")
	start := e.next(i.Id)
	e.finishRun(start.RunID, e.questionsResult("Aim."))
	e.stepClockBack(i.Id)

	decode[gen.Initiative](t, e.post(i.Id, "answers", map[string]any{"round": 1, "answers": []map[string]any{{"question_id": "q1", "answer": "keyset paging"}}}), http.StatusOK)
	e.message(i.Id, "Second thought.")
	start = e.next(i.Id)
	if !strings.Contains(start.Brief, "keyset paging") || !strings.Contains(start.Brief, "Second thought.") {
		t.Errorf("the second brief lacks the answer or the message:\n%s", start.Brief)
	}
	if strings.Contains(start.Brief, "First thought.") {
		t.Errorf("the second brief repeats the read message:\n%s", start.Brief)
	}
	e.finishRun(start.RunID, e.conceptResult("Taken: keyset paging."))

	decode[gen.Initiative](t, e.post(i.Id, "request-changes", map[string]any{"version": 1, "comment": "Name the invoice number format."}), http.StatusOK)
	start = e.next(i.Id)
	if !strings.Contains(start.Brief, "Name the invoice number format.") {
		t.Errorf("the third brief lacks the change request:\n%s", start.Brief)
	}
	if strings.Contains(start.Brief, "Second thought.") {
		t.Errorf("the third brief repeats the read message:\n%s", start.Brief)
	}

	if err := e.svc.Reports().RunFinished(t.Context(), start.RunID, engine.RunFinished{Stopped: true}); err != nil {
		t.Fatalf("RunFinished: %v", err)
	}
	got := e.get(i.Id)
	if bodies := strings.Join(messageBodies(got), " "); bodies != "First thought. Second thought." {
		t.Errorf("messages = %q, want the oldest first", bodies)
	}
	wantTurns(t, got, "changes_requested:failed", "answered:succeeded", "created:succeeded")
	got = decode[gen.Initiative](t, e.post(i.Id, "retry-turn", nil), http.StatusOK)
	wantTurns(t, got, "retry:pending", "changes_requested:failed", "answered:succeeded", "created:succeeded")
}

// Input a person sent before the upgrade and no turn has read has no place in
// the write order. It goes by its time and still reaches the next brief.
func TestTurnsInputFromBeforeTheUpgradeReachesTheBrief(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	i := e.create("Invoices")
	e.message(i.Id, "Read thought.")
	start := e.next(i.Id)
	e.finishRun(start.RunID, e.questionsResult("Aim."))
	decode[gen.Initiative](t, e.post(i.Id, "answers", map[string]any{"round": 1, "answers": []map[string]any{{"question_id": "q1", "answer": "keyset paging"}}}), http.StatusOK)
	e.message(i.Id, "Unread thought.")

	e.exec(`UPDATE initiative_turns SET write_order = 0, input_order = 0 WHERE initiative_id = $1`, i.Id)
	e.exec(`UPDATE initiative_rounds SET input_order = 0 WHERE initiative_id = $1`, i.Id)
	e.exec(`UPDATE initiative_messages SET write_order = 0 WHERE initiative_id = $1`, i.Id)
	e.exec(`UPDATE initiative_messages SET created_at = now() - interval '2 hours' WHERE initiative_id = $1 AND body = 'Read thought.'`, i.Id)
	e.exec(`UPDATE initiative_turns SET input_until = now() - interval '1 hour' WHERE initiative_id = $1 AND state = 'succeeded'`, i.Id)

	start = e.next(i.Id)
	if !strings.Contains(start.Brief, "keyset paging") || !strings.Contains(start.Brief, "Unread thought.") {
		t.Errorf("the brief lacks the answer or the message from before the upgrade:\n%s", start.Brief)
	}
	if strings.Contains(start.Brief, "Read thought.") {
		t.Errorf("the brief repeats the read message:\n%s", start.Brief)
	}
}

func TestTurnsAreOffWithoutAProfile(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, false)
	i := e.create("Invoices")
	e.message(i.Id, "Hello.")
	e.nothingStarts()
	got := e.get(i.Id)
	if len(got.Turns) != 0 || len(got.Messages) != 1 || got.Messages[0].Body != "Hello." {
		t.Errorf("turns = %v, messages = %+v", turnStates(got), got.Messages)
	}
	expectProblem(t, e.post(i.Id, "retry-turn", nil), http.StatusConflict, gen.Conflict)

	// The manual flow of the client of an agent still works.
	got = decode[gen.Initiative](t, e.post(i.Id, "rounds", oneQuestion), http.StatusOK)
	if got.State != "asking" || len(got.Turns) != 0 {
		t.Errorf("manual round = %+v", got)
	}
}

func TestTurnsSettingValidatesTheChoice(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, false)
	e.do(http.MethodPost, "/provider-accounts", map[string]any{"name": "claude-a", "family": "anthropic", "billing": "subscription", "reserve_percent": 20, "public_projects": true})
	body := func(turns any, run any) map[string]any {
		m := map[string]any{"suggestion_projects": map[string]any{"tool": nil, "prompt": nil, "skill": nil}, "independent_family": false}
		if turns != nil {
			m["initiative_turns"] = turns
		}
		if run != nil {
			m["initiative_run"] = run
		}
		return m
	}
	p := expectProblem(t, e.do(http.MethodPut, "/settings", body(true, map[string]any{"provider": "claude", "account": "missing"})), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "initiative_run.account", gen.UnknownProviderAccount)
	p = expectProblem(t, e.do(http.MethodPut, "/settings", body(true, map[string]any{"provider": "codex", "account": "claude-a"})), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "initiative_run.account", gen.ProviderAccountMismatch)

	run := map[string]any{"provider": "claude", "account": "claude-a", "model": "opus"}
	if s := e.setTurns(true, run); s.InitiativeTurns == nil || !*s.InitiativeTurns || choiceOf(t, s.InitiativeRun) == nil || *choiceOf(t, s.InitiativeRun).Model != "opus" {
		t.Errorf("settings = %+v", s)
	}
	// A body without the switch and the choices keeps all of them.
	if s := decode[gen.Settings](t, e.do(http.MethodPut, "/settings", body(nil, nil)), http.StatusOK); s.InitiativeTurns == nil || !*s.InitiativeTurns || choiceOf(t, s.InitiativeRun) == nil {
		t.Errorf("settings = %+v, want the turns on and the choice kept", s)
	}
	// An explicit null clears the choice.
	cleared := body(nil, nil)
	cleared["initiative_run"] = nil
	if s := decode[gen.Settings](t, e.do(http.MethodPut, "/settings", cleared), http.StatusOK); choiceOf(t, s.InitiativeRun) != nil {
		t.Errorf("settings = %+v, want no choice", s)
	}
	if s := decode[gen.Settings](t, e.do(http.MethodPut, "/settings", body(false, nil)), http.StatusOK); s.InitiativeTurns == nil || *s.InitiativeTurns {
		t.Errorf("settings = %+v, want the turns off", s)
	}
	if s := decode[gen.Settings](t, e.do(http.MethodGet, "/settings", nil), http.StatusOK); s.InitiativeTurns == nil || *s.InitiativeTurns {
		t.Errorf("settings = %+v", s)
	}
}

func TestTurnsAnInvalidResultFailsTheTurnAndChangesNothing(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	i := e.create("Invoices")
	start := e.next(i.Id)
	e.finishRun(start.RunID, `{"outcome":"questions","comment":"No state.","questions":[{"id":"q1","title":"T","body":"B"}]}`)
	got := e.get(i.Id)
	wantTurns(t, got, "created:failed")
	if got.Turns[0].FailureDetail == nil || !strings.Contains(*got.Turns[0].FailureDetail, "working_state") {
		t.Errorf("failure detail = %v", got.Turns[0].FailureDetail)
	}
	if len(got.Rounds) != 0 || got.WorkingState != "" || got.State != "asking" || e.sessionAlive(i.Id) {
		t.Errorf("the initiative changed: %+v", got)
	}
	var state string
	if err := e.pool.QueryRow(t.Context(), "SELECT failure FROM runs WHERE id = $1", start.RunID).Scan(&state); err != nil || state != "invalid_result" {
		t.Errorf("run failure = %q, %v", state, err)
	}
	// A concept of an unknown project is refused by the initiative, also without a change.
	e2 := e.create("Second")
	start = e.next(e2.Id)
	e.finishRun(start.RunID, strings.ReplaceAll(e.conceptResult("S"), e.project.Id.String(), uuid.NewString()))
	got = e.get(e2.Id)
	wantTurns(t, got, "created:failed")
	if len(got.Rounds) != 0 || got.State != "asking" || got.Turns[0].FailureDetail == nil || !strings.Contains(*got.Turns[0].FailureDetail, "unknown_project") {
		t.Errorf("after the refused concept = %+v, detail %v", got, got.Turns[0].FailureDetail)
	}
}

func TestTurnsABlockedResultFailsTheTurnWithTheReason(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	i := e.create("Invoices")
	start := e.next(i.Id)
	e.finishRun(start.RunID, `{"outcome":"blocked","comment":"I cannot read the repository."}`)
	got := e.get(i.Id)
	wantTurns(t, got, "created:failed")
	if got.Turns[0].FailureDetail == nil || !strings.Contains(*got.Turns[0].FailureDetail, "I cannot read the repository.") {
		t.Errorf("detail = %v", got.Turns[0].FailureDetail)
	}
}

func TestTurnsAfterACancelFailWithoutChangingTheInitiative(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)

	// A turn that waits when the initiative is canceled does not run.
	a := e.create("Waiting")
	decode[gen.Initiative](t, e.post(a.Id, "cancel", nil), http.StatusOK)
	e.nothingStarts()
	got := e.get(a.Id)
	wantTurns(t, got, "created:failed")
	if got.State != "canceled" || got.Turns[0].FailureDetail == nil || !strings.Contains(*got.Turns[0].FailureDetail, "canceled") {
		t.Errorf("waiting = %+v", got)
	}

	// A turn that runs when the initiative is canceled saves nothing.
	b := e.create("Running")
	start := e.next(b.Id)
	decode[gen.Initiative](t, e.post(b.Id, "cancel", nil), http.StatusOK)
	e.finishRun(start.RunID, e.questionsResult("changed"))
	got = e.get(b.Id)
	wantTurns(t, got, "created:failed")
	if got.State != "canceled" || len(got.Rounds) != 0 || got.WorkingState != "" {
		t.Errorf("running = %+v", got)
	}
	if got.Turns[0].FailureDetail == nil || !strings.Contains(*got.Turns[0].FailureDetail, "invalid_state") && !strings.Contains(*got.Turns[0].FailureDetail, "canceled") {
		t.Errorf("detail = %v", got.Turns[0].FailureDetail)
	}
	// A canceled initiative takes no message and no retry.
	expectProblem(t, e.post(b.Id, "messages", map[string]any{"body": "Hi."}), http.StatusConflict, gen.InvalidState)
	expectProblem(t, e.post(b.Id, "retry-turn", nil), http.StatusConflict, gen.InvalidState)
}

func TestTurnsAFailedRunRepeatsOnceThenFailsAndRetryWorks(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	i := e.create("Invoices")
	one := 1
	fail := func(run uuid.UUID) {
		e.t.Helper()
		if err := e.svc.Reports().RunFinished(t.Context(), run, engine.RunFinished{ExitCode: &one}); err != nil {
			t.Fatalf("RunFinished: %v", err)
		}
	}

	first := e.next(i.Id)
	fail(first.RunID)
	wantTurns(t, e.get(i.Id), "created:pending")

	// The repeat is attempt 2 of the same session, still without a resume.
	second := e.next(i.Id)
	if second.SessionID != first.SessionID || second.Resume || second.RunID == first.RunID {
		t.Errorf("repeat = %+v after %+v", second, first)
	}
	var attempt int
	if err := e.pool.QueryRow(t.Context(), "SELECT attempt FROM runs WHERE id = $1", second.RunID).Scan(&attempt); err != nil || attempt != 2 {
		t.Errorf("attempt = %d, %v", attempt, err)
	}
	fail(second.RunID)
	got := e.get(i.Id)
	wantTurns(t, got, "created:failed")
	if got.Turns[0].FailureDetail == nil || !strings.Contains(*got.Turns[0].FailureDetail, "exit code 1") || e.sessionAlive(i.Id) {
		t.Errorf("failed turn = %+v", got.Turns[0])
	}
	e.nothingStarts()

	// The person repeats it.
	got = decode[gen.Initiative](t, e.post(i.Id, "retry-turn", nil), http.StatusOK)
	wantTurns(t, got, "retry:pending", "created:failed")
	expectProblem(t, e.post(i.Id, "retry-turn", nil), http.StatusConflict, gen.Conflict)
	third := e.next(i.Id)
	if third.SessionID == first.SessionID {
		t.Error("a retry reused a session that ended")
	}
	e.finishRun(third.RunID, e.questionsResult("Aim."))
	wantTurns(t, e.get(i.Id), "retry:succeeded", "created:failed")
	expectProblem(t, e.post(i.Id, "retry-turn", nil), http.StatusConflict, gen.Conflict)
}

func TestTurnsTwoQuickMessagesMakeOneFollowUpTurn(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	i := e.create("Invoices")
	start := e.next(i.Id)

	// Two messages while the first turn runs: one pending turn.
	e.message(i.Id, "First thought.")
	got := e.message(i.Id, "Second thought.")
	wantTurns(t, got, "message:pending", "created:running")
	e.nothingStarts() // The initiative has a running turn: the next one waits.

	e.finishRun(start.RunID, e.questionsResult("Aim."))
	next := e.next(i.Id)
	if !strings.Contains(next.Brief, "First thought.") || !strings.Contains(next.Brief, "Second thought.") || !strings.Contains(next.Brief, "tester") {
		t.Errorf("the follow-up brief:\n%s", next.Brief)
	}
	e.finishRun(next.RunID, e.questionsResult("Aim 2."))
	wantTurns(t, e.get(i.Id), "message:succeeded", "created:succeeded")

	// A later message does not bring the earlier ones back.
	e.message(i.Id, "Third thought.")
	last := e.next(i.Id)
	if strings.Contains(last.Brief, "First thought.") || !strings.Contains(last.Brief, "Third thought.") {
		t.Errorf("the third brief repeats an old message:\n%s", last.Brief)
	}
}

func TestTurnsAnswerStartsATurnOnlyWhenTheRoundIsAnswered(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	i := e.create("Invoices")
	start := e.next(i.Id)
	e.finishRun(start.RunID, e.questionsResult("Aim."))
	// An answer that leaves the question open is refused and starts nothing.
	expectProblem(t, e.post(i.Id, "answers", map[string]any{"round": 1, "answers": []map[string]any{}}), http.StatusBadRequest, gen.ValidationFailed)
	wantTurns(t, e.get(i.Id), "created:succeeded")
	// "Decide yourself" for everything is a complete answer.
	got := decode[gen.Initiative](t, e.post(i.Id, "answers", map[string]any{"round": 1, "answers": []map[string]any{}, "decide_all_open": true}), http.StatusOK)
	wantTurns(t, got, "answered:pending", "created:succeeded")
	next := e.next(i.Id)
	if !strings.Contains(next.Brief, "decide yourself") {
		t.Errorf("the brief does not say the person left it to the agent:\n%s", next.Brief)
	}
}

func TestTurnsAStartThatCannotBeSentWaitsAgain(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	i := e.create("Invoices")
	e.hub.failStart = errors.New("the connection broke")
	e.tick()
	wantTurns(t, e.get(i.Id), "created:pending")
	if e.sessionAlive(i.Id) {
		t.Error("a session of a run that never started is alive")
	}
	e.hub.failStart = nil
	start := e.next(i.Id)
	var attempts int
	if err := e.pool.QueryRow(t.Context(), `SELECT attempts FROM initiative_turns WHERE initiative_id = $1`, i.Id).Scan(&attempts); err != nil || attempts != 1 {
		t.Errorf("attempts = %d, %v: a start that was not sent counts no attempt", attempts, err)
	}
	e.finishRun(start.RunID, e.questionsResult("Aim."))
}

func TestTurnsALostRunnerFailsTheTurn(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	i := e.create("Invoices")
	start := e.next(i.Id)
	if err := e.svc.LoseRun(t.Context(), start.RunID, "The runner was away for too long.", engine.LossRunnerAway); err != nil {
		t.Fatalf("LoseRun: %v", err)
	}
	got := e.get(i.Id)
	wantTurns(t, got, "created:failed")
	if got.Turns[0].FailureDetail == nil || !strings.Contains(*got.Turns[0].FailureDetail, "away") {
		t.Errorf("detail = %v", got.Turns[0].FailureDetail)
	}
	// A run that does not finish again after it was lost changes nothing.
	e.finishRun(start.RunID, e.questionsResult("late"))
	if got = e.get(i.Id); len(got.Rounds) != 0 {
		t.Errorf("a late result was saved: %+v", got)
	}
}

func TestTurnsAStoppedRunFailsTheTurn(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	i := e.create("Invoices")
	start := e.next(i.Id)
	if err := e.svc.Reports().RunFinished(t.Context(), start.RunID, engine.RunFinished{Stopped: true}); err != nil {
		t.Fatalf("RunFinished: %v", err)
	}
	wantTurns(t, e.get(i.Id), "created:failed")
}

func TestTurnsTheInputStaysTheSameSizeAsTheConversationGrows(t *testing.T) {
	t.Parallel()
	size := func(rounds int) int {
		e := newTurnEnv(t, true)
		i := e.create("Invoices")
		start := e.next(i.Id)
		e.finishRun(start.RunID, e.questionsResult("Aim: invoices."))
		// A long history, read by earlier turns: rounds, answers and 200 messages.
		e.exec(`INSERT INTO initiative_rounds (initiative_id, number, answered_at, answered_by_user_id)
		        SELECT $1, g + 1, now() - interval '2 hours', $2 FROM generate_series(1, $3::int) g`, i.Id, e.user.ID, rounds-1)
		e.exec(`INSERT INTO initiative_questions (round_id, question_id, position, title, body, answer)
		        SELECT r.id, 'q1', 0, 'Old question', repeat('b', 3000), repeat('a', 3000)
		        FROM initiative_rounds r WHERE r.initiative_id = $1 AND r.number > 1`, i.Id)
		e.exec(`INSERT INTO initiative_messages (initiative_id, body, created_by_user_id, created_at)
		        SELECT $1, 'old message ' || g || repeat('x', 3000), $2, now() - interval '3 hours' FROM generate_series(1, 200) g`, i.Id, e.user.ID)
		// The turn has read the history.
		e.exec(`UPDATE initiative_turns SET input_order = nextval('write_order') WHERE initiative_id = $1`, i.Id)
		e.message(i.Id, "The same newest input.")
		next := e.next(i.Id)
		if strings.Contains(next.Brief, "old message") || strings.Contains(next.Brief, "Old question") {
			t.Errorf("the brief of %d rounds holds old input", rounds)
		}
		if len(next.Brief) > brief.MaxTurnBytes {
			t.Errorf("the brief of %d rounds has %d bytes", rounds, len(next.Brief))
		}
		return len(next.Brief)
	}
	one, ten, fifty := size(1), size(10), size(50)
	if ten != fifty || ten != one {
		t.Errorf("brief bytes with 1, 10 and 50 rounds = %d, %d, %d: they must be equal", one, ten, fifty)
	}
}

func TestTurnsNoSessionOfATaskChanges(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	// A task and a turn side by side use the slots of the same runner.
	task := e.taskOfPriority(e.project.Id, "A task", "normal")
	i := e.create("Invoices")
	e.tick()
	e.hub.mu.Lock()
	var taskRuns, turnRuns int
	for _, s := range e.hub.starts {
		if s.TaskID == task.Id {
			taskRuns++
		}
		if s.InitiativeID == i.Id {
			turnRuns++
		}
	}
	e.hub.mu.Unlock()
	if taskRuns != 1 || turnRuns != 1 {
		t.Errorf("runs of the task = %d, of the turn = %d", taskRuns, turnRuns)
	}
	list := decode[gen.SessionList](t, e.do(http.MethodGet, "/sessions", nil), http.StatusOK)
	if len(list.Items) != 2 {
		t.Fatalf("sessions = %d", len(list.Items))
	}
}

func TestTurnsARunTheRunnerRefusedWaitsAgainWithoutAFailure(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	i := e.create("Invoices")
	e.tickOnly()
	e.hub.mu.Lock()
	start := e.hub.starts[len(e.hub.starts)-1]
	e.hub.mu.Unlock()
	if !e.refuse(e.runner, start.RunID, "the plugin is not loaded") {
		t.Fatal("the refusal was not accepted")
	}
	got := e.get(i.Id)
	wantTurns(t, got, "created:pending")
	if e.sessionAlive(i.Id) {
		t.Error("the session of a refused run is alive")
	}
	var attempts int
	if err := e.pool.QueryRow(t.Context(), `SELECT attempts FROM initiative_turns WHERE initiative_id = $1`, i.Id).Scan(&attempts); err != nil || attempts != 0 {
		t.Errorf("attempts = %d, %v: a refusal is no attempt", attempts, err)
	}
	// The runner gets no run during the hold-off, then the turn starts again.
	e.nothingStarts()
	e.clock.Advance(engine.RefusalHoldOff + time.Minute)
	e.exec("UPDATE runners SET last_seen_at = $1", e.clock.Now())
	e.next(i.Id)
}

// A message while a turn runs makes a pending turn. When the run of the running
// turn then ends without a result, the pending turn is the repeat: there is one
// pending turn at most.
func TestTurnsAPendingTurnTakesTheRepeatOfARunThatEndedWithoutAResult(t *testing.T) {
	t.Parallel()
	one := 1
	tests := []struct {
		name string
		end  func(e *turnEnv, start engine.RunStart)
		// attempts is what the pending turn holds after the end.
		attempts int
		// starting leaves the run before its started frame, as a refusal needs.
		starting bool
	}{
		{"a failed run", func(e *turnEnv, s engine.RunStart) {
			if err := e.svc.Reports().RunFinished(e.t.Context(), s.RunID, engine.RunFinished{ExitCode: &one}); err != nil {
				e.t.Fatalf("RunFinished: %v", err)
			}
		}, 1, false},
		{"a usage limit", func(e *turnEnv, s engine.RunStart) {
			until := e.clock.Now().Add(time.Hour)
			if err := e.svc.Reports().RunFinished(e.t.Context(), s.RunID, engine.RunFinished{UsageLimit: true, UsageLimitUntil: &until}); err != nil {
				e.t.Fatalf("RunFinished: %v", err)
			}
		}, 0, false},
		{"a refused run", func(e *turnEnv, s engine.RunStart) {
			if !e.refuse(e.runner, s.RunID, "not loaded") {
				e.t.Fatal("the refusal was not accepted")
			}
		}, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTurnEnv(t, true)
			i := e.create("Invoices")
			var first engine.RunStart
			if tt.starting {
				e.tickOnly()
				e.hub.mu.Lock()
				first = e.hub.starts[len(e.hub.starts)-1]
				e.hub.mu.Unlock()
			} else {
				first = e.next(i.Id)
			}
			e.message(i.Id, "A thought.")
			wantTurns(t, e.get(i.Id), "message:pending", "created:running")
			tt.end(e, first)
			wantTurns(t, e.get(i.Id), "message:pending")
			var attempts int
			if err := e.pool.QueryRow(t.Context(), `SELECT attempts FROM initiative_turns WHERE initiative_id = $1`, i.Id).Scan(&attempts); err != nil || attempts != tt.attempts {
				t.Errorf("attempts = %d, %v, want %d", attempts, err, tt.attempts)
			}
		})
	}
}

func TestTurnsAPendingTurnTakesTheRepeatWhenTheStartCannotBeSent(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	i := e.create("Invoices")
	e.hub.failStart = errors.New("the connection broke")
	// The message comes in after the turn started and before the frame failed: the hub fails inside the start.
	e.hub.onStart = func() { e.message(i.Id, "A thought.") }
	e.tick()
	wantTurns(t, e.get(i.Id), "message:pending")
}

func TestTurnsWaitForAnEligibleAccount(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		block func(e *turnEnv)
		allow func(e *turnEnv)
	}{
		{"a paused account", func(e *turnEnv) {
			e.exec("INSERT INTO limit_pauses (account, agent_type, paused_until) VALUES ('personal', 'claude', $1)", e.clock.Now().Add(time.Hour))
		}, func(e *turnEnv) { e.clock.Advance(2 * time.Hour) }},
		{"an account with unknown billing", func(e *turnEnv) {
			e.exec("UPDATE provider_accounts SET billing = 'unknown' WHERE name = 'personal'")
		}, func(e *turnEnv) {
			e.exec("UPDATE provider_accounts SET billing = 'subscription' WHERE name = 'personal'")
		}},
		{"an api account without a budget", func(e *turnEnv) {
			e.exec("UPDATE provider_accounts SET billing = 'api' WHERE name = 'personal'")
		}, func(e *turnEnv) {
			e.exec("UPDATE provider_accounts SET billing = 'subscription' WHERE name = 'personal'")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTurnEnv(t, true)
			tt.block(e)
			i := e.create("Invoices")
			e.message(i.Id, "Let us start.")
			e.nothingStarts()
			tt.allow(e)
			start := e.next(i.Id)

			var account, family *string
			if err := e.pool.QueryRow(t.Context(), "SELECT account, family FROM runs WHERE id = $1", start.RunID).Scan(&account, &family); err != nil {
				t.Fatal(err)
			}
			if account == nil || *account != "personal" || family == nil || *family == "" {
				t.Errorf("the run has account %v and family %v, want the account of the runner and its family", account, family)
			}
		})
	}
}

func TestTurnsDoNotReachAnAccountWithoutPublicProjectsWhileAProjectIsPublic(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	e.exec("UPDATE projects SET private = false WHERE id = $1", e.project.Id)
	e.exec("UPDATE provider_accounts SET public_projects = false WHERE name = 'personal'")
	i := e.create("Invoices")
	e.message(i.Id, "Let us start.")
	e.nothingStarts()

	// An account that may read public projects takes the turn.
	e.exec("UPDATE provider_accounts SET public_projects = true WHERE name = 'personal'")
	e.next(i.Id)
}

func TestTurnsStartOnceTheProjectIsPrivate(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	e.exec("UPDATE projects SET private = false WHERE id = $1", e.project.Id)
	e.exec("UPDATE provider_accounts SET public_projects = false WHERE name = 'personal'")
	i := e.create("Invoices")
	e.message(i.Id, "Let us start.")
	e.nothingStarts()
	e.exec("UPDATE projects SET private = true WHERE id = $1", e.project.Id)
	e.next(i.Id)
}

// choiceOf reads a choice of the settings: nil for null.
func choiceOf(t *testing.T, raw json.RawMessage) *gen.RunChoice {
	t.Helper()
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var c gen.RunChoice
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("read the choice %s: %v", raw, err)
	}
	return &c
}
