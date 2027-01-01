// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/githubstub"
	"github.com/ostendorf-cloud/windkraft/internal/incoming"
)

// byToken sends a request with the personal token of the person of the env.
func (e *incomingEnv) byToken(method, path, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequestWithContext(e.t.Context(), method, "/v1"+path, strings.NewReader(body))
	req.Host = host
	req.Header.Set("Authorization", "Bearer "+personalTok)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

// sameAnswer is what a client can tell two answers apart by.
func sameAnswer(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("answer %d %q: %v", rec.Code, rec.Body, err)
	}
	delete(body, "instance")
	delete(body, "request_id")
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return http.StatusText(rec.Code) + " " + string(raw)
}

// The source and the items of another person answer like ones that do not
// exist, whatever their state, and no list counts them.
func TestIncomingSourceBelongsToItsOwner(t *testing.T) {
	t.Parallel()
	a := newIncomingEnv(t, incomingOptions{github: true})
	src, _ := a.githubSource()
	a.githubHookOf("issues", "opened", "I_waiting", "octocat")
	a.githubHookOf("issues", "opened", "I_ignored", "octocat")
	items := a.items("waiting").Items
	if len(items) != 2 {
		t.Fatalf("%d waiting items, want 2", len(items))
	}
	decode[gen.IncomingItem](t, a.do(http.MethodPost, "/incoming/"+items[1].Id.String()+"/ignore", nil), http.StatusOK)
	b := a.second()

	requests := []struct {
		method, path, body string
		id                 uuid.UUID
	}{
		{http.MethodGet, "/sources/%", "", src.Id},
		{http.MethodPatch, "/sources/%", `{"name":"Mine now"}`, src.Id},
		{http.MethodPatch, "/sources/%", `{"enabled":false}`, src.Id},
		{http.MethodPatch, "/sources/%", `{"repository":"example/other"}`, src.Id},
		{http.MethodDelete, "/sources/%", "", src.Id},
		{http.MethodPost, "/incoming/%/accept", "", items[0].Id},
		{http.MethodPost, "/incoming/%/ignore", "", items[0].Id},
		{http.MethodPost, "/incoming/%/accept", "", items[1].Id},
		{http.MethodPost, "/incoming/%/ignore", "", items[1].Id},
	}
	for _, r := range requests {
		path := func(id uuid.UUID) string { return strings.Replace(r.path, "%", id.String(), 1) }
		var body any
		if r.body != "" {
			body = json.RawMessage(r.body)
		}
		foreign, unknown := b.do(r.method, path(r.id), body), b.do(r.method, path(uuid.New()), body)
		if foreign.Code != http.StatusNotFound || sameAnswer(t, foreign) != sameAnswer(t, unknown) {
			t.Errorf("session %s %s: foreign = %d %s, unknown = %d %s", r.method, r.path, foreign.Code, foreign.Body, unknown.Code, unknown.Body)
		}
		foreign, unknown = b.byToken(r.method, path(r.id), r.body), b.byToken(r.method, path(uuid.New()), r.body)
		// A token decides about no item, its own or not.
		want := http.StatusNotFound
		if strings.HasPrefix(r.path, "/incoming/") {
			want = http.StatusForbidden
		}
		if foreign.Code != want || sameAnswer(t, foreign) != sameAnswer(t, unknown) {
			t.Errorf("token %s %s: foreign = %d %s, unknown = %d %s", r.method, r.path, foreign.Code, foreign.Body, unknown.Code, unknown.Body)
		}
	}

	for name, rec := range map[string]*httptest.ResponseRecorder{
		"session": b.do(http.MethodGet, "/sources", nil), "token": b.byToken(http.MethodGet, "/sources", ""),
	} {
		if list := decode[gen.SourceList](t, rec, http.StatusOK); len(list.Items) != 0 {
			t.Errorf("%s: sources of the other person = %+v", name, list.Items)
		}
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"session": b.do(http.MethodGet, "/incoming", nil), "token": b.byToken(http.MethodGet, "/incoming", ""),
	} {
		if list := decode[gen.IncomingItemList](t, rec, http.StatusOK); len(list.Items) != 0 || list.WaitingCount != 0 {
			t.Errorf("%s: items of the other person = %+v", name, list)
		}
	}
	mine := decode[gen.IncomingItemList](t, a.byToken(http.MethodGet, "/incoming", ""), http.StatusOK)
	if len(mine.Items) != 2 || mine.WaitingCount != 1 {
		t.Errorf("own items = %+v", mine)
	}
	if got := decode[gen.Source](t, a.do(http.MethodGet, "/sources/"+src.Id.String(), nil), http.StatusOK); got.Name != "Web issues" || !got.Enabled {
		t.Errorf("source = %+v, want it unchanged", got)
	}
}

