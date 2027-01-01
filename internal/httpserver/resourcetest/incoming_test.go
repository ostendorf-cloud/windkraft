// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/githubapp"
	"github.com/ostendorf-cloud/windkraft/internal/githubstub"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/incoming"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

const (
	githubSecret = "gh-secret"
	linearSecret = "lin-secret"
	personalTok  = token.PersonalPrefix + "0123456789abcdef0123456789abcdef0123456789a"
)

// tokenAuth accepts one fixed API token as the test user.
type tokenAuth struct{ user auth.User }

func (t tokenAuth) CheckToken(ctx context.Context, value string) error {
	_, _, err := t.AuthenticateToken(ctx, value)
	return err
}

func (t tokenAuth) AuthenticateToken(_ context.Context, v string) (auth.User, auth.APIToken, error) {
	if v != personalTok {
		return auth.User{}, auth.APIToken{}, auth.ErrUnauthenticated
	}
	return t.user, auth.APIToken{ID: uuid.New(), Access: "full"}, nil
}

// linearFake is a small GraphQL server of Linear.
type linearFake struct {
	mu       sync.Mutex
	issues   []map[string]any
	comments map[string]string
	edits    int
	creates  int
	// teams overrides the default, a public team without members. guests are
	// the emails of users who may not access public teams.
	teams  map[string]linearTeam
	guests map[string]bool
}

type linearTeam struct {
	visibility string
	members    []string
}

// access answers the query of the read access: every email is a user with the
// same ID as the email.
func (l *linearFake) access(team, email string) map[string]any {
	t, ok := l.teams[team]
	if !ok {
		t = linearTeam{visibility: "public"}
	}
	members := []map[string]string{}
	if slices.Contains(t.members, email) {
		members = append(members, map[string]string{"id": email})
	}
	return map[string]any{
		"teams": map[string]any{"nodes": []map[string]any{{"id": team, "visibility": t.visibility, "members": map[string]any{"nodes": members}}}},
		"users": map[string]any{"nodes": []map[string]any{{"id": email, "canAccessAnyPublicTeam": !l.guests[email]}}},
	}
}

