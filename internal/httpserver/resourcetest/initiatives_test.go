// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/initiative"
)

const (
	personalToken = "wkp_good"
	readToken     = "wkt_good"
)

// noSessions refuses every session, so only a token lets a request in.
type noSessions struct{}

func (noSessions) Authenticate(context.Context, string) (auth.User, uuid.UUID, error) {
	return auth.User{}, uuid.Nil, auth.ErrUnauthenticated
}

func (noSessions) SessionCookieName() string { return "__Host-session" }

// fakeTokens accepts one personal token and one read token of a run.
type fakeTokens struct{ user auth.User }

func (f fakeTokens) AuthenticateToken(_ context.Context, value string) (auth.User, uuid.UUID, error) {
	if value != personalToken {
		return auth.User{}, uuid.Nil, auth.ErrUnauthenticated
	}
	return f.user, uuid.New(), nil
}

func (fakeTokens) AuthenticateRunRead(r *http.Request) (uuid.UUID, error) {
	if r.Header.Get("Authorization") != "Bearer "+readToken {
		return uuid.Nil, auth.ErrUnauthenticated
	}
	return uuid.New(), nil
}

// withTokens returns a handler on the same database that accepts the two
// tokens and no session.
func (e *env) withTokens() http.Handler {
	e.t.Helper()
	tokens := fakeTokens{user: e.user}
	h, err := httpserver.New(httpserver.Options{
		Logger: e.logger, Metrics: httpserver.NewMetrics(), Database: e.pool,
		AllowedOrigins: []string{origin}, AllowedHosts: []string{host},
		API: e.api, Events: e.bus, Sessions: noSessions{}, Tokens: tokens, RunReadAuth: tokens,
	})
	if err != nil {
		e.t.Fatalf("New: %v", err)
	}
	return h
}

// jsonBody encodes a request body. No body is no reader.
func jsonBody(body any) io.Reader {
	if body == nil {
		return nil
	}
	raw, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return bytes.NewReader(raw)
}

// doWith sends a request with a bearer token to a handler.
func doWith(h http.Handler, token, method, path string, body any) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, "/v1"+path, jsonBody(body))
	req.Host = host
	req.Header.Set("Origin", origin)
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// initiativeEnv is a server with a project to name in a concept.
type initiativeEnv struct {
	*env
	project gen.Project
	events  <-chan events.Event
}

func newInitiativeEnv(t *testing.T, opts ...httpserver.APIOption) *initiativeEnv {
	t.Helper()
	e := newEnvOptions(t, nil, nil, nil, nil, opts...)
	e.profile("claude-sonnet")
	w := e.workflow("flow", "claude-sonnet", "plan")
	return &initiativeEnv{env: e, project: e.project("shop", w.Id), events: e.bus.Subscribe(t.Context())}
}

func (e *initiativeEnv) create(title string) gen.Initiative {
	e.t.Helper()
	return decode[gen.Initiative](e.t, e.do(http.MethodPost, "/initiatives", map[string]any{"title": title, "idea": "Let people pay by invoice."}), http.StatusCreated)
}

func (e *initiativeEnv) get(id uuid.UUID) gen.Initiative {
	e.t.Helper()
	return decode[gen.Initiative](e.t, e.do(http.MethodGet, "/initiatives/"+id.String(), nil), http.StatusOK)
}

func (e *initiativeEnv) post(id uuid.UUID, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(http.MethodPost, "/initiatives/"+id.String()+"/"+path, body)
}

var oneQuestion = map[string]any{"questions": []map[string]any{{"id": "q1", "title": "Paging", "body": "Which kind?", "recommended": "cursor"}}}

func (e *initiativeEnv) concept(text string, projects ...uuid.UUID) map[string]any {
	if len(projects) == 0 {
		projects = []uuid.UUID{e.project.Id}
	}
	return map[string]any{"concept": map[string]any{
		"concept": text, "acceptance_criteria": []string{"An invoice can be chosen at checkout."},
		"out_of_scope": []string{}, "cost_frame": map[string]any{"text": "Small.", "max_cost_micros": 5000000},
		"project_ids": projects,
	}}
}

func (e *initiativeEnv) saveConcept(id uuid.UUID, text string) gen.Initiative {
	e.t.Helper()
	return decode[gen.Initiative](e.t, e.post(id, "rounds", e.concept(text)), http.StatusOK)
}