// Two people may each have a source for one repository, with their own items
// and rules.
func TestIncomingTwoPeopleOneRepository(t *testing.T) {
	t.Parallel()
	a := newIncomingEnv(t, incomingOptions{github: true})
	_, _ = a.githubSource("windkraft")
	b := a.second()
	body := map[string]any{"kind": "github", "name": "Web issues", "repository": "example/web"}
	decode[gen.Source](t, b.do(http.MethodPost, "/sources", body), http.StatusCreated)
	p := expectProblem(t, b.do(http.MethodPost, "/sources", body), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "repository", gen.NotUnique)

	a.githubHook("issues", "opened", "windkraft")
	a.githubHook("issues", "edited", "windkraft")
	if n := a.count("incoming_items"); n != 2 {
		t.Fatalf("%d items, want one for each person", n)
	}
	// Only the rule of the first starts a task.
	if n := a.count("tasks"); n != 1 {
		t.Fatalf("%d tasks, want 1", n)
	}
	if got := a.items("").Items; len(got) != 1 || got[0].State != gen.IncomingState("started") {
		t.Errorf("items of the first = %+v", got)
	}
	waiting := b.items("").Items
	if len(waiting) != 1 || waiting[0].State != gen.IncomingState("waiting") {
		t.Fatalf("items of the second = %+v", waiting)
	}
	decode[gen.IncomingItem](t, b.do(http.MethodPost, "/incoming/"+waiting[0].Id.String()+"/accept", nil), http.StatusOK)
	if n := a.count("tasks"); n != 2 {
		t.Errorf("%d tasks, want 2", n)
	}
	eventually(t, "one status comment for each item", func() bool { return len(a.stub.Comments()) == 2 })
}

// Every definite no gets one answer, so nobody learns whether a private
// repository exists.
func TestIncomingSourceNeedsReadAccess(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		change func(*githubstub.Stub)
	}{
		{"no permission", func(s *githubstub.Stub) {
			s.SetPermission("example/web", "tester", githubstub.AppPermission{Permission: "none", UserID: 1})
		}},
		{"not found", func(s *githubstub.Stub) {
			s.SetPermission("example/web", "tester", githubstub.AppPermission{Status: http.StatusNotFound})
		}},
		{"the login is another account now", func(s *githubstub.Stub) {
			s.SetPermission("example/web", "tester", githubstub.AppPermission{Permission: "admin", UserID: 99})
		}},
		{"the App is not installed", func(s *githubstub.Stub) { s.SetInstalled("example/web", false) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newIncomingEnv(t, incomingOptions{github: true})
			proj := e.project("web", e.workflow("wf", "work").Id)
			tt.change(e.stub)
			for _, enabled := range []bool{true, false} {
				p := expectProblem(t, e.do(http.MethodPost, "/sources", map[string]any{
					"kind": "github", "name": "Web", "repository": "example/web", "project_id": proj.Id, "enabled": enabled,
				}), http.StatusBadRequest, gen.ValidationFailed)
				expectField(t, p, "repository", gen.NotReadable)
			}
			if n := e.count("sources"); n != 0 {
				t.Errorf("%d sources, want none", n)
			}
		})
	}
}

