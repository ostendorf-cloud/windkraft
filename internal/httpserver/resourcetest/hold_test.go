// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// holdEnv is a server with a project whose tasks a test puts into the lists
// directly.
type holdEnv struct {
	*schedEnv
	project gen.Project
}

func newHoldEnv(t *testing.T) *holdEnv {
	t.Helper()
	e := newSchedEnv(t)
	w := e.workflow("own", "build")
	return &holdEnv{schedEnv: e, project: e.project("shop", w.Id)}
}

// waiting is a task that needs attention and waits with the given actor.
func (e *holdEnv) waiting(audience gen.AttentionAudience) uuid.UUID {
	e.t.Helper()
	id := e.task(e.project.Id, "needs_attention", "build")
	e.exec("UPDATE tasks SET attention_audience = $2, attention_at = $3 WHERE id = $1", id, audience, e.clock.Now())
	return id
}

func (e *holdEnv) hold(task uuid.UUID, reason string, until *uuid.UUID) gen.Task {
	e.t.Helper()
	return decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks/"+task.String()+"/hold", holdBody(reason, until)), http.StatusOK)
}

func holdBody(reason string, until *uuid.UUID) map[string]any {
	body := map[string]any{"reason": reason}
	if until != nil {
		body["until_task_id"] = *until
	}
	return body
}

// holdEndedBy is why the last hold of a task ended, empty while it is open.
func (e *holdEnv) holdEndedBy(task uuid.UUID) string {
	e.t.Helper()
	var reason string
	err := e.pool.QueryRow(e.t.Context(),
		"SELECT COALESCE(end_reason, '') FROM task_holds WHERE task_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1", task).Scan(&reason)
	if err != nil {
		e.t.Fatalf("read the hold: %v", err)
	}
	return reason
}

func TestAHoldStopsNothingAndSaysWhoWaitsForWhat(t *testing.T) {
	t.Parallel()
	e := newHoldEnv(t)
	task := e.waiting(gen.AttentionAudiencePerson)
	other := e.waiting(gen.AttentionAudiencePerson)

	held := e.hold(task, "  Waits for the other one. ", &other)
	if held.Hold == nil || held.Hold.Reason != "Waits for the other one." || held.Hold.HeldBy.ByOrchestrator ||
		held.Hold.HeldBy.User == nil || held.Hold.UntilTask == nil || held.Hold.UntilTask.Id != other {
		t.Fatalf("hold = %+v", held.Hold)
	}
	if held.State != gen.TaskStateNeedsAttention || !slices.Contains(held.Actions, gen.EndHold) || slices.Contains(held.Actions, gen.Hold) {
		t.Errorf("state %s, actions %v", held.State, held.Actions)
	}
	inbox := decode[gen.InboxList](t, e.do(http.MethodGet, "/inbox?attention=person", nil), http.StatusOK)
	found := false
	for _, i := range inbox.Items {
		if i.Task != nil && i.Task.Id == task {
			found = i.Task.Hold != nil && i.Task.Hold.Reason == "Waits for the other one."
		}
	}
	if !found {
		t.Errorf("the list does not say that the item is held: %+v", inbox.Items)
	}

	ended := decode[gen.Task](t, e.do(http.MethodDelete, "/tasks/"+task.String()+"/hold", nil), http.StatusOK)
	if ended.Hold != nil || e.holdEndedBy(task) != "ended" {
		t.Errorf("hold = %+v, ended by %q", ended.Hold, e.holdEndedBy(task))
	}
	expectProblem(t, e.do(http.MethodDelete, "/tasks/"+task.String()+"/hold", nil), http.StatusConflict, gen.InvalidState)
}

func TestAHoldThatIsRefused(t *testing.T) {
	t.Parallel()
	e := newHoldEnv(t)
	task := e.waiting(gen.AttentionAudiencePerson)
	done := e.task(e.project.Id, "done", "")
	canceled := e.task(e.project.Id, "canceled", "")
	active := e.task(e.project.Id, "active", "build")
	held := e.waiting(gen.AttentionAudiencePerson)
	e.hold(held, "Once.", nil)

	for _, c := range []struct {
		name   string
		task   uuid.UUID
		body   map[string]any
		status int
		code   gen.ErrorCode
	}{
		{"no reason", task, holdBody("   ", nil), http.StatusBadRequest, gen.ValidationFailed},
		{"reason too long", task, holdBody(strings.Repeat("ü", 501), nil), http.StatusBadRequest, gen.ValidationFailed},
		{"not waiting", active, holdBody("x", nil), http.StatusConflict, gen.InvalidState},
		{"held already", held, holdBody("Twice.", nil), http.StatusConflict, gen.Conflict},
		{"waits for itself", task, holdBody("x", &task), http.StatusBadRequest, gen.ValidationFailed},
		{"waits for a done task", task, holdBody("x", &done), http.StatusBadRequest, gen.ValidationFailed},
		{"waits for a canceled task", task, holdBody("x", &canceled), http.StatusBadRequest, gen.ValidationFailed},
		{"waits for no task", task, holdBody("x", new(uuid.New())), http.StatusBadRequest, gen.ValidationFailed},
		{"no task", uuid.New(), holdBody("x", nil), http.StatusNotFound, gen.NotFound},
	} {
		t.Run(c.name, func(t *testing.T) {
			expectProblem(t, e.do(http.MethodPost, "/tasks/"+c.task.String()+"/hold", c.body), c.status, c.code)
		})
	}
	e.hold(task, strings.Repeat("ü", 500), nil)
}