// ready creates an initiative with a concept round: state concept_ready.
func (e *initiativeEnv) ready() gen.Initiative {
	e.t.Helper()
	i := e.create("Invoices")
	return e.saveConcept(i.Id, "Version one.")
}

func (e *initiativeEnv) approveBody(i gen.Initiative) map[string]any {
	return map[string]any{"version": i.Concept.Version, "sha256": i.Concept.Sha256}
}

// drain returns the IDs of the initiative events that arrived.
func (e *initiativeEnv) drain() []uuid.UUID {
	var ids []uuid.UUID
	for {
		select {
		case ev := <-e.events:
			if ev.Kind == events.KindInitiative {
				ids = append(ids, ev.ID)
			}
		case <-time.After(50 * time.Millisecond):
			return ids
		}
	}
}

func TestInitiativeFlowFromIdeaToApproval(t *testing.T) {
	t.Parallel()
	e := newInitiativeEnv(t)

	i := e.create("Invoices")
	if i.State != gen.InitiativeState(initiative.Asking) || i.Number < 1 || i.Concept != nil || i.Approval != nil || len(i.Rounds) != 0 || i.CreatedByUserId != e.user.ID {
		t.Fatalf("created = %+v", i)
	}

	i = decode[gen.Initiative](t, e.post(i.Id, "rounds", oneQuestion), http.StatusOK)
	if i.State != "asking" || len(i.Rounds) != 1 || i.Rounds[0].Number != 1 || len(i.Rounds[0].Questions) != 1 || i.Rounds[0].AnsweredAt != nil {
		t.Fatalf("questions round = %+v", i)
	}
	if q := i.Rounds[0].Questions[0]; q.Answer != nil || q.DecideYourself != nil || q.Selected != nil {
		t.Errorf("an open question carries an answer: %+v", q)
	}

	i = decode[gen.Initiative](t, e.post(i.Id, "answers", map[string]any{
		"round": 1, "answers": []map[string]any{{"question_id": "q1", "answer": "cursor"}},
	}), http.StatusOK)
	r := i.Rounds[0]
	if i.State != "asking" || r.AnsweredAt == nil || r.AnsweredByUserId == nil || *r.AnsweredByUserId != e.user.ID {
		t.Fatalf("answered round = %+v (state %s)", r, i.State)
	}
	if q := r.Questions[0]; q.Answer == nil || *q.Answer != "cursor" || q.DecideYourself == nil || *q.DecideYourself || q.Selected == nil || len(*q.Selected) != 0 {
		t.Errorf("answered question = %+v", q)
	}

	i = e.saveConcept(i.Id, "Version one.")
	if i.State != "concept_ready" || i.Concept == nil || i.Concept.Version != 1 || len(i.Concept.Sha256) != 64 || len(i.Rounds) != 2 {
		t.Fatalf("concept = %+v", i)
	}
	if want := initiative.HashHex(i.Idea, gen.ConceptInput{
		Concept: "Version one.", AcceptanceCriteria: []string{"An invoice can be chosen at checkout."}, OutOfScope: []string{},
		CostFrame: gen.CostFrame{Text: "Small.", MaxCostMicros: i.Concept.CostFrame.MaxCostMicros}, ProjectIds: []uuid.UUID{e.project.Id},
	}); i.Concept.Sha256 != want {
		t.Errorf("sha256 = %s, want %s", i.Concept.Sha256, want)
	}
	if i.Concept.CostFrame.MaxCostMicros == nil || *i.Concept.CostFrame.MaxCostMicros != 5000000 || len(i.Concept.ProjectIds) != 1 || i.Concept.ProjectIds[0] != e.project.Id {
		t.Errorf("concept scope = %+v", i.Concept)
	}
	if rd := i.Rounds[1]; rd.ConceptVersion == nil || *rd.ConceptVersion != 1 || len(rd.Questions) != 0 {
		t.Errorf("concept round = %+v", rd)
	}

	i = decode[gen.Initiative](t, e.post(i.Id, "approve", e.approveBody(i)), http.StatusOK)
	if i.State != "approved" || i.Approval == nil || i.Approval.Version != 1 || i.Approval.Sha256 != i.Concept.Sha256 || i.Approval.ApprovedByUserId != e.user.ID || i.ApprovedVersion == nil || *i.ApprovedVersion != 1 {
		t.Fatalf("approved = %+v", i)
	}

	// Create, questions, answers, concept and approval: one event each.
	ids := e.drain()
	if len(ids) != 5 {
		t.Fatalf("%d initiative events, want 5", len(ids))
	}
	for _, id := range ids {
		if id != i.Id {
			t.Errorf("event for %s, want %s", id, i.Id)
		}
	}
}