func (l *linearFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	l.mu.Lock()
	defer l.mu.Unlock()
	if r.Header.Get("Authorization") != "lin_key" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var data map[string]any
	switch {
	case strings.Contains(in.Query, "canAccessAnyPublicTeam"):
		data = l.access(fmt.Sprint(in.Variables["team"]), fmt.Sprint(in.Variables["email"]))
	case strings.Contains(in.Query, "commentCreate"):
		l.creates++
		id := fmt.Sprintf("c%d", l.creates)
		l.comments[id] = fmt.Sprint(in.Variables["body"])
		data = map[string]any{"commentCreate": map[string]any{"success": true, "comment": map[string]any{"id": id}}}
	case strings.Contains(in.Query, "commentUpdate"):
		l.edits++
		l.comments[fmt.Sprint(in.Variables["id"])] = fmt.Sprint(in.Variables["body"])
		data = map[string]any{"commentUpdate": map[string]any{"success": true}}
	default:
		data = map[string]any{"issues": map[string]any{"nodes": l.issues, "pageInfo": map[string]any{"hasNextPage": false}}}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

// incomingEnv is a server with the sources on, against stubs of GitHub and Linear.
type incomingEnv struct {
	*env
	svc    *incoming.Service
	stub   *githubstub.Stub
	linear *linearFake
	// refused are the logins that may no longer sign in.
	refused *sync.Map
}

type incomingOptions struct {
	github, linear bool
	onList         func(http.ResponseWriter) bool
	// lostCreate answers every new comment with this status after it is stored.
	lostCreate int
	now        func() time.Time
	// linearUsers replaces the default map of LINEAR_USERS.
	linearUsers map[string]string
}

func newIncomingEnv(t *testing.T, o incomingOptions) *incomingEnv {
	t.Helper()
	pool, err := db.Connect(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	user := auth.User{ID: uuid.New(), Login: "tester"}
	e := &env{t: t, pool: pool, user: user}
	e.exec(`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES ($1, 1, 'tester', 'https://example.com/a.png', now(), now())`, user.ID)
	bus := events.NewMemory()
	logs := &testutil.LogBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	eng := engine.NewService(engine.Options{Pool: pool, Bus: bus, Logger: logger, AppURL: origin})

	stub := githubstub.New(githubstub.Config{User: githubstub.User{ID: 1, Login: "tester"}})
	github := stub.Handler()
	ghServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o.onList != nil && strings.HasSuffix(r.URL.Path, "/issues") && o.onList(w) {
			return
		}
		if o.lostCreate != 0 && r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/comments") {
			github.ServeHTTP(httptest.NewRecorder(), r)
			w.WriteHeader(o.lostCreate)
			return
		}
		github.ServeHTTP(w, r)
	}))
	t.Cleanup(ghServer.Close)
	linear := &linearFake{comments: map[string]string{}}
	linServer := httptest.NewServer(linear)
	t.Cleanup(linServer.Close)

	var adapters []incoming.Adapter
	if o.github {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatalf("key: %v", err)
		}
		stub.SetApp("77", &key.PublicKey)
		adapters = append(adapters, incoming.NewGitHub(incoming.GitHubOptions{WebhookSecret: githubSecret, Client: githubapp.New(githubapp.Options{AppID: "77", Key: key, APIURL: ghServer.URL, HTTP: ghServer.Client(), Now: o.now})}))
	}
	if o.linear {
		users := o.linearUsers
		if users == nil {
			users = map[string]string{"tester": "tester@example.com", "hubot": "hubot@example.com"}
		}
		adapters = append(adapters, incoming.NewLinear(incoming.LinearOptions{
			APIKey: "lin_key", WebhookSecret: linearSecret, APIURL: linServer.URL, Client: linServer.Client(),
			Users: users,
		}))
	}
	refused := &sync.Map{}
	svc := incoming.New(incoming.Options{
		Engine: eng, Adapters: adapters, Now: o.now, Logger: logger, Backoff: []time.Duration{time.Millisecond, time.Millisecond},
		Allowed: func(_ int64, login string) bool { _, no := refused.Load(login); return !no },
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { svc.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	api, err := httpserver.NewAPI(pool, nil, logger, eng, httpserver.WithIncoming(svc, pool))
	if err != nil {
		t.Fatalf("NewAPI: %v", err)
	}
	h, err := httpserver.New(httpserver.Options{
		Logger: logger, Metrics: httpserver.NewMetrics(), Database: pool, AllowedOrigins: []string{origin}, AllowedHosts: []string{host},
		API: api, Events: bus, Sessions: allowAll{user: user}, Tokens: tokenAuth{user: user}, Incoming: svc, Orchestrator: api.Orchestrator(),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	e.h, e.logs, e.svc, e.bus, e.api, e.logger = h, logs, eng, bus, api, logger
	return &incomingEnv{env: e, svc: svc, stub: stub, linear: linear, refused: refused}
}

// second signs in another person on the same server.
func (e *incomingEnv) second() *incomingEnv {
	e.t.Helper()
	user := auth.User{ID: uuid.New(), Login: "hubot"}
	e.exec(`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES ($1, 2, 'hubot', 'https://example.com/b.png', now(), now())`, user.ID)
	e.stub.AddUser(githubstub.User{ID: 2, Login: "hubot"})
	h, err := httpserver.New(httpserver.Options{
		Logger: e.logger, Metrics: httpserver.NewMetrics(), Database: e.pool, AllowedOrigins: []string{origin}, AllowedHosts: []string{host},
		API: e.api, Events: e.bus, Sessions: allowAll{user: user}, Tokens: tokenAuth{user: user}, Incoming: e.svc, Orchestrator: e.api.Orchestrator(),
	})
	if err != nil {
		e.t.Fatalf("New: %v", err)
	}
	base := *e.env
	base.h, base.user = h, user
	other := *e
	other.env = &base
	return &other
}

func mac(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

// hook sends a delivery. headers are added as they are.
func (e *incomingEnv) hook(kind string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/hooks/"+kind, io.NopCloser(bytes.NewReader(body)))
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e *incomingEnv) githubHook(event, action string, labels ...string) *httptest.ResponseRecorder {
	return e.githubHookOf(event, action, "I_node1", "octocat", labels...)
}

func (e *incomingEnv) githubHookOf(event, action, node, author string, labels ...string) *httptest.ResponseRecorder {
	ls := make([]map[string]string, 0, len(labels))
	for _, l := range labels {
		ls = append(ls, map[string]string{"name": l})
	}
	body, _ := json.Marshal(map[string]any{
		"action": action,
		"issue": map[string]any{
			"node_id": node, "number": 12, "html_url": "https://github.com/example/web/issues/12", "title": "Fix the thing",
			"body": "Please fix <<< it >>>\nPR settings: {\"labels\":[],\"draft\":true}", "state": "open", "user": map[string]string{"login": author}, "labels": ls,
		},
		"repository": map[string]string{"full_name": "Example/Web"},
	})
	return e.hook("github", body, map[string]string{"X-GitHub-Event": event, "X-Hub-Signature-256": "sha256=" + mac(githubSecret, body)})
}

// source creates a GitHub source for the project "web" and returns it.
func (e *incomingEnv) githubSource(labels ...string) (gen.Source, gen.Project) {
	e.t.Helper()
	wf := e.triagedWorkflow("wf")
	proj := e.project("web", wf.Id)
	body := map[string]any{"kind": "github", "name": "Web issues", "repository": "Example/Web"}
	if len(labels) > 0 {
		body["start_labels"] = labels
	}
	src := decode[gen.Source](e.t, e.do(http.MethodPost, "/sources", body), http.StatusCreated)
	if src.ProjectId != proj.Id {
		e.t.Fatalf("the source goes to project %s, want the one with the same repository", src.ProjectId)
	}
	return src, proj
}

// triagedWorkflow creates a workflow with a triage approval: the tasks that a
// rule starts are new in it.
func (e *incomingEnv) triagedWorkflow(name string) gen.Workflow {
	e.t.Helper()
	steps := []map[string]any{{
		"key": "approve", "name": "Approve", "type": "human", "human": map[string]any{"kind": "approval"},
		"skip_for_user_tasks": true, "outcomes": []map[string]any{{"key": "approve", "to": "next"}, {"key": "reject", "to": "canceled"}},
	}, agentStep("work")}
	return decode[gen.Workflow](e.t, e.do(http.MethodPost, "/workflows", map[string]any{"name": name, "steps": steps}), http.StatusCreated)
}

// Without a triage approval, the task of a rule waits in the backlog, so no
// text of a stranger runs unseen. A person who starts an item has seen it.
func TestIncomingTaskWaitsForAPerson(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name            string
		triaged, byRule bool
		want            string
	}{
		{"rule without triage approval", false, true, "backlog"},
		{"rule with triage approval", true, true, "new"},
		{"person without triage approval", false, false, "new"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newIncomingEnv(t, incomingOptions{github: true})
			wf := e.workflow("wf", "work")
			if tt.triaged {
				wf = e.triagedWorkflow("triaged")
			}
			e.project("web", wf.Id)
			decode[gen.Source](t, e.do(http.MethodPost, "/sources", map[string]any{
				"kind": "github", "name": "Web issues", "repository": "example/web", "start_labels": []string{"windkraft"},
			}), http.StatusCreated)

			if tt.byRule {
				e.githubHook("issues", "opened", "windkraft")
			} else {
				e.githubHook("issues", "opened")
				items := e.items("waiting").Items
				if len(items) != 1 {
					t.Fatalf("%d waiting items, want 1", len(items))
				}
				decode[gen.IncomingItem](t, e.do(http.MethodPost, "/incoming/"+items[0].Id.String()+"/accept", nil), http.StatusOK)
			}

			var captured bool
			if err := e.pool.QueryRow(t.Context(), "SELECT EXISTS (SELECT 1 FROM task_publications WHERE evidence->'Creator' <> 'null'::jsonb)").Scan(&captured); err != nil || captured {
				t.Fatalf("incoming creator settings = %t, %v", captured, err)
			}
			var state string
			if err := e.pool.QueryRow(t.Context(), `SELECT state FROM tasks`).Scan(&state); err != nil {
				t.Fatalf("one task expected: %v", err)
			}
			if state != tt.want {
				t.Errorf("state = %s, want %s", state, tt.want)
			}
		})
	}
}

func (e *incomingEnv) items(state string) gen.IncomingItemList {
	e.t.Helper()
	path := "/incoming"
	if state != "" {
		path += "?state=" + state
	}
	return decode[gen.IncomingItemList](e.t, e.do(http.MethodGet, path, nil), http.StatusOK)
}

func (e *incomingEnv) count(table string) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		e.t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestIncomingWebhookCreatesOneWaitingItem(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{github: true})
	src, _ := e.githubSource()

	for range 2 {
		if rec := e.githubHook("issues", "opened"); rec.Code != http.StatusNoContent {
			t.Fatalf("hook = %d: %s", rec.Code, rec.Body)
		}
	}
	// The reconcile job lists the same issue.
	e.stub.SetIssues("example/web", githubstub.AppIssue{NodeID: "I_node1", Number: 12, Title: "Fix the thing (edited)", Author: "octocat", UpdatedAt: time.Now()},
		githubstub.AppIssue{NodeID: "PR_1", Number: 13, Title: "a pull request", PullRequest: true, UpdatedAt: time.Now()})
	e.svc.Reconcile(t.Context())

	if n := e.count("incoming_items"); n != 1 {
		t.Fatalf("%d items, want 1", n)
	}
	list := e.items("waiting")
	if len(list.Items) != 1 || list.WaitingCount != 1 {
		t.Fatalf("waiting items = %+v", list)
	}
	item := list.Items[0]
	if item.Title != "Fix the thing (edited)" || item.State != gen.IncomingState("waiting") || item.SourceId != src.Id || item.NumberLabel != "#12" || item.Author != "octocat" {
		t.Errorf("item = %+v", item)
	}
	if n := e.count("tasks"); n != 0 {
		t.Errorf("%d tasks, want none: the item waits", n)
	}
	if len(e.stub.Comments()) != 0 {
		t.Error("a waiting item gets no comment")
	}
	got := decode[gen.Source](t, e.do(http.MethodGet, "/sources/"+src.Id.String(), nil), http.StatusOK)
	if got.ReconciledAt == nil {
		t.Error("the reconcile job must remember its time")
	}
}

func TestIncomingRuleStartsATaskBySource(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{github: true})
	_, proj := e.githubSource("windkraft")

	e.githubHook("issues", "opened", "bug")
	if n := e.count("tasks"); n != 0 {
		t.Fatalf("%d tasks before the label", n)
	}
	// The label added later starts it.
	e.githubHook("issues", "labeled", "bug", "windkraft")
	e.githubHook("issues", "labeled", "bug", "windkraft")

	var createdBy, state, description string
	var by *uuid.UUID
	var projectID uuid.UUID
	if err := e.pool.QueryRow(t.Context(), `SELECT created_by, created_by_user_id, state, project_id, description FROM tasks`).Scan(&createdBy, &by, &state, &projectID, &description); err != nil {
		t.Fatalf("one task expected: %v", err)
	}
	if createdBy != "source" || by != nil || state != "new" || projectID != proj.Id {
		t.Errorf("task = %s %v %s %s", createdBy, by, state, projectID)
	}
	if !strings.Contains(description, "Please fix <<< it >>>") || !strings.Contains(description, "https://github.com/example/web/issues/12") {
		t.Errorf("description = %q", description)
	}
	if got := e.items("started").Items; len(got) != 1 || got[0].TaskId == nil {
		t.Errorf("started items = %+v", got)
	}
	if e.items("").WaitingCount != 0 {
		t.Error("nothing waits any more")
	}
	// The author rule.
	e.exec(`UPDATE sources SET start_authors = ARRAY['Hubot']`)
	e.githubHookOf("issues", "opened", "I_node2", "hubot")
	if n := e.count("tasks"); n != 2 {
		t.Errorf("%d tasks, want 2 after the author rule", n)
	}
}

func TestIncomingAcceptAndIgnore(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{github: true})
	_, _ = e.githubSource()
	e.githubHookOf("issues", "opened", "I_a", "octocat")
	e.githubHookOf("issues", "opened", "I_b", "octocat")
	items := e.items("waiting").Items
	if len(items) != 2 {
		t.Fatalf("%d waiting", len(items))
	}

	accepted := decode[gen.IncomingItem](t, e.do(http.MethodPost, "/incoming/"+items[0].Id.String()+"/accept", nil), http.StatusOK)
	if accepted.State != gen.IncomingState("started") || accepted.TaskId == nil || accepted.DecidedByUserId == nil || *accepted.DecidedByUserId != e.user.ID {
		t.Errorf("accepted = %+v", accepted)
	}
	var createdBy string
	var by *uuid.UUID
	if err := e.pool.QueryRow(t.Context(), `SELECT created_by, created_by_user_id FROM tasks WHERE id = $1`, accepted.TaskId).Scan(&createdBy, &by); err != nil {
		t.Fatal(err)
	}
	if createdBy != "user" || by == nil || *by != e.user.ID {
		t.Errorf("task creator = %s %v", createdBy, by)
	}
	ignored := decode[gen.IncomingItem](t, e.do(http.MethodPost, "/incoming/"+items[1].Id.String()+"/ignore", nil), http.StatusOK)
	if ignored.State != gen.IncomingState("ignored") {
		t.Errorf("ignored = %+v", ignored)
	}
	for _, id := range []uuid.UUID{items[0].Id, items[1].Id} {
		expectProblem(t, e.do(http.MethodPost, "/incoming/"+id.String()+"/accept", nil), http.StatusConflict, gen.InvalidState)
	}
	expectProblem(t, e.do(http.MethodPost, "/incoming/"+uuid.NewString()+"/ignore", nil), http.StatusNotFound, gen.NotFound)
}