func TestIncomingLinearSourceNeedsReadAccess(t *testing.T) {
	t.Parallel()
	const email = "tester@example.com"
	for _, tt := range []struct {
		name    string
		team    linearTeam
		guest   bool
		noEntry bool
		allowed bool
	}{
		{name: "member of a private team", team: linearTeam{visibility: "private", members: []string{email}}, allowed: true},
		{name: "full member of the workspace on a public team", team: linearTeam{visibility: "public"}, allowed: true},
		{name: "guest who is a member", team: linearTeam{visibility: "private", members: []string{email}}, guest: true, allowed: true},
		{name: "no entry in the setting", team: linearTeam{visibility: "public", members: []string{email}}, noEntry: true},
		{name: "private team without membership", team: linearTeam{visibility: "private"}},
		{name: "restricted team without membership", team: linearTeam{visibility: "restricted"}},
		{name: "guest on a public team", team: linearTeam{visibility: "public"}, guest: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o := incomingOptions{linear: true}
			if tt.noEntry {
				o.linearUsers = map[string]string{}
			}
			e := newIncomingEnv(t, o)
			proj := e.project("web", e.workflow("wf", "work").Id)
			e.linear.teams = map[string]linearTeam{"team-1": tt.team}
			e.linear.guests = map[string]bool{email: tt.guest}
			rec := e.do(http.MethodPost, "/sources", map[string]any{"kind": "linear", "name": "Eng", "team_id": "team-1", "project_id": proj.Id})
			if tt.allowed {
				decode[gen.Source](t, rec, http.StatusCreated)
				return
			}
			expectField(t, expectProblem(t, rec, http.StatusBadRequest, gen.ValidationFailed), "team_id", gen.NotReadable)
		})
	}
}

func TestIncomingAccessThatCannotBeChecked(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{github: true})
	proj := e.project("web", e.workflow("wf", "work").Id)
	e.stub.SetPermission("example/web", "tester", githubstub.AppPermission{Status: http.StatusInternalServerError})
	p := expectProblem(t, e.do(http.MethodPost, "/sources", map[string]any{
		"kind": "github", "name": "Web", "repository": "example/web", "project_id": proj.Id,
	}), http.StatusConflict, gen.InvalidState)
	if p.Detail == nil || *p.Detail != "The read access could not be checked. Try again later" {
		t.Errorf("problem = %+v", p)
	}
	if n := e.count("sources"); n != 0 {
		t.Errorf("%d sources, want none", n)
	}
}

// Switching a source on and moving it need access. Another change asks nobody.
func TestIncomingSourceChangeNeedsReadAccess(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{github: true})
	src, _ := e.githubSource()
	path := "/sources/" + src.Id.String()
	e.stub.SetPermission("example/web", "tester", githubstub.AppPermission{Permission: "none", UserID: 1})
	e.stub.SetPermission("example/secret", "tester", githubstub.AppPermission{Permission: "none", UserID: 1})

	// Switching off and renaming work without access.
	decode[gen.Source](t, e.do(http.MethodPatch, path, map[string]any{"name": "Renamed"}), http.StatusOK)
	decode[gen.Source](t, e.do(http.MethodPatch, path, map[string]any{"enabled": false}), http.StatusOK)
	decode[gen.Source](t, e.do(http.MethodPatch, path, map[string]any{"name": "Again", "repository": "Example/Web"}), http.StatusOK)
	for _, change := range []map[string]any{{"enabled": true}, {"repository": "example/secret"}} {
		p := expectProblem(t, e.do(http.MethodPatch, path, change), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "repository", gen.NotReadable)
	}
	got := decode[gen.Source](t, e.do(http.MethodGet, path, nil), http.StatusOK)
	if got.Enabled || *got.Repository != "example/web" || got.Name != "Again" {
		t.Errorf("source = %+v", got)
	}
}

func (e *incomingEnv) enabled(source uuid.UUID) bool {
	e.t.Helper()
	var on bool
	if err := e.pool.QueryRow(e.t.Context(), `SELECT enabled FROM sources WHERE id = $1`, source).Scan(&on); err != nil {
		e.t.Fatal(err)
	}
	return on
}