func TestInitiativeApprovalNeedsAWebSession(t *testing.T) {
	t.Parallel()
	e := newInitiativeEnv(t)
	i := e.ready()
	h := e.withTokens()
	path := "/initiatives/" + i.Id.String() + "/approve"

	// A personal token has the rights of its owner, but not this one.
	p := expectProblem(t, doWith(h, personalToken, http.MethodPost, path, e.approveBody(i)), http.StatusForbidden, gen.SessionRequired)
	if p.Status != http.StatusForbidden {
		t.Errorf("status = %d", p.Status)
	}
	// The read token of a run reads only.
	expectProblem(t, doWith(h, readToken, http.MethodPost, path, e.approveBody(i)), http.StatusForbidden, gen.Forbidden)

	got := e.get(i.Id)
	if got.State != "concept_ready" || got.Approval != nil || got.ApprovedVersion != nil {
		t.Fatalf("a refused approval changed the initiative: %+v", got)
	}

	// The same token may create an initiative and save rounds: it cannot widen the scope.
	created := decode[gen.Initiative](t, doWith(h, personalToken, http.MethodPost, "/initiatives", map[string]any{"title": "By token", "idea": "An idea."}), http.StatusCreated)
	decode[gen.Initiative](t, doWith(h, personalToken, http.MethodPost, "/initiatives/"+created.Id.String()+"/rounds", oneQuestion), http.StatusOK)
	decode[gen.Initiative](t, doWith(h, personalToken, http.MethodPost, "/initiatives/"+created.Id.String()+"/cancel", nil), http.StatusOK)

	// And the session still approves.
	decode[gen.Initiative](t, e.post(i.Id, "approve", e.approveBody(i)), http.StatusOK)
}

func TestInitiativeReadTokenReadsOnly(t *testing.T) {
	t.Parallel()
	e := newInitiativeEnv(t)
	i := e.ready()
	h := e.withTokens()

	list := decode[gen.InitiativeList](t, doWith(h, readToken, http.MethodGet, "/initiatives", nil), http.StatusOK)
	if len(list.Items) != 1 {
		t.Errorf("list = %+v", list)
	}
	got := decode[gen.Initiative](t, doWith(h, readToken, http.MethodGet, "/initiatives/"+i.Id.String(), nil), http.StatusOK)
	if got.Id != i.Id {
		t.Errorf("got = %+v", got)
	}
	for _, path := range []string{"", "/" + i.Id.String() + "/rounds", "/" + i.Id.String() + "/cancel"} {
		expectProblem(t, doWith(h, readToken, http.MethodPost, "/initiatives"+path, map[string]any{}), http.StatusForbidden, gen.Forbidden)
	}
}

func TestInitiativeApprovalRefusals(t *testing.T) {
	t.Parallel()
	e := newInitiativeEnv(t)

	cases := []struct {
		name   string
		setup  func(i gen.Initiative) (gen.Initiative, map[string]any)
		status int
		code   gen.ErrorCode
	}{
		{"a version that is not the latest", func(i gen.Initiative) (gen.Initiative, map[string]any) {
			body := e.approveBody(i)
			e.saveConcept(i.Id, "Version two.")
			return e.get(i.Id), body
		}, http.StatusConflict, gen.Conflict},
		{"a wrong hash", func(i gen.Initiative) (gen.Initiative, map[string]any) {
			return i, map[string]any{"version": 1, "sha256": strings.Repeat("a", 64)}
		}, http.StatusConflict, gen.Conflict},
		{"a version that does not exist yet", func(i gen.Initiative) (gen.Initiative, map[string]any) {
			return i, map[string]any{"version": 2, "sha256": i.Concept.Sha256}
		}, http.StatusConflict, gen.Conflict},
		{"an initiative that is asking", func(i gen.Initiative) (gen.Initiative, map[string]any) {
			body := e.approveBody(i)
			decode[gen.Initiative](t, e.post(i.Id, "rounds", oneQuestion), http.StatusOK)
			return e.get(i.Id), body
		}, http.StatusConflict, gen.InvalidState},
		{"an initiative that is approved", func(i gen.Initiative) (gen.Initiative, map[string]any) {
			decode[gen.Initiative](t, e.post(i.Id, "approve", e.approveBody(i)), http.StatusOK)
			return e.get(i.Id), e.approveBody(i)
		}, http.StatusConflict, gen.InvalidState},
		{"an initiative after changes were requested", func(i gen.Initiative) (gen.Initiative, map[string]any) {
			decode[gen.Initiative](t, e.post(i.Id, "request-changes", map[string]any{"version": 1, "comment": "Too big."}), http.StatusOK)
			return e.get(i.Id), e.approveBody(i)
		}, http.StatusConflict, gen.InvalidState},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			i, body := c.setup(e.ready())
			before := e.get(i.Id)
			expectProblem(t, e.post(i.Id, "approve", body), c.status, c.code)
			after := e.get(i.Id)
			if after.State != before.State || (after.Approval == nil) != (before.Approval == nil) ||
				after.Approval != nil && *after.Approval != *before.Approval {
				t.Errorf("a refused approval changed the initiative: %s -> %s", before.State, after.State)
			}
		})
	}
}