func TestIncomingAPITokenCannotDecide(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{github: true})
	_, _ = e.githubSource()
	e.githubHook("issues", "opened")
	id := e.items("").Items[0].Id

	for _, action := range []string{"accept", "ignore"} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/incoming/"+id.String()+"/"+action, nil)
		req.Host = host
		req.Header.Set("Authorization", "Bearer "+personalTok)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		p := expectProblem(t, rec, http.StatusForbidden, gen.SessionRequired)
		if want := "Sign in with the web app to decide about an incoming item"; p.Title != want {
			t.Errorf("%s: title = %q, want %q", action, p.Title, want)
		}
	}
	if n := e.count("tasks"); n != 0 {
		t.Errorf("%d tasks, want none", n)
	}
	// A token may read.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/incoming", nil)
	req.Host = host
	req.Header.Set("Authorization", "Bearer "+personalTok)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	decode[gen.IncomingItemList](t, rec, http.StatusOK)
}

func TestIncomingClosedIssueIgnoresAWaitingItem(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{github: true})
	_, _ = e.githubSource("windkraft")
	e.githubHook("issues", "opened")
	e.githubHookOf("issues", "opened", "I_started", "x", "windkraft")
	e.githubHook("issues", "closed")
	// A closed issue of a started item changes nothing.
	e.githubHookOf("issues", "closed", "I_started", "x", "windkraft")
	// A closed issue we never saw is not kept.
	e.githubHookOf("issues", "closed", "I_unknown", "x")

	if got := e.items("ignored").Items; len(got) != 1 || got[0].DecidedByUserId != nil {
		t.Errorf("ignored = %+v", got)
	}
	if got := e.items("started").Items; len(got) != 1 {
		t.Errorf("started = %+v", got)
	}
	if n := e.count("incoming_items"); n != 2 {
		t.Errorf("%d items, want 2", n)
	}
}

