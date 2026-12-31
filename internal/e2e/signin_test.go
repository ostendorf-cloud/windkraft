// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/app"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/githubstub"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// TestTheRealSignInProtectsTheAPI runs the real sign-in of the server against
// the stand-in for GitHub in process: the redirect, the callback, the session
// cookie, the allow list and then one API call. The other tests use a session
// stub.
func TestTheRealSignInProtectsTheAPI(t *testing.T) {
	pool, err := db.Connect(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)

	const webOrigin = "http://localhost:3000"
	stub := githubstub.New(githubstub.Config{
		ClientID: "e2e", ClientSecret: "e2e-secret",
		RedirectURI: "http://localhost:8080/v1/auth/github/callback",
		User:        githubstub.User{ID: 583231, Login: "octocat", Name: "Mona Lisa"},
	})
	stubSrv := httptest.NewServer(stub.Handler())
	t.Cleanup(stubSrv.Close)

	cfg := config.Config{
		AllowedOrigins: []string{webOrigin}, AllowedHosts: []string{"127.0.0.1"},
		Recordings: config.Recordings{DataDir: t.TempDir(), Retention: config.DefaultRecordingRetention},
		Usage:      config.Usage{Retention: config.DefaultUsageRetention},
		Auth: config.Auth{
			GitHubClientID: "e2e", GitHubClientSecret: "e2e-secret", AllowedLogins: []string{"octocat"},
			PublicURL: "http://localhost:8080", SessionLifetime: config.DefaultSessionLifetime, SessionIdleTimeout: config.DefaultSessionIdleTimeout,
			GitHubAuthorizeURL: stubSrv.URL + "/login/oauth/authorize", GitHubTokenURL: stubSrv.URL + "/login/oauth/access_token",
			GitHubUserURL: stubSrv.URL + "/user", InsecureCookies: true,
		},
	}
	logger := slog.New(slog.DiscardHandler)
	svc, err := auth.New(auth.Options{Config: cfg.Auth, Origin: webOrigin, DB: pool, Logger: logger})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	server, err := app.New(app.Options{Config: cfg, Pool: pool, Logger: logger, Auth: svc, Version: "1.2.3"})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(func() { _ = server.Close(context.WithoutCancel(t.Context())) })
	srv := httptest.NewServer(server.Handler)
	t.Cleanup(srv.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{
		Jar: jar, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	get := func(target string) (int, string, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", target, err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Location"), string(body)
	}

	// Without a session the API refuses.
	if status, _, body := get(srv.URL + "/v1/me"); status != http.StatusUnauthorized || strings.Contains(body, "server_version") {
		t.Fatalf("anonymous me = %d: %s", status, body)
	}
	if status, _, _ := get(srv.URL + "/v1/projects"); status != http.StatusUnauthorized {
		t.Fatalf("projects without a session = %d, want 401", status)
	}

	// The sign-in: the server sends the browser to the stand-in, the stand-in
	// to the callback of the server.
	signIn := func() string {
		status, authorize, body := get(srv.URL + "/v1/auth/github/login")
		if status != http.StatusFound || !strings.HasPrefix(authorize, stubSrv.URL) {
			t.Fatalf("login = %d %q: %s", status, authorize, body)
		}
		status, callback, body := get(authorize)
		if status != http.StatusFound {
			t.Fatalf("authorize = %d: %s", status, body)
		}
		u, err := url.Parse(callback)
		if err != nil {
			t.Fatal(err)
		}
		status, back, body := get(srv.URL + u.EscapedPath() + "?" + u.RawQuery)
		if status != http.StatusFound {
			t.Fatalf("callback = %d: %s", status, body)
		}
		return back
	}
	if back := signIn(); back != webOrigin+"/" {
		t.Fatalf("after the sign-in the browser goes to %q", back)
	}

	// With the session cookie one API call works, and it is the right user.
	if status, _, body := get(srv.URL + "/v1/projects"); status != http.StatusOK {
		t.Fatalf("projects with a session = %d: %s", status, body)
	}
	if status, _, body := get(srv.URL + "/v1/me"); !strings.Contains(body, `"server_version":"1.2.3"`) || status != http.StatusOK || !strings.Contains(body, `"octocat"`) {
		t.Fatalf("me = %d: %s", status, body)
	}

	// A person creates an API token with the session. The client of the command
	// windkraft files and reads a task with it, until the token is revoked.
	if err := workflow.Install(t.Context(), pool, logger, "dev"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	send := func(method, path string, body any) (int, []byte) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(raw)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+"/v1"+path, reader)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", webOrigin)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, data
	}
	var workflows gen.WorkflowList
	status, data := send(http.MethodGet, "/workflows", nil)
	if err := json.Unmarshal(data, &workflows); status != http.StatusOK || err != nil || len(workflows.Items) == 0 {
		t.Fatalf("workflows = %d %s %v", status, data, err)
	}
	var defaultID uuid.UUID
	for _, w := range workflows.Items {
		if w.Name == workflow.DefaultWorkflowName {
			defaultID = w.Id
		}
	}
	if status, data := send(http.MethodPost, "/projects", map[string]any{
		"name": "shop", "repository_url": "https://github.com/example/shop", "workflow_id": defaultID,
	}); status != http.StatusCreated {
		t.Fatalf("create the project = %d: %s", status, data)
	}
	var created gen.ApiTokenCreated
	status, data = send(http.MethodPost, "/me/tokens", map[string]any{"name": "claude", "expires_in_days": 30})
	if err := json.Unmarshal(data, &created); status != http.StatusCreated || err != nil || created.Token == "" {
		t.Fatalf("create the token = %d: %s", status, data)
	}

	cli := windkraftcli.NewClient(windkraftcli.Config{Server: srv.URL, Token: windkraftcli.Secret(created.Token)}, "e2e")
	project, err := cli.FindProject(t.Context(), "shop")
	if err != nil {
		t.Fatalf("FindProject: %v", err)
	}
	task, err := cli.CreateTask(t.Context(), gen.TaskCreate{ProjectId: project.Id, Title: "Filed by a token"})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if got, err := cli.FindTask(t.Context(), strconv.Itoa(task.Number)); err != nil || got.Id != task.Id || got.Title != "Filed by a token" {
		t.Fatalf("FindTask = %+v, %v", got, err)
	}
	if got, err := cli.ListTasks(t.Context(), windkraftcli.TaskFilter{}, 10); err != nil || len(got) != 1 {
		t.Fatalf("ListTasks = %+v, %v", got, err)
	}
	// The task belongs to the person who owns the token.
	if status, data := send(http.MethodGet, "/tasks/"+task.Id.String(), nil); status != http.StatusOK || !strings.Contains(string(data), `"Filed by a token"`) {
		t.Fatalf("the person reads the task = %d: %s", status, data)
	}

	limited := func(access string) *windkraftcli.Client {
		status, data := send(http.MethodPost, "/me/tokens", map[string]any{"name": access, "access": access, "expires_in_days": 30})
		var minted gen.ApiTokenCreated
		if status != http.StatusCreated || json.Unmarshal(data, &minted) != nil {
			t.Fatalf("create %s: %d", access, status)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/v1/me/token", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+minted.Token)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var current gen.CurrentApiToken
		if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&current) != nil || string(current.Access) != access {
			t.Fatalf("current token: %d %v", resp.StatusCode, current)
		}
		return windkraftcli.NewClient(windkraftcli.Config{Server: srv.URL, Token: windkraftcli.Secret(minted.Token)}, "e2e")
	}
	writer, reader := limited("create_tasks"), limited("read")
	shop, err := writer.FindProject(t.Context(), "shop")
	if err != nil {
		t.Fatal(err)
	}
	input := gen.TaskCreate{ProjectId: shop.Id, Title: "Filed with limited access"}
	filed, err := writer.CreateTask(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	forbidden := func(err error) {
		t.Helper()
		var p *windkraftcli.ProblemError
		if !errors.As(err, &p) || p.Code != gen.Forbidden || p.Status != http.StatusForbidden {
			t.Fatalf("want forbidden, got %v", err)
		}
	}
	_, err = writer.ListTasks(t.Context(), windkraftcli.TaskFilter{}, 10)
	forbidden(err)
	_, err = reader.CreateTask(t.Context(), input)
	forbidden(err)
	input.WorkflowId = &defaultID
	_, err = writer.CreateTask(t.Context(), input)
	forbidden(err)
	listed, err := reader.ListTasks(t.Context(), windkraftcli.TaskFilter{}, 10)
	if err != nil || len(listed) != 2 || (listed[0].Id != filed.Id && listed[1].Id != filed.Id) {
		t.Fatalf("expected the original and the filed task, got %d: %v", len(listed), err)
	}

	// A revoked token answers 401.
	if status, data := send(http.MethodDelete, "/me/tokens/"+created.ApiToken.Id.String(), nil); status != http.StatusNoContent {
		t.Fatalf("revoke = %d: %s", status, data)
	}
	var problem *windkraftcli.ProblemError
	if _, err := cli.ListProjects(t.Context(), false); !errors.As(err, &problem) || problem.Status != http.StatusUnauthorized {
		t.Fatalf("a revoked token: %v", err)
	}

	// A login that is not on the allow list does not get a session.
	jar2, _ := cookiejar.New(nil)
	client.Jar = jar2
	stub.SetUser(githubstub.User{ID: 42, Login: "stranger", Name: "Stranger"})
	if back := signIn(); !strings.Contains(back, "error=") {
		t.Errorf("a login off the allow list ended at %q", back)
	}
	if status, _, _ := get(srv.URL + "/v1/projects"); status != http.StatusUnauthorized {
		t.Errorf("projects of a refused login = %d, want 401", status)
	}
}