func TestInitiativeDeliveryCheck(t *testing.T) {
	t.Parallel()
	var seen []initiative.Initiative
	fail := errors.New("the runner of shop is offline")
	failWith := fail
	e := newInitiativeEnv(t, httpserver.WithDeliveryCheck(func(_ context.Context, i initiative.Initiative, version int) error {
		if version != 1 {
			return fmt.Errorf("unexpected version %d", version)
		}
		seen = append(seen, i)
		return failWith
	}))
	i := e.ready()

	p := expectProblem(t, e.post(i.Id, "approve", e.approveBody(i)), http.StatusConflict, gen.InvalidState)
	if p.Detail == nil || *p.Detail != fail.Error() {
		t.Errorf("detail = %v", p.Detail)
	}
	got := e.get(i.Id)
	if got.State != "concept_ready" || got.Approval != nil {
		t.Fatalf("a refused check changed the initiative: %+v", got)
	}
	if len(seen) != 1 || seen[0].ID != i.Id || len(seen[0].ProjectIDs) != 1 || seen[0].ProjectIDs[0] != e.project.Id {
		t.Errorf("the check saw %+v", seen)
	}

	failWith = nil
	approved := decode[gen.Initiative](t, e.post(i.Id, "approve", e.approveBody(i)), http.StatusOK)
	if approved.State != "approved" {
		t.Errorf("state = %s", approved.State)
	}
}

func TestInitiativeRequestChanges(t *testing.T) {
	t.Parallel()
	e := newInitiativeEnv(t)
	i := e.ready()

	// A stale version is a conflict and changes nothing.
	expectProblem(t, e.post(i.Id, "request-changes", map[string]any{"version": 2, "comment": "Narrower."}), http.StatusConflict, gen.Conflict)
	if got := e.get(i.Id); got.State != "concept_ready" {
		t.Fatalf("state = %s", got.State)
	}

	got := decode[gen.Initiative](t, e.post(i.Id, "request-changes", map[string]any{"version": 1, "comment": "Narrower."}), http.StatusOK)
	if got.State != "asking" || got.Rounds[0].ChangeRequest == nil || *got.Rounds[0].ChangeRequest != "Narrower." {
		t.Fatalf("after request-changes = %+v", got)
	}
	// The approval of the same version is refused now.
	expectProblem(t, e.post(i.Id, "approve", e.approveBody(i)), http.StatusConflict, gen.InvalidState)
	// Changes can be requested once.
	expectProblem(t, e.post(i.Id, "request-changes", map[string]any{"version": 1, "comment": "Again."}), http.StatusConflict, gen.InvalidState)
}

func TestInitiativeConceptAfterApprovalNeedsANewApproval(t *testing.T) {
	t.Parallel()
	e := newInitiativeEnv(t)
	i := e.ready()
	approved := decode[gen.Initiative](t, e.post(i.Id, "approve", e.approveBody(i)), http.StatusOK)

	v2 := e.saveConcept(i.Id, "Version two.")
	if v2.State != "concept_ready" || v2.Concept.Version != 2 || v2.Concept.Sha256 == approved.Concept.Sha256 {
		t.Fatalf("v2 = %+v", v2)
	}
	if v2.Approval == nil || v2.Approval.Version != 1 || v2.ApprovedVersion == nil || *v2.ApprovedVersion != 1 || v2.CurrentVersion == nil || *v2.CurrentVersion != 2 {
		t.Errorf("the approval of version 1 must stay until a new one replaces it: %+v", v2.Approval)
	}
	expectProblem(t, e.post(i.Id, "approve", e.approveBody(approved)), http.StatusConflict, gen.Conflict)

	v2 = decode[gen.Initiative](t, e.post(i.Id, "approve", e.approveBody(v2)), http.StatusOK)
	if v2.State != "approved" || v2.Approval.Version != 2 || v2.Approval.Sha256 != v2.Concept.Sha256 {
		t.Errorf("v2 approved = %+v", v2)
	}
}