func TestIncomingHookRefusals(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{github: true})
	_, _ = e.githubSource()

	body := []byte(`{"action":"opened"}`)
	expectProblem(t, e.hook("github", body, map[string]string{"X-GitHub-Event": "issues", "X-Hub-Signature-256": "sha256=" + mac("wrong", body)}), http.StatusUnauthorized, gen.Unauthenticated)
	expectProblem(t, e.hook("github", body, map[string]string{"X-GitHub-Event": "issues"}), http.StatusUnauthorized, gen.Unauthenticated)
	if n := e.count("incoming_items"); n != 0 {
		t.Errorf("%d items after a bad signature", n)
	}
	// Linear is off: its hook is not there.
	expectProblem(t, e.hook("linear", body, nil), http.StatusNotFound, gen.NotFound)
	// A ping and other events answer 204.
	ping := []byte(`{"zen":"x"}`)
	if rec := e.hook("github", ping, map[string]string{"X-GitHub-Event": "ping", "X-Hub-Signature-256": "sha256=" + mac(githubSecret, ping)}); rec.Code != http.StatusNoContent {
		t.Errorf("ping = %d", rec.Code)
	}
	if rec := e.githubHook("push", "opened"); rec.Code != http.StatusNoContent {
		t.Errorf("other event = %d", rec.Code)
	}
	// A body over 1 MiB.
	big := bytes.Repeat([]byte("a"), 1<<20+10)
	expectProblem(t, e.hook("github", big, map[string]string{"X-GitHub-Event": "issues", "X-Hub-Signature-256": "sha256=" + mac(githubSecret, big)}), http.StatusRequestEntityTooLarge, gen.PayloadTooLarge)
	// A repository without a source is ignored.
	if rec := e.githubHookOf("issues", "opened", "I_x", "x"); rec.Code != http.StatusNoContent {
		t.Errorf("unknown source = %d", rec.Code)
	}
	// The kind that is off is not offered.
	list := decode[gen.SourceList](t, e.do(http.MethodGet, "/sources", nil), http.StatusOK)
	if len(list.AvailableKinds) != 1 || list.AvailableKinds[0] != gen.SourceKind("github") {
		t.Errorf("available kinds = %v", list.AvailableKinds)
	}
	p := expectProblem(t, e.do(http.MethodPost, "/sources", map[string]any{"kind": "linear", "name": "x", "team_id": "t", "project_id": uuid.New()}), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "kind", gen.InvalidFormat)
}

func TestIncomingSourceCrud(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{github: true, linear: true})
	src, proj := e.githubSource("a")

	dup := expectProblem(t, e.do(http.MethodPost, "/sources", map[string]any{"kind": "github", "name": "again", "repository": "example/WEB"}), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, dup, "repository", gen.NotUnique)
	p := expectProblem(t, e.do(http.MethodPost, "/sources", map[string]any{"kind": "github", "name": "x", "repository": "example/none"}), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "project_id", gen.Required)
	p = expectProblem(t, e.do(http.MethodPost, "/sources", map[string]any{"kind": "github", "name": "x", "repository": "not a repo"}), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "repository", gen.InvalidFormat)

	lin := decode[gen.Source](t, e.do(http.MethodPost, "/sources", map[string]any{
		"kind": "linear", "name": "Eng", "team_id": "team-1", "linear_project_id": "proj-1", "project_id": proj.Id, "start_authors": []string{"a@example.com"},
	}), http.StatusCreated)
	if lin.TeamId == nil || *lin.TeamId != "team-1" || lin.LinearProjectId == nil || *lin.LinearProjectId != "proj-1" {
		t.Errorf("linear source = %+v", lin)
	}
	upd := decode[gen.Source](t, e.do(http.MethodPatch, "/sources/"+src.Id.String(), map[string]any{"name": "Renamed", "enabled": false, "start_labels": []string{"x", "X", " y "}}), http.StatusOK)
	if upd.Name != "Renamed" || upd.Enabled || len(upd.StartLabels) != 2 {
		t.Errorf("updated = %+v", upd)
	}
	// An empty linear_project_id takes the narrowing away, and leaving it out keeps it.
	kept := decode[gen.Source](t, e.do(http.MethodPatch, "/sources/"+lin.Id.String(), map[string]any{"name": "Eng 2"}), http.StatusOK)
	if kept.LinearProjectId == nil || *kept.LinearProjectId != "proj-1" {
		t.Errorf("project after a change without it = %v", kept.LinearProjectId)
	}
	cleared := decode[gen.Source](t, e.do(http.MethodPatch, "/sources/"+lin.Id.String(), map[string]any{"linear_project_id": ""}), http.StatusOK)
	if cleared.LinearProjectId != nil && *cleared.LinearProjectId != "" {
		t.Errorf("project after clearing = %q, want none", *cleared.LinearProjectId)
	}
	// A disabled source ignores deliveries.
	e.githubHook("issues", "opened")
	if n := e.count("incoming_items"); n != 0 {
		t.Errorf("%d items for a disabled source", n)
	}
	decode[gen.SourceList](t, e.do(http.MethodGet, "/sources", nil), http.StatusOK)
	e.exec(`UPDATE sources SET enabled = true WHERE id = $1`, src.Id)
	e.githubHook("issues", "opened")
	expectProblem(t, e.do(http.MethodDelete, "/sources/"+src.Id.String(), nil), http.StatusConflict, gen.Conflict)
	if rec := e.do(http.MethodDelete, "/sources/"+lin.Id.String(), nil); rec.Code != http.StatusNoContent {
		t.Errorf("delete = %d: %s", rec.Code, rec.Body)
	}
	expectProblem(t, e.do(http.MethodGet, "/sources/"+lin.Id.String(), nil), http.StatusNotFound, gen.NotFound)
}