func TestWhatEndsAHold(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		end  func(e *holdEnv, task, awaited uuid.UUID)
		want string
	}{
		{"the awaited task is done", func(e *holdEnv, _, awaited uuid.UUID) {
			e.exec("UPDATE tasks SET state = 'done', step_key = NULL, attention_reason = NULL WHERE id = $1", awaited)
			e.tick()
		}, "task_done"},
		{"the awaited task is canceled", func(e *holdEnv, _, awaited uuid.UUID) {
			decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks/"+awaited.String()+"/cancel", nil), http.StatusOK)
			e.tick()
		}, "task_canceled"},
		{"the item is canceled", func(e *holdEnv, task, _ uuid.UUID) {
			decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks/"+task.String()+"/cancel", nil), http.StatusOK)
		}, "item_ended"},
		{"the item is set aside", func(e *holdEnv, task, _ uuid.UUID) {
			decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks/"+task.String()+"/defer", nil), http.StatusOK)
		}, "item_ended"},
		{"the item is retried", func(e *holdEnv, task, _ uuid.UUID) {
			decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks/"+task.String()+"/retry", nil), http.StatusOK)
		}, "item_ended"},
		{"the item is passed on", func(e *holdEnv, task, _ uuid.UUID) {
			e.orchestratorToken()
			e.exec("UPDATE tasks SET attention_audience = 'orchestrator' WHERE id = $1", task)
			decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks/"+task.String()+"/pass-on", map[string]any{"reason": "Yours."}), http.StatusOK)
		}, "passed_on"},
		{"the task of the backlog is started", func(e *holdEnv, task, _ uuid.UUID) {
			e.exec("UPDATE tasks SET state = 'backlog', attention_reason = NULL, step_key = NULL WHERE id = $1", task)
			decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks/"+task.String()+"/activate", nil), http.StatusOK)
		}, "item_ended"},
		{"nothing ends it by itself", func(e *holdEnv, _, _ uuid.UUID) {
			e.tick()
		}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newHoldEnv(t)
			task, awaited := e.waiting(gen.AttentionAudiencePerson), e.waiting(gen.AttentionAudiencePerson)
			e.hold(task, "Waits.", &awaited)
			c.end(e, task, awaited)
			if got := e.holdEndedBy(task); got != c.want {
				t.Errorf("the hold ended by %q, want %q", got, c.want)
			}
			notes := e.count("SELECT count(*) FROM comments WHERE task_id = $1 AND code = 'hold_task_canceled'", task)
			if want := map[bool]int{true: 1}[c.want == "task_canceled"]; notes != want {
				t.Errorf("notes = %d, want %d", notes, want)
			}
		})
	}
}

// Who may hold: a person with a session or a personal token and the
// orchestrator, not the token of a run.
func TestWhoMayHold(t *testing.T) {
	t.Parallel()
	e := newHoldEnv(t)
	orchestratorToken := e.orchestratorToken()
	task := e.waiting(gen.AttentionAudiencePerson)
	path := "/tasks/" + task.String() + "/hold"
	tokens := e.withTokens()

	for name, value := range map[string]string{"the token of a run": readToken, "no token": ""} {
		want := map[bool]int{true: http.StatusForbidden, false: http.StatusUnauthorized}[value == readToken]
		for _, method := range []string{http.MethodPost, http.MethodDelete} {
			if rec := doWith(tokens, value, method, path, holdBody("x", nil)); rec.Code != want {
				t.Errorf("%s %s: %d %s", name, method, rec.Code, rec.Body.String())
			}
		}
	}
	decode[gen.Task](t, doWith(tokens, personalToken, http.MethodPost, path, holdBody("Mine.", nil)), http.StatusOK)
	decode[gen.Task](t, doWith(tokens, personalToken, http.MethodDelete, path, nil), http.StatusOK)

	held := decode[gen.Task](t, e.asToken(orchestratorToken, http.MethodPost, path, "why", holdBody("Theirs.", nil)), http.StatusOK)
	if held.Hold == nil || !held.Hold.HeldBy.ByOrchestrator || held.Hold.HeldBy.User != nil {
		t.Errorf("hold = %+v", held.Hold)
	}
	decode[gen.Task](t, e.asToken(orchestratorToken, http.MethodDelete, path, "why", nil), http.StatusOK)
	// The setting of the clock is a person's.
	if rec := e.asToken(orchestratorToken, http.MethodPatch, "/orchestrator", "why", map[string]any{"no_reaction_minutes": 10}); rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
		t.Errorf("the orchestrator set its own clock: %d %s", rec.Code, rec.Body.String())
	}
}