func TestInitiativeAnswers(t *testing.T) {
	t.Parallel()
	e := newInitiativeEnv(t)
	questions := map[string]any{"questions": []map[string]any{
		{"id": "q1", "title": "Paging", "body": "Which kind?"},
		{"id": "q2", "title": "Payment", "body": "Which?", "kind": "single", "options": []map[string]any{{"label": "Invoice"}, {"label": "Card"}}},
	}}
	setup := func() gen.Initiative {
		i := e.create("Invoices")
		return decode[gen.Initiative](t, e.post(i.Id, "rounds", questions), http.StatusOK)
	}

	cases := []struct {
		name string
		body map[string]any
		code gen.ErrorCode // empty: accepted
		// field is the field error a validation answer holds.
		field string
	}{
		{"every answer", map[string]any{"round": 1, "answers": []map[string]any{
			{"question_id": "q1", "answer": "cursor"}, {"question_id": "q2", "selected": []string{"Invoice"}},
		}}, "", ""},
		{"decide all open", map[string]any{"round": 1, "answers": []map[string]any{}, "decide_all_open": true}, "", ""},
		{"a round that is not the latest", map[string]any{"round": 2, "answers": []map[string]any{}, "decide_all_open": true}, gen.Conflict, ""},
		{"a missing answer", map[string]any{"round": 1, "answers": []map[string]any{{"question_id": "q1", "answer": "cursor"}}}, gen.ValidationFailed, "answers"},
		{"an option that does not exist", map[string]any{"round": 1, "answers": []map[string]any{
			{"question_id": "q1", "answer": "cursor"}, {"question_id": "q2", "selected": []string{"Cash"}},
		}}, gen.ValidationFailed, "answers[1].selected"},
		{"an unknown question", map[string]any{"round": 1, "answers": []map[string]any{{"question_id": "zz", "answer": "x"}}, "decide_all_open": true}, gen.ValidationFailed, "answers[0].question_id"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			i := setup()
			rec := e.post(i.Id, "answers", c.body)
			if c.code == "" {
				got := decode[gen.Initiative](t, rec, http.StatusOK)
				if got.State != "asking" || got.Rounds[0].AnsweredAt == nil {
					t.Errorf("answered = %+v", got)
				}
				if c.name == "decide all open" {
					for _, q := range got.Rounds[0].Questions {
						if q.DecideYourself == nil || !*q.DecideYourself || q.Answer != nil {
							t.Errorf("question %s = %+v", q.Id, q)
						}
					}
				}
				return
			}
			status := http.StatusConflict
			if c.code == gen.ValidationFailed {
				status = http.StatusBadRequest
			}
			p := expectProblem(t, rec, status, c.code)
			if c.field != "" {
				found := false
				for _, f := range *p.Errors {
					found = found || f.Field == c.field
				}
				if !found {
					t.Errorf("no error for %s in %+v", c.field, p.Errors)
				}
			}
			if got := e.get(i.Id); got.Rounds[0].AnsweredAt != nil {
				t.Error("a refused answer closed the round")
			}
		})
	}

	t.Run("an answered round cannot be answered again", func(t *testing.T) {
		i := setup()
		body := map[string]any{"round": 1, "answers": []map[string]any{}, "decide_all_open": true}
		decode[gen.Initiative](t, e.post(i.Id, "answers", body), http.StatusOK)
		expectProblem(t, e.post(i.Id, "answers", body), http.StatusConflict, gen.Conflict)
	})
	t.Run("a concept round holds no questions", func(t *testing.T) {
		i := e.ready()
		expectProblem(t, e.post(i.Id, "answers", map[string]any{"round": 1, "answers": []map[string]any{}, "decide_all_open": true}), http.StatusConflict, gen.Conflict)
	})
	t.Run("a newer round replaces the open one", func(t *testing.T) {
		i := setup()
		decode[gen.Initiative](t, e.post(i.Id, "rounds", oneQuestion), http.StatusOK)
		expectProblem(t, e.post(i.Id, "answers", map[string]any{"round": 1, "answers": []map[string]any{}, "decide_all_open": true}), http.StatusConflict, gen.Conflict)
	})
}