func TestIncomingStatusCommentIsEditedInPlace(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{github: true})
	_, _ = e.githubSource("windkraft")
	// The first write fails once and is repeated.
	e.stub.FailCommentWrites(1)
	e.githubHook("issues", "opened", "windkraft")

	onlyComment := func(contains string) func() bool {
		return func() bool {
			c := e.stub.Comments()
			return len(c) == 1 && strings.Contains(c[0].Body, contains)
		}
	}
	eventually(t, "the first comment", onlyComment("started work"))
	if c := e.stub.Comments()[0]; c.Repo != "example/web" || c.Issue != 12 || !strings.Contains(c.Body, origin+"/tasks/") {
		t.Errorf("comment = %+v", c)
	}

	var taskID uuid.UUID
	if err := e.pool.QueryRow(t.Context(), `SELECT id FROM tasks`).Scan(&taskID); err != nil {
		t.Fatal(err)
	}
	change := func(sql string) {
		e.exec(sql, taskID)
		e.bus.Publish(events.Event{Kind: events.KindTask, ID: taskID, TaskID: &taskID})
	}
	change(`UPDATE tasks SET state = 'active', step_key = 'work', step_status = 'waiting_for_person' WHERE id = $1`)
	eventually(t, "waiting for a person", onlyComment("waiting for a person"))
	change(`UPDATE tasks SET step_status = 'running', pull_request_url = 'https://github.com/example/web/pull/99' WHERE id = $1`)
	eventually(t, "the pull request", onlyComment("https://github.com/example/web/pull/99"))
	change(`UPDATE tasks SET state = 'done', step_key = NULL, step_status = NULL WHERE id = $1`)
	eventually(t, "done", onlyComment("done"))

	c := e.stub.Comments()
	if len(c) != 1 || c[0].Edits != 3 {
		t.Errorf("comments = %+v, want one comment edited 3 times", c)
	}
	if strings.Contains(c[0].Body, "Fix the thing") || strings.Contains(c[0].Body, "Please fix") {
		t.Errorf("the comment holds the content of the task: %q", c[0].Body)
	}
	if e.stub.TokenMints() != 1 {
		t.Errorf("%d installation tokens, want 1: the token is cached", e.stub.TokenMints())
	}
}

// A gateway can lose the answer after GitHub stored the comment. Another try
// in the same run would leave a second comment.
func TestIncomingLostAnswerCreatesOneComment(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusBadGateway, http.StatusGatewayTimeout} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			e := newIncomingEnv(t, incomingOptions{github: true, lostCreate: status})
			_, _ = e.githubSource("windkraft")
			e.githubHook("issues", "opened", "windkraft")
			// The run logs its failure after its last attempt.
			eventually(t, "the end of the report", func() bool {
				return strings.Contains(e.logs.String(), "write the status comment failed")
			})
			if c := e.stub.Comments(); len(c) != 1 {
				t.Errorf("%d comments, want 1: %+v", len(c), c)
			}
			var pending int
			if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM incoming_items WHERE state = 'started' AND reported_status IS NULL`).Scan(&pending); err != nil {
				t.Fatal(err)
			}
			if pending != 1 {
				t.Errorf("%d pending reports, want 1", pending)
			}
		})
	}
}

func TestIncomingReconcileCatchesUpAReport(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{github: true})
	_, _ = e.githubSource("windkraft")
	e.githubHook("issues", "opened", "windkraft")
	eventually(t, "the first comment", func() bool { return len(e.stub.Comments()) == 1 })

	// The change is not announced: the event was lost.
	e.exec(`UPDATE tasks SET state = 'canceled'`)
	e.svc.Reconcile(t.Context())
	eventually(t, "canceled", func() bool {
		c := e.stub.Comments()
		return len(c) == 1 && strings.Contains(c[0].Body, "canceled")
	})
}

func TestIncomingLinear(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{linear: true})
	wf := e.triagedWorkflow("wf")
	proj := e.project("web", wf.Id)
	decode[gen.Source](t, e.do(http.MethodPost, "/sources", map[string]any{
		"kind": "linear", "name": "Eng", "team_id": "team-1", "project_id": proj.Id, "start_labels": []string{"windkraft"},
	}), http.StatusCreated)

	issue := map[string]any{
		"id": "lin-1", "identifier": "ENG-12", "number": 12, "title": "Linear thing", "description": "text", "url": "https://linear.app/x/issue/ENG-12",
		"teamId": "team-1", "state": map[string]any{"type": "started"}, "labels": []map[string]string{{"name": "windkraft"}}, "creator": map[string]string{"email": "a@example.com"},
	}
	send := func(ts time.Time, secret string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"action": "create", "type": "Issue", "data": issue, "webhookTimestamp": ts.UnixMilli()})
		return e.hook("linear", body, map[string]string{"Linear-Signature": mac(secret, body)})
	}
	expectProblem(t, send(time.Now(), "wrong"), http.StatusUnauthorized, gen.Unauthenticated)
	expectProblem(t, send(time.Now().Add(-5*time.Minute), linearSecret), http.StatusUnauthorized, gen.Unauthenticated)
	for range 2 {
		if rec := send(time.Now(), linearSecret); rec.Code != http.StatusNoContent {
			t.Fatalf("hook = %d: %s", rec.Code, rec.Body)
		}
	}
	// The reconcile job lists the same issue.
	e.linear.issues = []map[string]any{{
		"id": "lin-1", "identifier": "ENG-12", "number": 12, "title": "Linear thing", "description": "text", "url": "https://linear.app/x/issue/ENG-12",
		"team": map[string]string{"id": "team-1"}, "state": map[string]any{"type": "started"},
		"labels": map[string]any{"nodes": []map[string]string{{"name": "windkraft"}}}, "creator": map[string]string{"email": "a@example.com"},
	}}
	e.svc.Reconcile(t.Context())
	if n := e.count("incoming_items"); n != 1 {
		t.Fatalf("%d items, want 1", n)
	}
	if n := e.count("tasks"); n != 1 {
		t.Fatalf("%d tasks, want 1", n)
	}
	eventually(t, "the Linear comment", func() bool {
		e.linear.mu.Lock()
		defer e.linear.mu.Unlock()
		return e.linear.creates == 1 && strings.Contains(e.linear.comments["c1"], "started work")
	})
	var taskID uuid.UUID
	if err := e.pool.QueryRow(t.Context(), `SELECT id FROM tasks`).Scan(&taskID); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE tasks SET state = 'canceled' WHERE id = $1`, taskID)
	e.bus.Publish(events.Event{Kind: events.KindTask, ID: taskID, TaskID: &taskID})
	eventually(t, "the edit", func() bool {
		e.linear.mu.Lock()
		defer e.linear.mu.Unlock()
		return e.linear.edits == 1 && e.linear.creates == 1 && strings.Contains(e.linear.comments["c1"], "canceled")
	})
}