// The reconcile job switches off the source of an owner who lost access, and
// only that one. A check that cannot run leaves the source on.
func TestIncomingReconcileChecksTheOwner(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		lose   func(*incomingEnv)
		regain func(*incomingEnv)
		off    bool
	}{
		{
			name: "no read access", off: true,
			lose: func(e *incomingEnv) {
				e.stub.SetPermission("example/web", "tester", githubstub.AppPermission{Permission: "none", UserID: 1})
			},
			regain: func(e *incomingEnv) {
				e.stub.SetPermission("example/web", "tester", githubstub.AppPermission{Permission: "read", UserID: 1})
			},
		},
		{
			name: "may no longer sign in", off: true,
			lose:   func(e *incomingEnv) { e.refused.Store("tester", true) },
			regain: func(e *incomingEnv) { e.refused.Delete("tester") },
		},
		{
			name: "GitHub fails",
			lose: func(e *incomingEnv) {
				e.stub.SetPermission("example/web", "tester", githubstub.AppPermission{Status: http.StatusInternalServerError})
			},
		},
		{
			name: "the App is not installed",
			lose: func(e *incomingEnv) { e.stub.SetInstalled("example/web", false) },
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := newIncomingEnv(t, incomingOptions{github: true})
			src, proj := a.githubSource()
			b := a.second()
			other := decode[gen.Source](t, b.do(http.MethodPost, "/sources", map[string]any{
				"kind": "github", "name": "API", "repository": "example/api", "project_id": proj.Id,
			}), http.StatusCreated)
			a.stub.SetIssues("example/web", githubstub.AppIssue{NodeID: "I_web", Number: 1, Title: "web", Author: "octocat", UpdatedAt: time.Now()})
			a.stub.SetIssues("example/api", githubstub.AppIssue{NodeID: "I_api", Number: 2, Title: "api", Author: "octocat", UpdatedAt: time.Now()})
			tt.lose(a)

			a.svc.Reconcile(t.Context())

			if got := a.enabled(src.Id); got == tt.off {
				t.Errorf("enabled = %v after the loss", got)
			}
			if !a.enabled(other.Id) {
				t.Error("the source of the other person must stay on")
			}
			if got := a.items("").Items; len(got) != 0 {
				t.Errorf("items of a source that was not listed = %+v", got)
			}
			if got := b.items("").Items; len(got) != 1 {
				t.Errorf("items of the other person = %+v, want 1", got)
			}
			if tt.regain == nil {
				return
			}
			tt.regain(a)
			decode[gen.Source](t, a.do(http.MethodPatch, "/sources/"+src.Id.String(), map[string]any{"enabled": true}), http.StatusOK)
		})
	}
}

// A run of the source of one person creates nothing for another, who has a
// source for the same repository that cannot be checked right now.
func TestIncomingReconcileFeedsOnlyTheOwner(t *testing.T) {
	t.Parallel()
	a := newIncomingEnv(t, incomingOptions{github: true})
	_, _ = a.githubSource()
	b := a.second()
	decode[gen.Source](t, b.do(http.MethodPost, "/sources", map[string]any{"kind": "github", "name": "Web", "repository": "example/web"}), http.StatusCreated)
	a.stub.SetPermission("example/web", "hubot", githubstub.AppPermission{Status: http.StatusInternalServerError})
	a.stub.SetIssues("example/web", githubstub.AppIssue{NodeID: "I_web", Number: 1, Title: "web", Author: "octocat", UpdatedAt: time.Now()})

	a.svc.Reconcile(t.Context())

	if mine, theirs := a.items("").Items, b.items("").Items; len(mine) != 1 || len(theirs) != 0 {
		t.Errorf("items = %d and %d, want 1 and 0", len(mine), len(theirs))
	}
}