func TestInitiativeRoundValidation(t *testing.T) {
	t.Parallel()
	e := newInitiativeEnv(t)
	both := e.concept("Text.")
	both["questions"] = oneQuestion["questions"]
	choice := func(options ...string) map[string]any {
		opts := []map[string]any{}
		for _, o := range options {
			opts = append(opts, map[string]any{"label": o})
		}
		return map[string]any{"questions": []map[string]any{{"id": "q1", "title": "T", "body": "B", "kind": "single", "options": opts}}}
	}

	cases := []struct {
		name  string
		body  map[string]any
		field string
		code  gen.FieldErrorCode
	}{
		{"an unknown project", e.concept("Text.", uuid.New()), "concept.project_ids", gen.UnknownProject},
		{"questions and a concept", both, "", ""},
		{"neither", map[string]any{}, "", ""},
		{"two questions with one id", map[string]any{"questions": []map[string]any{
			{"id": "q1", "title": "A", "body": "B"}, {"id": "q1", "title": "C", "body": "D"},
		}}, "questions[1].id", gen.NotUnique},
		{"a choice with one option", choice("Only"), "questions[0]", gen.InvalidFormat},
		{"no acceptance criteria", map[string]any{"concept": map[string]any{
			"concept": "T", "acceptance_criteria": []string{}, "out_of_scope": []string{}, "cost_frame": map[string]any{"text": ""}, "project_ids": []uuid.UUID{e.project.Id},
		}}, "", ""},
		{"no project", map[string]any{"concept": map[string]any{
			"concept": "T", "acceptance_criteria": []string{"A"}, "out_of_scope": []string{}, "cost_frame": map[string]any{"text": ""}, "project_ids": []uuid.UUID{},
		}}, "", ""},
		{"a cost limit of zero", map[string]any{"concept": map[string]any{
			"concept": "T", "acceptance_criteria": []string{"A"}, "out_of_scope": []string{}, "cost_frame": map[string]any{"text": "", "max_cost_micros": 0}, "project_ids": []uuid.UUID{e.project.Id},
		}}, "", ""},
		{"a project twice", e.concept("Text.", e.project.Id, e.project.Id), "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			i := e.create("Invoices")
			p := expectProblem(t, e.post(i.Id, "rounds", c.body), http.StatusBadRequest, gen.ValidationFailed)
			if c.field != "" {
				expectField(t, p, c.field, c.code)
			}
			if got := e.get(i.Id); len(got.Rounds) != 0 || got.Concept != nil || got.State != "asking" {
				t.Errorf("a refused round changed the initiative: %+v", got)
			}
		})
	}

	t.Run("a title and an idea are required", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodPost, "/initiatives", map[string]any{"title": "", "idea": "x"}), http.StatusBadRequest, gen.ValidationFailed)
		expectProblem(t, e.do(http.MethodPost, "/initiatives", map[string]any{"title": "x"}), http.StatusBadRequest, gen.ValidationFailed)
	})
	t.Run("an unknown initiative", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodGet, "/initiatives/"+uuid.NewString(), nil), http.StatusNotFound, gen.NotFound)
		expectProblem(t, e.do(http.MethodPost, "/initiatives/"+uuid.NewString()+"/cancel", nil), http.StatusNotFound, gen.NotFound)
	})
}

func TestInitiativeRoundStateRules(t *testing.T) {
	t.Parallel()
	e := newInitiativeEnv(t)
	systemSet := func(i gen.Initiative, state string) {
		e.exec("UPDATE initiatives SET state = $2 WHERE id = $1", i.Id, state)
	}
	cases := []struct {
		state     string
		questions bool
		concept   bool
	}{
		{"asking", true, true},
		{"concept_ready", true, true},
		{"approved", false, true},
		{"building", false, true},
		{"waiting_for_owner", false, true},
		{"live", false, false},
		{"failed", false, false},
		{"canceled", false, false},
	}
	for _, c := range cases {
		t.Run(c.state, func(t *testing.T) {
			i := e.ready()
			approved := i
			if c.state != "asking" && c.state != "concept_ready" {
				approved = decode[gen.Initiative](t, e.post(i.Id, "approve", e.approveBody(i)), http.StatusOK)
			}
			systemSet(approved, c.state)
			for _, round := range []struct {
				name string
				body map[string]any
				want bool
			}{{"questions", oneQuestion, c.questions}, {"concept", e.concept("Next."), c.concept}} {
				rec := e.post(i.Id, "rounds", round.body)
				if round.want {
					got := decode[gen.Initiative](t, rec, http.StatusOK)
					wantState := "asking"
					if round.name == "concept" {
						wantState = "concept_ready"
					}
					if string(got.State) != wantState {
						t.Errorf("%s round from %s: state = %s, want %s", round.name, c.state, got.State, wantState)
					}
					systemSet(approved, c.state)
					continue
				}
				expectProblem(t, rec, http.StatusConflict, gen.InvalidState)
			}
		})
	}
}