// A Linear issue of a project that has its own source goes to that source from
// the webhook and from the reconcile job of the team source alike: one item.
func TestIncomingLinearTwoSourcesOneItem(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{linear: true})
	wf := e.workflow("wf", "work")
	proj := e.project("web", wf.Id)
	for _, s := range []map[string]any{
		{"kind": "linear", "name": "Team", "team_id": "team-1", "project_id": proj.Id},
		{"kind": "linear", "name": "Project", "team_id": "team-1", "linear_project_id": "proj-1", "project_id": proj.Id},
	} {
		decode[gen.Source](t, e.do(http.MethodPost, "/sources", s), http.StatusCreated)
	}
	e.linear.issues = []map[string]any{{
		"id": "lin-1", "identifier": "ENG-12", "number": 12, "title": "In a project", "description": "text", "url": "https://linear.app/x/issue/ENG-12",
		"team": map[string]string{"id": "team-1"}, "project": map[string]string{"id": "proj-1"}, "state": map[string]any{"type": "started"},
	}}
	issue := map[string]any{
		"id": "lin-1", "identifier": "ENG-12", "number": 12, "title": "In a project", "url": "https://linear.app/x/issue/ENG-12",
		"teamId": "team-1", "projectId": "proj-1", "state": map[string]any{"type": "started"},
	}
	body, _ := json.Marshal(map[string]any{"action": "create", "type": "Issue", "data": issue, "webhookTimestamp": time.Now().UnixMilli()})
	if rec := e.hook("linear", body, map[string]string{"Linear-Signature": mac(linearSecret, body)}); rec.Code != http.StatusNoContent {
		t.Fatalf("hook = %d: %s", rec.Code, rec.Body)
	}
	e.svc.Reconcile(t.Context())
	e.svc.Reconcile(t.Context())
	if n := e.count("incoming_items"); n != 1 {
		t.Fatalf("%d items, want 1", n)
	}
	var source string
	if err := e.pool.QueryRow(t.Context(), `SELECT s.name FROM incoming_items i JOIN sources s ON s.id = i.source_id`).Scan(&source); err != nil {
		t.Fatal(err)
	}
	if source != "Project" {
		t.Errorf("item of source %q, want the narrower one", source)
	}
}

// linearHook sends the signed delivery of an update of one Linear issue. An
// empty project is an issue outside every project.
func (e *incomingEnv) linearHook(team, project string, labels ...string) {
	e.t.Helper()
	ls := make([]map[string]string, 0, len(labels))
	for _, l := range labels {
		ls = append(ls, map[string]string{"name": l})
	}
	issue := map[string]any{
		"id": "lin-1", "identifier": "ENG-12", "number": 12, "title": "In " + team, "description": "Project " + project, "url": "https://linear.app/x/issue/ENG-12",
		"teamId": team, "state": map[string]any{"type": "started"}, "labels": ls,
	}
	if project != "" {
		issue["projectId"] = project
	}
	body, _ := json.Marshal(map[string]any{"action": "update", "type": "Issue", "data": issue, "webhookTimestamp": time.Now().UnixMilli()})
	if rec := e.hook("linear", body, map[string]string{"Linear-Signature": mac(linearSecret, body)}); rec.Code != http.StatusNoContent {
		e.t.Fatalf("hook = %d: %s", rec.Code, rec.Body)
	}
}

// linearSource creates a Linear source that starts issues with the label "go".
func (e *incomingEnv) linearSource(projectID uuid.UUID, name, team, linearProject string) gen.Source {
	e.t.Helper()
	body := map[string]any{"kind": "linear", "name": name, "team_id": team, "project_id": projectID, "start_labels": []string{"go"}}
	if linearProject != "" {
		body["linear_project_id"] = linearProject
	}
	return decode[gen.Source](e.t, e.do(http.MethodPost, "/sources", body), http.StatusCreated)
}

