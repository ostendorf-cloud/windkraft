// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/app"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/githubstub"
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
	server, err := app.New(app.Options{Config: cfg, Pool: pool, Logger: logger, Auth: svc})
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
	if status, _, body := get(srv.URL + "/v1/me"); status != http.StatusOK || !strings.Contains(body, `"octocat"`) {
		t.Fatalf("me = %d: %s", status, body)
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