func TestInitiativeCancel(t *testing.T) {
	t.Parallel()
	e := newInitiativeEnv(t)
	i := e.ready()

	got := decode[gen.Initiative](t, e.post(i.Id, "cancel", nil), http.StatusOK)
	if got.State != "canceled" {
		t.Fatalf("state = %s", got.State)
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"cancel":          e.post(i.Id, "cancel", nil),
		"questions":       e.post(i.Id, "rounds", oneQuestion),
		"concept":         e.post(i.Id, "rounds", e.concept("Next.")),
		"answers":         e.post(i.Id, "answers", map[string]any{"round": 1, "answers": []map[string]any{}, "decide_all_open": true}),
		"approve":         e.post(i.Id, "approve", e.approveBody(i)),
		"request-changes": e.post(i.Id, "request-changes", map[string]any{"version": 1, "comment": "No."}),
	} {
		t.Run(name, func(t *testing.T) { expectProblem(t, rec, http.StatusConflict, gen.InvalidState) })
	}
	if after := e.get(i.Id); after.State != "canceled" || after.Approval != nil {
		t.Errorf("after = %+v", after)
	}
}

func TestInitiativeHoldsFiftyRounds(t *testing.T) {
	t.Parallel()
	e := newInitiativeEnv(t)
	i := e.create("Invoices")
	for n := 1; n <= initiative.MaxRounds; n++ {
		decode[gen.Initiative](t, e.post(i.Id, "rounds", oneQuestion), http.StatusOK)
	}
	expectProblem(t, e.post(i.Id, "rounds", oneQuestion), http.StatusConflict, gen.InvalidState)
	expectProblem(t, e.post(i.Id, "rounds", e.concept("Text.")), http.StatusConflict, gen.InvalidState)
	if got := e.get(i.Id); len(got.Rounds) != initiative.MaxRounds {
		t.Errorf("%d rounds", len(got.Rounds))
	}
}