// one checks that there is one item, of the source named, and tasks tasks.
func (e *incomingEnv) one(source string, tasks int) {
	e.t.Helper()
	if n := e.count("incoming_items"); n != 1 {
		e.t.Fatalf("%d items, want 1", n)
	}
	if n := e.count("tasks"); n != tasks {
		e.t.Fatalf("%d tasks, want %d", n, tasks)
	}
	var got string
	if err := e.pool.QueryRow(e.t.Context(), `SELECT s.name FROM incoming_items i JOIN sources s ON s.id = i.source_id`).Scan(&got); err != nil {
		e.t.Fatal(err)
	}
	if got != source {
		e.t.Errorf("item of source %q, want %q", got, source)
	}
}

func (e *incomingEnv) wantIssueText(title, body string) {
	e.t.Helper()
	items := e.items("").Items
	if len(items) != 1 || items[0].Title != title || items[0].Body != body {
		e.t.Errorf("items = %+v, want one with title %q and body %q", items, title, body)
	}
}

func TestIncomingLinearIssueKeepsItsItem(t *testing.T) {
	t.Parallel()
	newEnv := func(t *testing.T) (*incomingEnv, gen.Project) {
		e := newIncomingEnv(t, incomingOptions{linear: true})
		wf := e.workflow("wf", "work")
		return e, e.project("web", wf.Id)
	}

	t.Run("moves into the project of another source", func(t *testing.T) {
		t.Parallel()
		e, proj := newEnv(t)
		e.linearSource(proj.Id, "Team", "team-1", "")
		e.linearSource(proj.Id, "Project", "team-1", "proj-1")
		e.linearHook("team-1", "", "go")
		e.linearHook("team-1", "proj-1", "go")
		e.one("Team", 1)
	})

	t.Run("a narrower source is added later", func(t *testing.T) {
		t.Parallel()
		e, proj := newEnv(t)
		e.linearSource(proj.Id, "Team", "team-1", "")
		e.linearHook("team-1", "proj-1")
		e.linearSource(proj.Id, "Project", "team-1", "proj-1")
		e.linearHook("team-1", "proj-1", "go")
		e.one("Team", 1)
	})

	t.Run("leaves every source", func(t *testing.T) {
		t.Parallel()
		e, proj := newEnv(t)
		e.linearSource(proj.Id, "Project", "team-1", "proj-1")
		e.linearHook("team-1", "proj-1")
		e.linearHook("team-1", "proj-2", "go")
		e.one("Project", 0)
		e.wantIssueText("In team-1", "Project proj-2")

		e.linearHook("team-2", "proj-3", "go")
		e.svc.Reconcile(t.Context())
		e.one("Project", 0)
		e.wantIssueText("In team-1", "Project proj-2")

		other := e.linearSource(proj.Id, "Other", "team-2", "")
		path := "/sources/" + other.Id.String()
		decode[gen.Source](t, e.do(http.MethodPatch, path, map[string]any{"enabled": false}), http.StatusOK)
		e.linearHook("team-2", "proj-3", "go")
		e.one("Project", 0)
		e.wantIssueText("In team-1", "Project proj-2")

		decode[gen.Source](t, e.do(http.MethodPatch, path, map[string]any{"enabled": true}), http.StatusOK)
		e.linearHook("team-2", "proj-3")
		e.one("Project", 0)
		e.wantIssueText("In team-2", "Project proj-3")
	})

	t.Run("two deliveries at the same time", func(t *testing.T) {
		t.Parallel()
		e, proj := newEnv(t)
		e.linearSource(proj.Id, "Team", "team-1", "")
		e.linearSource(proj.Id, "Project", "team-1", "proj-1")
		for i := range 10 {
			var wg sync.WaitGroup
			for _, project := range []string{"", "proj-1"} {
				wg.Go(func() {
					err := e.svc.Ingest(context.Background(), incoming.KindLinear, []incoming.Issue{{
						SourceKey: "team-1", ProjectKey: project, ExternalID: fmt.Sprint("lin-", i), NumberLabel: "ENG-1",
						URL: "https://linear.app/x/issue/ENG-1", Title: "At once", Labels: []string{"go"}, Open: true,
					}})
					if err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
		}
		if items, tasks := e.count("incoming_items"), e.count("tasks"); items != 10 || tasks != 10 {
			t.Fatalf("%d items and %d tasks, want 10 and 10", items, tasks)
		}
	})
}

func TestIncomingSourceTakenNamesItsField(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{linear: true, github: true})
	wf := e.workflow("wf", "work")
	proj := e.project("web", wf.Id)
	e.linearSource(proj.Id, "One", "team-1", "")
	two := e.linearSource(proj.Id, "Two", "team-2", "")
	rec := e.do(http.MethodPatch, "/sources/"+two.Id.String(), map[string]any{"team_id": "team-1"})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"team_id"`) {
		t.Errorf("update = %d %s, want the error on team_id", rec.Code, rec.Body)
	}
}

// A new installation of the App has a new ID. windkraft holds the old one for
// every repository and must find the new one by itself.
func TestIncomingNewInstallation(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{github: true})
	wf := e.workflow("wf", "work")
	proj := e.project("web", wf.Id)
	other := e.project("api", wf.Id)
	for repo, p := range map[string]gen.Project{"example/web": proj, "example/api": other} {
		decode[gen.Source](t, e.do(http.MethodPost, "/sources", map[string]any{
			"kind": "github", "name": repo, "repository": repo, "project_id": p.Id,
		}), http.StatusCreated)
	}
	e.svc.Reconcile(t.Context())

	e.stub.Reinstall()
	e.stub.SetIssues("example/web", githubstub.AppIssue{NodeID: "I_web", Number: 1, Title: "web", Author: "octocat", UpdatedAt: time.Now()})
	e.stub.SetIssues("example/api", githubstub.AppIssue{NodeID: "I_api", Number: 2, Title: "api", Author: "octocat", UpdatedAt: time.Now()})
	e.svc.Reconcile(t.Context())

	if n := e.count("incoming_items"); n != 2 {
		t.Fatalf("%d items, want 2", n)
	}
	if n := e.stub.TokenMints(); n != 4 {
		t.Errorf("%d installation tokens, want four, one per repository and installation", n)
	}
}

func TestIncomingDeletedCommentIsWrittenAgain(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{github: true})
	_, _ = e.githubSource("windkraft")
	e.githubHook("issues", "opened", "windkraft")
	eventually(t, "the stored comment", func() bool {
		var n int
		if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM incoming_items WHERE status_comment_id IS NOT NULL`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	})
	old := e.stub.Comments()[0]
	e.stub.DeleteComment(old.ID)

	task := e.items("started").Items[0].TaskId
	if rec := e.do(http.MethodPost, "/tasks/"+task.String()+"/cancel", nil); rec.Code != http.StatusOK {
		t.Fatalf("cancel = %d: %s", rec.Code, rec.Body)
	}
	eventually(t, "a new comment", func() bool {
		c := e.stub.Comments()
		return len(c) == 1 && c[0].ID != old.ID && c[0].Repo == old.Repo && c[0].Issue == old.Issue && strings.Contains(c[0].Body, "canceled")
	})
}