func TestIncomingIssueChangesRepository(t *testing.T) {
	t.Parallel()
	a := newIncomingEnv(t, incomingOptions{github: true})
	_, proj := a.githubSource("go")
	b := a.second()
	decode[gen.Source](t, b.do(http.MethodPost, "/sources", map[string]any{
		"kind": "github", "name": "API", "repository": "example/api", "project_id": proj.Id,
	}), http.StatusCreated)
	if rec := a.githubHook("issues", "opened"); rec.Code != http.StatusNoContent {
		t.Fatalf("hook = %d: %s", rec.Code, rec.Body)
	}
	before := a.items("waiting").Items
	if len(before) != 1 {
		t.Fatalf("waiting items = %+v", before)
	}
	a.stub.SetInstalled("example/web", false)
	a.svc.Reconcile(t.Context())

	send := func(action string) {
		t.Helper()
		body, err := json.Marshal(map[string]any{
			"action": action, "repository": map[string]string{"full_name": "example/api"},
			"issue": map[string]any{
				"node_id": "I_node1", "number": 45, "html_url": "https://github.com/example/api/issues/45",
				"title": "New title", "body": "New body", "state": "open", "user": map[string]string{"login": "hubot"},
				"labels": []map[string]string{{"name": "go"}},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		rec := a.hook("github", body, map[string]string{"X-GitHub-Event": "issues", "X-Hub-Signature-256": "sha256=" + mac(githubSecret, body)})
		if rec.Code != http.StatusNoContent {
			t.Fatalf("hook = %d: %s", rec.Code, rec.Body)
		}
	}
	send("edited")
	b.wantIssueText("New title", "New body")
	if diff := cmp.Diff(before, a.items("").Items); diff != "" {
		t.Errorf("after edit (-want +got):\n%s", diff)
	}

	changes := a.bus.Subscribe(t.Context())
	send("closed")
	before[0].State = "ignored"
	if diff := cmp.Diff(before, a.items("").Items, cmpopts.IgnoreFields(gen.IncomingItem{}, "UpdatedAt")); diff != "" {
		t.Errorf("after close (-want +got):\n%s", diff)
	}
	other := b.items("ignored").Items
	if len(other) != 1 {
		t.Fatalf("ignored items of the second person = %+v", other)
	}
	owners := map[uuid.UUID]uuid.UUID{before[0].Id: a.user.ID, other[0].Id: b.user.ID}
	for range len(owners) {
		select {
		case event := <-changes:
			owner, ok := owners[event.ID]
			delete(owners, event.ID)
			if !ok || event.Kind != events.KindIncoming || event.UserID == nil || *event.UserID != owner {
				t.Errorf("event = %+v, want incoming for %s", event, owner)
			}
		default:
			t.Fatal("missing incoming event")
		}
	}
}

func TestIncomingGitHubConfirmationExpiresPerPerson(t *testing.T) {
	t.Parallel()
	clock := newClock()
	now := clock.Now
	a := newIncomingEnv(t, incomingOptions{github: true, now: now})
	src, _ := a.githubSource("go")
	clock.Advance(time.Minute)
	b := a.second()
	body := map[string]any{"kind": "github", "name": "Web", "repository": "example/web"}
	decode[gen.Source](t, b.do(http.MethodPost, "/sources", body), http.StatusCreated)
	clock.Advance(9*time.Minute - time.Nanosecond)
	a.stub.SetPermission("example/web", "tester", githubstub.AppPermission{Status: 429})
	expectProblem(t, a.do(http.MethodPost, "/sources", body), http.StatusConflict, gen.InvalidState)
	if rec := a.githubHook("issues", "opened"); rec.Code != 204 {
		t.Fatalf("open: %d", rec.Code)
	}
	before := a.items("").Items
	if len(before) != 1 || before[0].State != "waiting" {
		t.Fatalf("before cutoff: %+v", before)
	}
	clock.Advance(time.Nanosecond)
	a.svc.Reconcile(t.Context())
	if !a.enabled(src.Id) {
		t.Fatal("temporary failure disabled the source")
	}
	for _, id := range []string{"I_node1", "I_new"} {
		if rec := a.githubHookOf("issues", "labeled", id, "hubot", "go"); rec.Code != 204 {
			t.Fatalf("label: %d", rec.Code)
		}
	}
	if diff := cmp.Diff(before, a.items("").Items); diff != "" {
		t.Errorf("expired owner (-before +after): %s", diff)
	}
	if n := a.count("tasks"); n != 0 {
		t.Errorf("started %d tasks after expiry", n)
	}
	if got := b.items("").Items; len(got) != 2 || got[0].Author != "hubot" || got[1].Author != "hubot" {
		t.Errorf("confirmed owner: %+v", got)
	}
	clock.Advance(time.Minute)
	a.stub.SetPermission("example/web", "tester", githubstub.AppPermission{Permission: "read", UserID: 1})
	a.stub.SetIssues("example/web", githubstub.AppIssue{NodeID: "I_new", Number: 13, Title: "recovered", Author: "hubot", Labels: []string{"go"}, UpdatedAt: now()})
	a.svc.Reconcile(t.Context())
	if len(a.items("").Items) != 2 || a.count("tasks") != 1 {
		t.Error("did not recover the open issue and start it once")
	}
}

func TestIncomingGitHubConfirmationAfterRestart(t *testing.T) {
	t.Parallel()
	a := newIncomingEnv(t, incomingOptions{github: true})
	_, _ = a.githubSource()
	adapter, ok := a.svc.Adapter(incoming.KindGitHub)
	if !ok {
		t.Fatal("missing adapter")
	}
	restarted := incoming.New(incoming.Options{Engine: a.env.svc, Adapters: []incoming.Adapter{adapter}})
	issues := []incoming.Issue{{SourceKey: "example/web", ExternalID: "I_after", Open: true, Title: "After restart", NumberLabel: "#1", URL: "https://github.com/example/web/issues/1"}}
	deliver := func(want int) {
		t.Helper()
		if err := restarted.Ingest(t.Context(), incoming.KindGitHub, issues); err != nil {
			t.Fatal(err)
		}
		if n := a.count("incoming_items"); n != want {
			t.Fatalf("items %d, want %d", n, want)
		}
	}
	deliver(0)
	restarted.Reconcile(t.Context())
	deliver(1)
	a.exec("UPDATE users SET github_id = 999 WHERE id = $1", a.user.ID)
	issues[0].ExternalID = "I_other"
	deliver(1)
}

// After a rename the old source keeps its items and can never be confirmed
// again. The source of the new name must go on without it.
func TestIncomingPausedSourceLeavesOtherPollsAlone(t *testing.T) {
	t.Parallel()
	clock := newClock()
	e := newIncomingEnv(t, incomingOptions{github: true, now: clock.Now})
	old, project := e.githubSource()
	if rec := e.githubHookOf("issues", "opened", "I_shared", "octocat"); rec.Code != http.StatusNoContent {
		t.Fatalf("hook = %d: %s", rec.Code, rec.Body)
	}
	renamed := decode[gen.Source](t, e.do(http.MethodPost, "/sources", map[string]any{
		"kind": "github", "name": "api", "repository": "example/api", "project_id": project.Id, "start_labels": []string{"go"},
	}), http.StatusCreated)
	started := githubstub.AppIssue{NodeID: "I_started", Number: 2, Title: "Started", Author: "octocat", Labels: []string{"go"}, UpdatedAt: clock.Now()}
	e.stub.SetIssues("example/api", started)
	e.svc.Reconcile(t.Context())
	eventually(t, "the first comment", func() bool {
		var n int
		if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM incoming_items WHERE reported_status = 'started'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	})
	source := func(id uuid.UUID) gen.Source {
		t.Helper()
		return decode[gen.Source](t, e.do(http.MethodGet, "/sources/"+id.String(), nil), http.StatusOK)
	}
	item := func() (out string) {
		t.Helper()
		if err := e.pool.QueryRow(t.Context(), `SELECT to_jsonb(i)::text FROM incoming_items i WHERE external_id = 'I_shared'`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	oldBefore, newBefore, itemBefore := source(old.Id), source(renamed.Id), item()
	if oldBefore.ReconciledAt == nil || newBefore.ReconciledAt == nil {
		t.Fatal("missing cursor")
	}

	e.stub.SetInstalled("example/web", false)
	clock.Advance(incoming.ReconcileInterval)
	e.stub.SetIssues("example/api",
		githubstub.AppIssue{NodeID: "I_shared", Number: 1, Title: "Changed", Author: "octocat", Labels: []string{"go"}, UpdatedAt: clock.Now()},
		githubstub.AppIssue{NodeID: "I_new", Number: 3, Title: "New", Author: "octocat", UpdatedAt: clock.Now()},
	)
	// The change is not announced, so only the poll can report it.
	e.exec(`UPDATE tasks SET state = 'canceled'`)
	e.svc.Reconcile(t.Context())

	if got := source(renamed.Id); got.ReconciledAt == nil || !got.ReconciledAt.After(*newBefore.ReconciledAt) {
		t.Errorf("cursor of the new source = %v, want later than %v", got.ReconciledAt, newBefore.ReconciledAt)
	}
	if got := source(old.Id); !got.Enabled || got.ReconciledAt == nil || !got.ReconciledAt.Equal(*oldBefore.ReconciledAt) {
		t.Errorf("old source = %+v, want it enabled with its old cursor", got)
	}
	if got := item(); got != itemBefore {
		t.Errorf("item of the old source = %s, want %s", got, itemBefore)
	}
	if n := e.count("incoming_items"); n != 3 {
		t.Errorf("%d items, want 3", n)
	}
	eventually(t, "the pending report", func() bool {
		c := e.stub.Comments()
		return len(c) == 1 && c[0].Edits == 1 && strings.Contains(c[0].Body, "canceled")
	})
}