func TestInitiativeList(t *testing.T) {
	t.Parallel()
	e := newInitiativeEnv(t)
	asking := e.create("Asking")
	ready := e.saveConcept(e.create("Ready").Id, "Text.")
	canceled := e.create("Canceled")
	decode[gen.Initiative](t, e.post(canceled.Id, "cancel", nil), http.StatusOK)

	all := decode[gen.InitiativeList](t, e.do(http.MethodGet, "/initiatives", nil), http.StatusOK)
	if len(all.Items) != 3 || all.NextCursor != nil || all.Items[0].Id != canceled.Id || all.Items[2].Id != asking.Id {
		t.Fatalf("all = %+v", all)
	}
	if s := all.Items[1]; s.Id != ready.Id || s.CurrentVersion == nil || *s.CurrentVersion != 1 || s.ApprovedVersion != nil || s.State != "concept_ready" {
		t.Errorf("summary = %+v", s)
	}

	var seen []uuid.UUID
	cursor := ""
	for range 3 {
		target := "/initiatives?limit=2"
		if cursor != "" {
			target += "&cursor=" + cursor
		}
		page := decode[gen.InitiativeList](t, e.do(http.MethodGet, target, nil), http.StatusOK)
		for _, it := range page.Items {
			seen = append(seen, it.Id)
		}
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if len(seen) != 3 || seen[0] != canceled.Id || seen[1] != ready.Id || seen[2] != asking.Id {
		t.Errorf("pages = %v", seen)
	}

	for filter, want := range map[string][]uuid.UUID{
		"state=asking":                   {asking.Id},
		"state=asking&state=canceled":    {canceled.Id, asking.Id},
		"state=concept_ready&state=live": {ready.Id},
		"state=live":                     {},
	} {
		got := decode[gen.InitiativeList](t, e.do(http.MethodGet, "/initiatives?"+filter, nil), http.StatusOK)
		if len(got.Items) != len(want) {
			t.Errorf("%s: %d items, want %d", filter, len(got.Items), len(want))
			continue
		}
		for n, it := range got.Items {
			if it.Id != want[n] {
				t.Errorf("%s: item %d = %s", filter, n, it.Id)
			}
		}
	}
	expectProblem(t, e.do(http.MethodGet, "/initiatives?state=bogus", nil), http.StatusBadRequest, gen.ValidationFailed)
}

func TestTasksOfAnInitiative(t *testing.T) {
	t.Parallel()
	e := newInitiativeEnv(t)
	plain := e.newTask(e.project.Id, "A task without an initiative")
	linked := e.newTask(e.project.Id, "A task of the initiative")
	i := e.ready()
	e.exec("UPDATE tasks SET initiative_id = $2 WHERE id = $1", linked.Id, i.Id)

	// A task that belongs to no initiative shows null, as it did.
	if plain.InitiativeId != nil || e.getTask(plain.Id).InitiativeId != nil {
		t.Error("a plain task has an initiative")
	}
	if got := e.getTask(linked.Id); got.InitiativeId == nil || *got.InitiativeId != i.Id {
		t.Errorf("linked = %+v", got.InitiativeId)
	}
	raw := e.do(http.MethodGet, "/tasks/"+plain.Id.String(), nil).Body.String()
	if !strings.Contains(raw, `"initiative_id":null`) {
		t.Errorf("a plain task does not show initiative_id: null: %s", raw)
	}

	list := decode[gen.TaskList](t, e.do(http.MethodGet, "/tasks?initiative_id="+i.Id.String(), nil), http.StatusOK)
	if len(list.Items) != 1 || list.Items[0].Id != linked.Id || list.Items[0].InitiativeId == nil {
		t.Errorf("filtered list = %+v", list)
	}
	if all := decode[gen.TaskList](t, e.do(http.MethodGet, "/tasks", nil), http.StatusOK); len(all.Items) != 2 {
		t.Errorf("unfiltered list holds %d tasks", len(all.Items))
	}
	none := decode[gen.TaskList](t, e.do(http.MethodGet, "/tasks?initiative_id="+uuid.NewString(), nil), http.StatusOK)
	if len(none.Items) != 0 {
		t.Errorf("another initiative lists %d tasks", len(none.Items))
	}

	// Tasks are rows of their own: they never touch a version.
	after := e.get(i.Id)
	if after.Concept.Sha256 != i.Concept.Sha256 || *after.CurrentVersion != 1 || after.State != "concept_ready" {
		t.Errorf("a linked task changed the version: %+v", after)
	}
}

func TestInitiativeSystemTransition(t *testing.T) {
	t.Parallel()
	e := newInitiativeEnv(t)
	i := e.ready()
	approved := decode[gen.Initiative](t, e.post(i.Id, "approve", e.approveBody(i)), http.StatusOK)
	e.drain()

	move := func(to initiative.State) error { return e.api.Transition(t.Context(), i.Id, to) }
	for _, step := range []struct {
		to  initiative.State
		err bool
	}{
		{initiative.Live, true},
		{initiative.ConceptReady, true},
		{initiative.Asking, true},
		{initiative.Canceled, true},
		{initiative.Building, false},
		{initiative.WaitingForOwner, false},
		{initiative.Building, false},
		{initiative.Approved, true},
		{initiative.Live, false},
		{initiative.Failed, true},
		{initiative.Building, true},
	} {
		before := e.get(i.Id).State
		err := move(step.to)
		if (err != nil) != step.err {
			t.Fatalf("%s -> %s: err = %v", before, step.to, err)
		}
		if got := e.get(i.Id).State; step.err && got != before || !step.err && string(got) != string(step.to) {
			t.Errorf("%s -> %s: state = %s", before, step.to, got)
		}
	}
	// The approval stays with the initiative whatever the system does.
	if got := e.get(i.Id); got.Approval == nil || got.Approval.Version != approved.Approval.Version {
		t.Errorf("approval = %+v", got.Approval)
	}
	if ids := e.drain(); len(ids) != 4 {
		t.Errorf("%d events for 4 moves", len(ids))
	}
	if err := e.api.Transition(t.Context(), uuid.New(), initiative.Building); err == nil {
		t.Error("an unknown initiative moved")
	}
}