// The status comment is addressed by the number of the issue, so the items of a
// source keep it on its repository.
func TestIncomingSourceWithItemsKeepsItsRepository(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{github: true})
	src, _ := e.githubSource()
	path := "/sources/" + src.Id.String()
	for _, repo := range []string{"example/other", "Example/Web"} {
		decode[gen.Source](t, e.do(http.MethodPatch, path, map[string]any{"repository": repo}), http.StatusOK)
	}

	e.githubHook("issues", "opened")
	expectProblem(t, e.do(http.MethodPatch, path, map[string]any{"repository": "example/other"}), http.StatusConflict, gen.Conflict)
	got := decode[gen.Source](t, e.do(http.MethodGet, path, nil), http.StatusOK)
	if got.Repository == nil || *got.Repository != "example/web" {
		t.Errorf("repository after the refusal = %v", got.Repository)
	}
	// The same repository in another case is no change.
	decode[gen.Source](t, e.do(http.MethodPatch, path, map[string]any{"repository": "Example/Web", "name": "Renamed"}), http.StatusOK)
}

// A delivery and a change of the repository at the same time: either the change
// is refused and the item is stored, or it is made and there is no item.
func TestIncomingRepositoryChangeDuringADelivery(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{github: true})
	wf := e.workflow("wf", "work")
	proj := e.project("web", wf.Id)
	for i := range 40 {
		repo := fmt.Sprint("example/repo-", i)
		src := decode[gen.Source](t, e.do(http.MethodPost, "/sources", map[string]any{
			"kind": "github", "name": repo, "repository": repo, "project_id": proj.Id,
		}), http.StatusCreated)
		var wg sync.WaitGroup
		var rec *httptest.ResponseRecorder
		wg.Go(func() {
			err := e.svc.Ingest(context.Background(), incoming.KindGitHub, []incoming.Issue{{
				SourceKey: repo, ExternalID: fmt.Sprint("I_", i), NumberLabel: "#1",
				URL: "https://github.com/" + repo + "/issues/1", Title: "At once", Open: true,
			}})
			if err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			rec = e.do(http.MethodPatch, "/sources/"+src.Id.String(), map[string]any{"repository": repo + "-new"})
		})
		wg.Wait()

		var items int
		if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM incoming_items WHERE source_id = $1`, src.Id).Scan(&items); err != nil {
			t.Fatal(err)
		}
		refused := rec.Code == http.StatusConflict && items == 1
		changed := rec.Code == http.StatusOK && items == 0
		if !refused && !changed {
			t.Fatalf("round %d: change = %d with %d items", i, rec.Code, items)
		}
	}
}

func TestIncomingInterruptedPollAndPendingComment(t *testing.T) {
	t.Parallel()
	clock := newClock()
	var slow, limited atomic.Bool
	e := newIncomingEnv(t, incomingOptions{github: true, now: clock.Now, onList: func(w http.ResponseWriter) bool {
		if slow.Swap(false) {
			clock.Advance(10 * time.Minute)
		}
		if limited.Swap(false) {
			w.Header().Set("Retry-After", "3601")
			w.WriteHeader(429)
			return true
		}
		return false
	}})
	src, _ := e.githubSource("go")
	cursor := func() time.Time {
		t.Helper()
		got := decode[gen.Source](t, e.do(http.MethodGet, "/sources/"+src.Id.String(), nil), http.StatusOK)
		if got.ReconciledAt == nil {
			t.Fatal("missing cursor")
		}
		return *got.ReconciledAt
	}
	e.svc.Reconcile(t.Context())
	before := cursor()
	if rec := e.githubHook("issues", "opened", "go"); rec.Code != 204 {
		t.Fatalf("open: %d", rec.Code)
	}
	eventually(t, "initial status", func() bool { return len(e.stub.Comments()) == 1 })
	original := e.stub.Comments()[0]
	var taskID uuid.UUID
	if err := e.pool.QueryRow(t.Context(), "SELECT id FROM tasks").Scan(&taskID); err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Minute)
	e.stub.SetIssues("example/web", githubstub.AppIssue{NodeID: "I_missed", Number: 13, Title: "Missed", Author: "hubot", UpdatedAt: clock.Now()})
	for _, flag := range []*atomic.Bool{&slow, &limited} {
		flag.Store(true)
		e.svc.Reconcile(t.Context())
		if flag.Load() || !cursor().Equal(before) || e.count("incoming_items") != 1 {
			t.Fatal("interrupted poll stored an issue or advanced the cursor")
		}
	}
	e.exec("UPDATE tasks SET state = 'canceled'")
	e.bus.Publish(events.Event{Kind: events.KindTask, ID: taskID, TaskID: &taskID})
	eventually(t, "deferred edit", func() bool { return strings.Contains(e.logs.String(), "write the status comment failed") })
	if got := e.stub.Comments(); len(got) != 1 || got[0] != original {
		t.Fatalf("during cooldown: %+v", got)
	}
	clock.Advance(3601 * time.Second)
	e.svc.Reconcile(t.Context())
	e.svc.Reconcile(t.Context())
	if !cursor().After(before) || e.count("incoming_items") != 2 {
		t.Fatal("missed issue not recovered exactly once")
	}
	eventually(t, "one edit", func() bool {
		got := e.stub.Comments()
		return len(got) == 1 && got[0].ID == original.ID && got[0].Edits == 1 && strings.Contains(got[0].Body, "canceled")
	})
}