// The way back of a hold of the orchestrator ends that hold and no later one.
func TestTakingBackAHold(t *testing.T) {
	t.Parallel()
	e := newHoldEnv(t)
	token := e.orchestratorToken()
	task := e.waiting(gen.AttentionAudienceOrchestrator)
	path := "/tasks/" + task.String() + "/hold"
	hold := func() gen.OrchestratorLogEntry {
		decode[gen.Task](t, e.asToken(token, http.MethodPost, path, "why", holdBody("Later.", nil)), http.StatusOK)
		return e.newest()
	}

	open := hold()
	if open.Key != gen.KeyHold || !open.TakeBack.Possible {
		t.Fatalf("entry = %+v", open)
	}
	decode[gen.OrchestratorLogEntry](t, e.decide(open.Id, "take-back", nil), http.StatusOK)
	if got := e.holdEndedBy(task); got != "taken_back" {
		t.Fatalf("ended by %q", got)
	}

	ended := hold()
	decode[gen.Task](t, e.do(http.MethodDelete, path, nil), http.StatusOK)
	e.hold(task, "A person's own.", nil)
	for _, entry := range e.entries("") {
		if entry.Id == ended.Id && (entry.TakeBack.Possible || entry.TakeBack.Reason == nil || string(*entry.TakeBack.Reason) != "hold_ended") {
			t.Errorf("take back = %+v", entry.TakeBack)
		}
	}
	if rec := e.decide(ended.Id, "take-back", nil); rec.Code != http.StatusConflict {
		t.Errorf("take back of an ended hold: %d %s", rec.Code, rec.Body.String())
	}
	if got := e.holdEndedBy(task); got != "" {
		t.Errorf("the hold of the person ended by %q", got)
	}
}

// A proposal to end a hold ends the hold a person saw, not one set since.
func TestAcceptingAProposalToEndAHold(t *testing.T) {
	t.Parallel()
	for name, newer := range map[string]bool{"the same hold": false, "another hold since": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newHoldEnv(t)
			token := e.orchestratorToken()
			e.authorityOf(gen.KeyHold, gen.AuthorityAsk)
			task := e.waiting(gen.AttentionAudiencePerson)
			path := "/tasks/" + task.String() + "/hold"
			own := func(reason string) {
				e.t.Helper()
				e.authorityOf(gen.KeyHold, gen.AuthorityAlone)
				decode[gen.Task](e.t, e.asToken(token, http.MethodPost, path, "why", holdBody(reason, nil)), http.StatusOK)
				e.authorityOf(gen.KeyHold, gen.AuthorityAsk)
			}
			own("First.")
			proposal := decode[gen.OrchestratorLogEntry](t, e.asToken(token, http.MethodDelete, path, "why", nil), http.StatusAccepted)
			if !newer {
				decode[gen.OrchestratorLogEntry](t, e.decide(proposal.Id, "accept", nil), http.StatusOK)
				if got := e.holdEndedBy(task); got != "ended" {
					t.Errorf("ended by %q", got)
				}
				return
			}
			decode[gen.Task](t, e.do(http.MethodDelete, path, nil), http.StatusOK)
			e.hold(task, "Second.", nil)
			expectProblem(t, e.decide(proposal.Id, "accept", nil), http.StatusConflict, gen.Conflict)
			if got := e.holdEndedBy(task); got != "" {
				t.Errorf("the newer hold ended by %q", got)
			}
		})
	}
}

// The hold of a person is not the orchestrator's to end, so it cannot propose it.
func TestAProposalToEndAHoldOfAPersonIsRefused(t *testing.T) {
	t.Parallel()
	e := newHoldEnv(t)
	token := e.orchestratorToken()
	e.authorityOf(gen.KeyHold, gen.AuthorityAsk)
	task := e.waiting(gen.AttentionAudiencePerson)
	e.hold(task, "Mine.", nil)
	expectProblem(t, e.asToken(token, http.MethodDelete, "/tasks/"+task.String()+"/hold", "why", nil), http.StatusConflict, gen.InvalidState)
}
