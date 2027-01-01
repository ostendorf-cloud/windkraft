// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/githubstub"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

const (
	webOrigin    = "http://localhost:3000"
	publicAPI    = "https://api.example.com"
	callbackPath = "/v1/auth/github/callback"
	clientSecret = "very-secret-client-secret"
	clientID     = "windkraft-test"
)

// fakeClock is the clock of the service under test.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// browser keeps cookies by hand, so the test can send a cookie the way a
// browser would send it over https while the test server speaks http. It
// never follows a redirect.
type browser struct {
	t       *testing.T
	base    string
	client  *http.Client
	cookies map[string]*http.Cookie
	header  map[string]string
}

// reply is a complete answer: the body is read and closed already.
type reply struct {
	StatusCode int
	Header     http.Header
	Body       string
}

// Cookies are the cookies the answer sets.
func (r *reply) Cookies() []*http.Cookie { return (&http.Response{Header: r.Header}).Cookies() }

func (b *browser) do(method, target string, header map[string]string) *reply {
	b.t.Helper()
	if !strings.HasPrefix(target, "http") {
		target = b.base + target
	}
	own := target == b.base || strings.HasPrefix(target, b.base+"/")
	req, err := http.NewRequestWithContext(b.t.Context(), method, target, nil)
	if err != nil {
		b.t.Fatalf("build request: %v", err)
	}
	for k, v := range b.header {
		req.Header.Set(k, v)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	if own {
		for _, c := range b.cookies {
			req.AddCookie(c) // Only name and value go on the wire.
		}
	}
	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatalf("%s %s: %v", method, target, err)
	}
	data, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		b.t.Fatalf("read body: %v", err)
	}
	if own {
		for _, c := range resp.Cookies() {
			if c.MaxAge < 0 || c.Value == "" {
				delete(b.cookies, c.Name)
			} else {
				b.cookies[c.Name] = c
			}
		}
	}
	return &reply{StatusCode: resp.StatusCode, Header: resp.Header, Body: string(data)}
}

// put sets a cookie the way a browser would hold it.
func (b *browser) put(name, value string) {
	b.cookies[name] = &http.Cookie{Name: name, Value: value} //nolint:gosec // A test cookie that is only read back.
}

func (b *browser) sessionCookie() *http.Cookie { return b.cookies["__Host-session"] }

// loginCookie returns the cookie of the sign-in in progress, or nil.
func (b *browser) loginCookie() *http.Cookie {
	for name, c := range b.cookies {
		if strings.HasPrefix(name, "__Host-login-") || strings.HasPrefix(name, "windkraft_login-") {
			return c
		}
	}
	return nil
}

// signInEnv is a server with the real handler, a real PostgreSQL and the stand-in for GitHub.
type signInEnv struct {
	t       *testing.T
	pool    *pgxpool.Pool
	stub    *githubstub.Stub
	stubURL string
	srv     *httptest.Server
	clock   *fakeClock
	logs    *testutil.LogBuffer
	cfg     config.Auth
	svc     *auth.Service
	github  *http.Client // The client of the service under test for the stand-in.
}

type envOptions struct {
	version   string
	insecure  bool
	logins    []string
	ipHeader  string
	runnerAPI httpserver.RunnerAuthenticator
	ids       []int64
	failTouch bool
	// database wraps the database of the sign-in.
	database func(auth.DB) auth.DB
	// router changes the options of the router.
	router func(*httpserver.Options)
}

func newSignInEnv(t *testing.T, pool *pgxpool.Pool, o envOptions) *signInEnv {
	t.Helper()
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `TRUNCATE web_sessions, login_attempts, users CASCADE`); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	stub := githubstub.New(githubstub.Config{
		ClientID: clientID, ClientSecret: clientSecret, RedirectURI: publicAPI + callbackPath,
		User: githubstub.User{ID: 583231, Login: "octocat", Name: "Mona Lisa"},
	})
	stubSrv := httptest.NewServer(stub.Handler())
	t.Cleanup(stubSrv.Close)

	logins := o.logins
	if logins == nil {
		logins = []string{"octocat"}
	}
	cfg := config.Auth{
		GitHubClientID: clientID, GitHubClientSecret: config.Secret(clientSecret),
		AllowedLogins: logins, AllowedGitHubIDs: o.ids, PublicURL: publicAPI,
		SessionLifetime: config.DefaultSessionLifetime, SessionIdleTimeout: config.DefaultSessionIdleTimeout,
		GitHubAuthorizeURL: stubSrv.URL + "/login/oauth/authorize",
		GitHubTokenURL:     stubSrv.URL + "/login/oauth/access_token",
		GitHubUserURL:      stubSrv.URL + "/user",
		InsecureCookies:    o.insecure,
		ClientIPHeader:     o.ipHeader,
	}
	clock := &fakeClock{t: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)}
	logs := &testutil.LogBuffer{}
	var database auth.DB = pool
	if o.failTouch {
		database = failTouchDB{pool}
	}
	if o.database != nil {
		database = o.database(database)
	}
	// The defaults of auth.New, on the transport of the stand-in.
	github := &http.Client{
		Transport:     stubSrv.Client().Transport,
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	svc, err := auth.New(auth.Options{
		Config: cfg, Origin: webOrigin, DB: database, Now: clock.Now, HTTPClient: github,
		Logger: slog.New(slog.NewJSONHandler(logs, nil)),
	})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	options := httpserver.Options{
		Logger:         slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Metrics:        httpserver.NewMetrics(),
		AllowedOrigins: []string{webOrigin},
		AllowedHosts:   []string{"127.0.0.1"},
		API:            &httpserver.API{Server: httpserver.Server{Auth: svc, ServerVersion: o.version}},
		Sessions:       svc,
		Tokens:         svc,
		RunnerAuth:     o.runnerAPI,
		LoginLimiter:   auth.NewLimiter(30, time.Minute, clock.Now),
		ClientIPHeader: o.ipHeader,
	}
	if o.router != nil {
		o.router(&options)
	}
	h, err := httpserver.New(options)
	if err != nil {
		t.Fatalf("httpserver.New: %v", err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &signInEnv{t: t, pool: pool, stub: stub, stubURL: stubSrv.URL, srv: srv, clock: clock, logs: logs, cfg: cfg, svc: svc, github: github}
}

func (e *signInEnv) newBrowser() *browser {
	return &browser{
		t: e.t, base: e.srv.URL, cookies: map[string]*http.Cookie{},
		client: &http.Client{
			Transport:     e.srv.Client().Transport,
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// start opens the sign-in and returns the answer and the authorize URL.
func (e *signInEnv) start(b *browser, returnTo string) (*reply, *url.URL) {
	e.t.Helper()
	target := "/v1/auth/github/login"
	if returnTo != "" {
		target += "?return_to=" + url.QueryEscape(returnTo)
	}
	resp := b.do(http.MethodGet, target, nil)
	if resp.StatusCode != http.StatusFound {
		return resp, nil
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		e.t.Fatalf("Location: %v", err)
	}
	return resp, loc
}

// approve visits the stand-in like the browser does and returns the callback
// request with the host of the test server.
func (e *signInEnv) approve(b *browser, authorize *url.URL) string {
	e.t.Helper()
	resp := b.do(http.MethodGet, authorize.String(), nil)
	if resp.StatusCode != http.StatusFound {
		e.t.Fatalf("authorize = %d: %s", resp.StatusCode, resp.Body)
	}
	return e.toServer(resp.Header.Get("Location"))
}

// toServer points a callback URL at the test server.
func (e *signInEnv) toServer(callback string) string {
	e.t.Helper()
	u, err := url.Parse(callback)
	if err != nil {
		e.t.Fatalf("callback URL: %v", err)
	}
	return e.srv.URL + u.EscapedPath() + "?" + u.RawQuery
}

// signIn runs the whole flow and returns the answer of the callback.
func (e *signInEnv) signIn(b *browser, returnTo string) *reply {
	e.t.Helper()
	resp, authorize := e.start(b, returnTo)
	if authorize == nil {
		e.t.Fatalf("start = %d: %s", resp.StatusCode, resp.Body)
	}
	return b.do(http.MethodGet, e.approve(b, authorize), nil)
}

func (e *signInEnv) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), query, args...).Scan(&n); err != nil {
		e.t.Fatalf("count: %v", err)
	}
	return n
}

func (e *signInEnv) me(b *browser) *reply {
	e.t.Helper()
	return b.do(http.MethodGet, "/v1/me", nil)
}

func location(t *testing.T, resp *reply) string {
	t.Helper()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("status = %d, want 302: %s", resp.StatusCode, resp.Body)
	}
	return resp.Header.Get("Location")
}

func problemOf(t *testing.T, resp *reply) gen.Problem {
	t.Helper()
	if ct := resp.Header.Get("Content-Type"); ct != httpserver.ProblemContentType {
		t.Fatalf("content type = %q (status %d)", ct, resp.StatusCode)
	}
	var p gen.Problem
	if err := json.Unmarshal([]byte(resp.Body), &p); err != nil {
		t.Fatalf("not a problem: %v", err)
	}
	return p
}

// TestSignIn runs the sign-in end to end: the real router, the real
// PostgreSQL and the stand-in for GitHub over real HTTP.
func TestSignIn(t *testing.T) {
	t.Parallel()
	dsn := dbtest.New(t)
	if err := db.Migrate(t.Context(), dsn, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := db.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)

	// The subtests share one database and run one after the other.
	for name, version := range map[string]string{
		"release": " 1.2.3 ", "main": "0.7.2-main.42.g45f9680", "empty": "", "blank": " \t",
	} {
		t.Run("server version "+name, func(t *testing.T) {
			e := newSignInEnv(t, pool, envOptions{version: version})
			b := e.newBrowser()
			e.signIn(b, "/")
			me := e.me(b)
			var user gen.CurrentUser
			if err := json.Unmarshal([]byte(me.Body), &user); err != nil || user.GithubLogin != "octocat" || user.AvatarUrl == "" || user.Name == nil || *user.Name != "Mona Lisa" {
				t.Fatalf("me = %s", me.Body)
			}
			token, _, err := e.svc.CreateAPIToken(t.Context(), auth.User{ID: user.Id}, "version-"+name, nil, gen.AccessRead)
			if err != nil {
				t.Fatal(err)
			}
			bearer := e.newBrowser().do(http.MethodGet, "/v1/me", map[string]string{"Authorization": "Bearer " + token})
			if me.StatusCode != http.StatusOK || bearer.StatusCode != http.StatusOK || bearer.Body != me.Body {
				t.Fatalf("session and token disagree: %d %s, %d %s", me.StatusCode, me.Body, bearer.StatusCode, bearer.Body)
			}
			if want := strings.TrimSpace(version); want == "" {
				if strings.Contains(me.Body, "server_version") {
					t.Errorf("unexpected version in %s", me.Body)
				}
			} else if user.ServerVersion == nil || *user.ServerVersion != want {
				t.Errorf("want version %q in %s", want, me.Body)
			}
		})
	}

	t.Run("success", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()

		resp, authorize := e.start(b, "/en-US/inbox?filter=open")
		if authorize == nil {
			t.Fatalf("start = %d", resp.StatusCode)
		}
		q := authorize.Query()
		if q.Get("client_id") != clientID || q.Get("redirect_uri") != publicAPI+callbackPath ||
			q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) != 43 || len(q.Get("state")) != 43 {
			t.Errorf("authorize URL = %s", authorize)
		}
		if !strings.HasPrefix(authorize.String(), e.stubURL+"/login/oauth/authorize?") {
			t.Errorf("authorize URL = %s", authorize)
		}
		login := b.loginCookie()
		if login == nil || login.Value != q.Get("state") || login.Name != e.svc.LoginCookieName(q.Get("state")) ||
			!strings.HasPrefix(login.Name, "__Host-login-") || len(login.Name) != len("__Host-login-")+8 {
			t.Fatalf("the login cookie does not carry the state: %+v", login)
		}
		assertCookie(t, resp, login.Name, true)
		stateHash := sha256.Sum256([]byte(login.Value))
		if n := e.count("SELECT count(*) FROM login_attempts WHERE state_hash=$1 AND length(code_verifier)=43", stateHash[:]); n != 1 {
			t.Errorf("matching sign-in attempts = %d, want 1", n)
		}

		cb := b.do(http.MethodGet, e.approve(b, authorize), nil)
		if got, want := location(t, cb), webOrigin+"/en-US/inbox?filter=open"; got != want {
			t.Errorf("Location = %q, want %q", got, want)
		}
		session := assertCookie(t, cb, "__Host-session", true)
		if session.MaxAge != int((30 * 24 * time.Hour).Seconds()) {
			t.Errorf("session Max-Age = %d", session.MaxAge)
		}
		if b.loginCookie() != nil {
			t.Error("the login cookie was not cleared")
		}

		me := e.me(b)
		if me.StatusCode != http.StatusOK {
			t.Fatalf("me = %d", me.StatusCode)
		}
		var user gen.User
		if err := json.Unmarshal([]byte(me.Body), &user); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if user.GithubLogin != "octocat" || user.Name == nil || *user.Name != "Mona Lisa" || user.AvatarUrl == "" {
			t.Errorf("user = %+v", user)
		}

		// Only the hash of the token is stored.
		if len(session.Value) != 43 {
			t.Error("expected an unprefixed session token")
		}
		sum := sha256.Sum256([]byte(session.Value))
		if n := e.count(`SELECT count(*) FROM web_sessions WHERE token_hash = $1`, sum[:]); n != 1 {
			t.Errorf("sessions with the hash of the token = %d, want 1", n)
		}
		if n := e.count(`SELECT count(*) FROM web_sessions WHERE token_hash = convert_to($1, 'UTF8')`, session.Value); n != 0 {
			t.Error("the token itself is stored")
		}
		if n := e.count(`SELECT count(*) FROM login_attempts`); n != 0 {
			t.Errorf("login attempts left = %d", n)
		}
	})

	t.Run("a new sign-in replaces the session and the user is updated", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()
		location(t, e.signIn(b, ""))
		first := b.sessionCookie().Value

		e.stub.SetUser(githubstub.User{ID: 583231, Login: "OctoCat", Name: "Mona L."})
		if got, want := location(t, e.signIn(b, "")), webOrigin+"/"; got != want {
			t.Errorf("Location = %q, want %q", got, want)
		}
		second := b.sessionCookie().Value
		if first == second {
			t.Fatal("the session token was not rotated")
		}
		old := e.newBrowser()
		old.put("__Host-session", first)
		if got := e.me(old).StatusCode; got != http.StatusUnauthorized {
			t.Errorf("old session: me = %d, want 401", got)
		}
		resp := e.me(b)
		var user gen.User
		if err := json.Unmarshal([]byte(resp.Body), &user); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if resp.StatusCode != http.StatusOK || user.GithubLogin != "OctoCat" {
			t.Errorf("me = %d %+v", resp.StatusCode, user)
		}
		if n := e.count(`SELECT count(*) FROM users`); n != 1 {
			t.Errorf("users = %d, want 1", n)
		}
		if n := e.count(`SELECT count(*) FROM web_sessions`); n != 1 {
			t.Errorf("sessions = %d, want 1", n)
		}
	})

	t.Run("the list of logins ignores case", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{logins: []string{"mona"}})
		e.stub.SetUser(githubstub.User{ID: 7, Login: "MONA"})
		b := e.newBrowser()
		if got := location(t, e.signIn(b, "")); got != webOrigin+"/" {
			t.Errorf("Location = %q", got)
		}
	})

	t.Run("a wrong or missing state ends in an error redirect", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		tests := []struct {
			name   string
			mutate func(b *browser, callback *url.URL)
		}{
			{"state of another sign-in", func(_ *browser, cb *url.URL) {
				q := cb.Query()
				q.Set("state", strings.Repeat("a", 43))
				cb.RawQuery = q.Encode()
			}},
			{"no state", func(_ *browser, cb *url.URL) {
				q := cb.Query()
				q.Del("state")
				cb.RawQuery = q.Encode()
			}},
			{"no login cookie", func(b *browser, _ *url.URL) { delete(b.cookies, b.loginCookie().Name) }},
			{"login cookie of another browser", func(b *browser, _ *url.URL) {
				b.put(b.loginCookie().Name, strings.Repeat("b", 43))
			}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				e.clearSessions()
				b := e.newBrowser()
				_, authorize := e.start(b, "")
				cb, err := url.Parse(e.approve(b, authorize))
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				tt.mutate(b, cb)
				resp := b.do(http.MethodGet, cb.String(), nil)
				if got, want := location(t, resp), webOrigin+"/?error=unauthenticated"; got != want {
					t.Errorf("Location = %q, want %q", got, want)
				}
				if b.sessionCookie() != nil || e.count(`SELECT count(*) FROM web_sessions`) != 0 {
					t.Error("a session was created")
				}
			})
		}
	})

	t.Run("a state works once", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()
		_, authorize := e.start(b, "")
		callback := e.approve(b, authorize)
		stolenLoginCookie := b.loginCookie()

		if got := location(t, b.do(http.MethodGet, callback, nil)); got != webOrigin+"/" {
			t.Fatalf("first use: Location = %q", got)
		}
		// The same request again with the cookie the first answer cleared.
		replay := e.newBrowser()
		replay.cookies[stolenLoginCookie.Name] = stolenLoginCookie
		if got, want := location(t, replay.do(http.MethodGet, callback, nil)), webOrigin+"/?error=unauthenticated"; got != want {
			t.Errorf("replay: Location = %q, want %q", got, want)
		}
		if replay.sessionCookie() != nil {
			t.Error("the replay got a session")
		}
		if n := e.count(`SELECT count(*) FROM web_sessions`); n != 1 {
			t.Errorf("sessions = %d, want 1", n)
		}
	})

	t.Run("a started sign-in expires", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()
		_, authorize := e.start(b, "")
		callback := e.approve(b, authorize)
		e.clock.Advance(11 * time.Minute)
		if got, want := location(t, b.do(http.MethodGet, callback, nil)), webOrigin+"/?error=unauthenticated"; got != want {
			t.Errorf("Location = %q, want %q", got, want)
		}
	})

	t.Run("GitHub failures end in an error redirect", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		tests := []struct {
			name string
			prep func(b *browser, callback *url.URL)
			want string
		}{
			{"the code exchange fails", func(*browser, *url.URL) { e.stub.FailTokenExchange(true) }, "internal"},
			{"the code is not valid", func(_ *browser, cb *url.URL) {
				q := cb.Query()
				q.Set("code", "not-a-code")
				cb.RawQuery = q.Encode()
			}, "unauthenticated"},
			{"the person denied access", func(_ *browser, cb *url.URL) {
				q := cb.Query()
				q.Del("code")
				q.Set("error", "access_denied")
				cb.RawQuery = q.Encode()
			}, "unauthenticated"},
			{"no code", func(_ *browser, cb *url.URL) {
				q := cb.Query()
				q.Del("code")
				cb.RawQuery = q.Encode()
			}, "unauthenticated"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Cleanup(func() { e.stub.FailTokenExchange(false) })
				b := e.newBrowser()
				_, authorize := e.start(b, "")
				cb, err := url.Parse(e.approve(b, authorize))
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				tt.prep(b, cb)
				resp := b.do(http.MethodGet, cb.String(), nil)
				if got, want := location(t, resp), webOrigin+"/?error="+tt.want; got != want {
					t.Errorf("Location = %q, want %q", got, want)
				}
				if b.sessionCookie() != nil {
					t.Error("a session was created")
				}
			})
		}
	})

	t.Run("a sign-in the client gave up is no fault of the server", func(t *testing.T) {
		gone, cancel := context.WithCancel(context.Background())
		cancel()
		tests := []struct {
			name  string
			ctx   context.Context
			level string
		}{
			{"the client went away", gone, "INFO"},
			{"the code exchange fails", context.Background(), "ERROR"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				e := newSignInEnv(t, pool, envOptions{})
				e.stub.FailTokenExchange(true)
				b := e.newBrowser()
				_, authorize := e.start(b, "")
				callback, err := url.Parse(e.approve(b, authorize))
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				// The handler is called directly, so the context of the request is the one of the test.
				req := httptest.NewRequestWithContext(tt.ctx, http.MethodGet, callback.RequestURI(), nil)
				req.Host = "127.0.0.1"
				req.AddCookie(b.loginCookie())
				rec := httptest.NewRecorder()
				e.srv.Config.Handler.ServeHTTP(rec, req)

				var levels []string
				for line := range strings.SplitSeq(strings.TrimSpace(e.logs.String()), "\n") {
					var l struct {
						Level, Msg string
						ID         string `json:"request_id"`
					}
					if err := json.Unmarshal([]byte(line), &l); err != nil {
						t.Fatalf("log line is not JSON: %q: %v", line, err)
					}
					if l.Msg == "sign-in failed" {
						checkRequestIDKey(t, line)
						if l.ID == "" || l.ID != rec.Header().Get("X-Request-ID") {
							t.Errorf("sign-in log ID %q differs from response", l.ID)
						}
						levels = append(levels, l.Level)
					}
				}
				if len(levels) != 1 || levels[0] != tt.level {
					t.Errorf("levels of the line = %v, want [%s]", levels, tt.level)
				}
			})
		}
	})

	t.Run("a login that is not on the list is refused", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		e.stub.SetUser(githubstub.User{ID: 666, Login: "mallory"})
		b := e.newBrowser()
		resp := e.signIn(b, "/en-US/inbox")
		if got, want := location(t, resp), webOrigin+"/?error=login_not_allowed"; got != want {
			t.Errorf("Location = %q, want %q", got, want)
		}
		if len(resp.Cookies()) != 1 || !strings.HasPrefix(resp.Cookies()[0].Name, "__Host-login-") || resp.Cookies()[0].MaxAge >= 0 {
			t.Errorf("cookies = %v, want only the removal of the login cookie", resp.Cookies())
		}
		if e.count(`SELECT count(*) FROM users`) != 0 || e.count(`SELECT count(*) FROM web_sessions`) != 0 {
			t.Error("a user or a session was stored")
		}
	})

	t.Run("a login stays with the account that used it first", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		location(t, e.signIn(e.newBrowser(), ""))

		// Another account that now holds the same login is refused.
		e.stub.SetUser(githubstub.User{ID: 999, Login: "OctoCat"})
		b := e.newBrowser()
		if got, want := location(t, e.signIn(b, "")), webOrigin+"/?error=login_not_allowed"; got != want {
			t.Errorf("Location = %q, want %q", got, want)
		}
		if b.sessionCookie() != nil || e.count(`SELECT count(*) FROM users`) != 1 {
			t.Error("the second account got in")
		}
		// The first account still signs in.
		e.stub.SetUser(githubstub.User{ID: 583231, Login: "octocat"})
		if got := location(t, e.signIn(e.newBrowser(), "")); got != webOrigin+"/" {
			t.Errorf("Location = %q", got)
		}
	})

	t.Run("a stale pin does not lock out a person on the list of IDs", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{ids: []int64{583231}})
		// An old account still holds the login, because its owner renamed it.
		e.stub.SetUser(githubstub.User{ID: 111, Login: "octocat"})
		other := newSignInEnvOn(t, e, envOptions{logins: []string{"octocat"}})
		location(t, other.signIn(other.newBrowser(), ""))

		e.stub.SetUser(githubstub.User{ID: 583231, Login: "octocat"})
		b := e.newBrowser()
		if got := location(t, e.signIn(b, "")); got != webOrigin+"/" {
			t.Fatalf("Location = %q", got)
		}
		if got := e.me(b).StatusCode; got != http.StatusOK {
			t.Errorf("me = %d", got)
		}
		if n := e.count(`SELECT count(*) FROM users WHERE github_id = 111 AND github_login = '!111'`); n != 1 {
			t.Errorf("the stale row was not cleared")
		}
		if n := e.count(`SELECT count(*) FROM users WHERE github_id = 583231 AND github_login = 'octocat'`); n != 1 {
			t.Errorf("the login does not belong to the person on the list")
		}
	})

	t.Run("many abandoned sign-ins are cleaned from the cookie header", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()
		for range 5 {
			e.start(b, "")
		}
		e.start(b, "")
		if len(b.cookies) != 6 {
			t.Fatalf("cookies = %d, want 6 (five is the limit, the sixth is sent along)", len(b.cookies))
		}
		// The next start finds six cookies: it removes them and sets one.
		resp, _ := e.start(b, "")
		var cleared, set int
		for _, c := range resp.Cookies() {
			if c.MaxAge < 0 {
				cleared++
			} else {
				set++
			}
		}
		if cleared != 6 || set != 1 || len(b.cookies) != 1 {
			t.Errorf("cleared = %d, set = %d, held = %d", cleared, set, len(b.cookies))
		}
	})

	t.Run("a person on the list of IDs signs in under any login", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{logins: []string{"nobody"}, ids: []int64{583231}})
		if got := location(t, e.signIn(e.newBrowser(), "")); got != webOrigin+"/" {
			t.Errorf("Location = %q", got)
		}
		e.stub.SetUser(githubstub.User{ID: 5, Login: "octocat"})
		if got, want := location(t, e.signIn(e.newBrowser(), "")), webOrigin+"/?error=login_not_allowed"; got != want {
			t.Errorf("a login of the list with another ID: Location = %q, want %q", got, want)
		}
	})

	t.Run("an avatar over http is not stored outside local mode", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		e.stub.SetUser(githubstub.User{ID: 583231, Login: "octocat", AvatarURL: "http://avatars.example/a.png"})
		b := e.newBrowser()
		location(t, e.signIn(b, ""))
		var user gen.User
		if err := json.Unmarshal([]byte(e.me(b).Body), &user); err != nil || user.AvatarUrl != "" {
			t.Errorf("avatar = %q, %v", user.AvatarUrl, err)
		}
	})

	t.Run("two sign-ins in one browser do not break each other", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()
		_, first := e.start(b, "/one")
		firstCookie := b.loginCookie()
		_, second := e.start(b, "/two")
		if len(b.cookies) != 2 {
			t.Fatalf("cookies = %d, want one per sign-in", len(b.cookies))
		}
		cbFirst := e.approve(b, first)
		cbSecond := e.approve(b, second)
		if got := location(t, b.do(http.MethodGet, cbSecond, nil)); got != webOrigin+"/two" {
			t.Errorf("second: Location = %q", got)
		}
		if got := location(t, b.do(http.MethodGet, cbFirst, nil)); got != webOrigin+"/one" {
			t.Errorf("first: Location = %q (cookie %s)", got, firstCookie.Name)
		}
		if b.loginCookie() != nil {
			t.Error("a login cookie is left after both callbacks")
		}
	})

	t.Run("a wrong PKCE verifier is refused", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()
		_, authorize := e.start(b, "")
		callback := e.approve(b, authorize)
		if _, err := e.pool.Exec(t.Context(), `UPDATE login_attempts SET code_verifier = $1`, strings.Repeat("v", 43)); err != nil {
			t.Fatalf("update: %v", err)
		}
		if got, want := location(t, b.do(http.MethodGet, callback, nil)), webOrigin+"/?error=unauthenticated"; got != want {
			t.Errorf("Location = %q, want %q", got, want)
		}
		if e.count(`SELECT count(*) FROM web_sessions`) != 0 {
			t.Error("a session was created")
		}
	})

	t.Run("denied access with a valid state uses up the state", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()
		_, authorize := e.start(b, "")
		state := authorize.Query().Get("state")
		cb := e.srv.URL + "/v1/auth/github/callback?error=access_denied&state=" + url.QueryEscape(state)
		if got, want := location(t, b.do(http.MethodGet, cb, nil)), webOrigin+"/?error=unauthenticated"; got != want {
			t.Errorf("Location = %q, want %q", got, want)
		}
		if e.count(`SELECT count(*) FROM login_attempts`) != 0 {
			t.Error("the state is still usable")
		}
	})

	t.Run("the clean-up deletes what expired", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		location(t, e.signIn(e.newBrowser(), ""))
		e.start(e.newBrowser(), "")
		if e.count(`SELECT count(*) FROM web_sessions`) != 1 || e.count(`SELECT count(*) FROM login_attempts`) != 1 {
			t.Fatal("setup failed")
		}
		if err := e.svc.Cleanup(t.Context()); err != nil {
			t.Fatalf("Cleanup: %v", err)
		}
		if e.count(`SELECT count(*) FROM web_sessions`) != 1 || e.count(`SELECT count(*) FROM login_attempts`) != 1 {
			t.Error("the clean-up deleted something that is still valid")
		}
		e.clock.Advance(8 * 24 * time.Hour) // Past the idle timeout.
		if err := e.svc.Cleanup(t.Context()); err != nil {
			t.Fatalf("Cleanup: %v", err)
		}
		if e.count(`SELECT count(*) FROM web_sessions`) != 0 || e.count(`SELECT count(*) FROM login_attempts`) != 0 {
			t.Error("expired rows are left")
		}
	})

	t.Run("a failed update of the last use does not end the request", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{failTouch: true})
		b := e.newBrowser()
		location(t, e.signIn(b, ""))
		e.clock.Advance(2 * time.Minute)
		if got := e.me(b).StatusCode; got != http.StatusOK {
			t.Errorf("me = %d, want 200", got)
		}
		if !strings.Contains(e.logs.String(), "update of the last use") {
			t.Error("the failure was not logged")
		}
	})

	t.Run("odd paths do not get around the session check", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()
		if got := b.do(http.MethodHead, "/v1/me", nil).StatusCode; got != http.StatusUnauthorized {
			t.Errorf("HEAD /me = %d, want 401", got)
		}
		for _, p := range []string{
			"/v1/me/", "/v1%2Fme", "/v1/%2e%2e/v1/me", "/v1/auth/../me",
			"/v1/./me", "/v1//me", "/v1/auth/github/login/", "/v1/ME", "/v1/projects%2F",
		} {
			resp := b.do(http.MethodGet, p, nil)
			if resp.StatusCode == http.StatusOK || strings.Contains(resp.Body, "github_login") {
				t.Errorf("GET %s = %d without a session", p, resp.StatusCode)
				continue
			}
			if resp.StatusCode >= 300 && resp.StatusCode < 400 {
				// A redirect to the clean path leads to the check again.
				next := b.do(http.MethodGet, resp.Header.Get("Location"), nil)
				if next.StatusCode != http.StatusUnauthorized && next.StatusCode != http.StatusNotFound {
					t.Errorf("GET %s redirects to %s = %d", p, resp.Header.Get("Location"), next.StatusCode)
				}
			}
		}
		// The same with a session: the odd paths still reach nothing.
		location(t, e.signIn(b, ""))
		for _, p := range []string{"/v1/me/", "/v1%2Fme"} {
			if resp := b.do(http.MethodGet, p, nil); resp.StatusCode == http.StatusOK {
				t.Errorf("GET %s with a session = 200", p)
			}
		}
	})

	t.Run("a preflight from an allowed origin needs no cookie", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()
		resp := b.do(http.MethodOptions, "/v1/auth/logout", map[string]string{
			"Origin": webOrigin, "Access-Control-Request-Method": "POST",
		})
		if resp.StatusCode != http.StatusNoContent || resp.Header.Get("Access-Control-Allow-Origin") != webOrigin ||
			resp.Header.Get("Access-Control-Allow-Credentials") != "true" {
			t.Errorf("preflight = %d %v", resp.StatusCode, resp.Header)
		}
		resp = b.do(http.MethodOptions, "/v1/auth/logout", map[string]string{
			"Origin": "https://evil.example", "Access-Control-Request-Method": "POST",
		})
		if resp.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Error("a foreign origin got CORS headers")
		}
	})

	t.Run("a login removed from the list loses its session", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()
		location(t, e.signIn(b, ""))

		strict := newSignInEnvOn(t, e, envOptions{logins: []string{"someone-else"}})
		b2 := strict.newBrowser()
		b2.cookies["__Host-session"] = b.sessionCookie()
		if got := strict.me(b2).StatusCode; got != http.StatusUnauthorized {
			t.Errorf("me = %d, want 401", got)
		}
		if n := e.count(`SELECT count(*) FROM web_sessions`); n != 0 {
			t.Errorf("the session of a person who left the list is still stored")
		}
	})

	t.Run("return_to attacks are refused at the start", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		bad := []string{
			"https://evil.example/",
			"http://evil.example",
			"//evil.example",
			"//evil.example/path",
			"/\\evil.example",
			"/a\\b",
			"/a//b",
			"/%2F%2Fevil.example",
			"/a%5Cb",
			"/a/../b",
			"/a/%2e%2E/b",
			"/a/./b",
			"\\\\evil.example",
			"evil.example",
			"javascript:alert(1)",
			"/a\r\nSet-Cookie: x=1",
			"/a\nb",
			"/a\tb",
			"/a\x00b",
			"/a\x7fb",
			"/é",
			" /a",
			"/" + strings.Repeat("a", 512),
		}
		for _, v := range bad {
			t.Run(strings.NewReplacer("\r", "CR", "\n", "LF", "\t", "TAB", "\x00", "NUL", "\x7f", "DEL").Replace(v), func(t *testing.T) {
				e.clock.Advance(time.Minute) // Refused requests count for the rate limit too.
				b := e.newBrowser()
				resp, authorize := e.start(b, v)
				if authorize != nil {
					t.Fatalf("answered with a redirect to %s", authorize)
				}
				if resp.StatusCode != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400", resp.StatusCode)
				}
				if p := problemOf(t, resp); p.Code != gen.ValidationFailed {
					t.Errorf("code = %s", p.Code)
				}
				if len(resp.Cookies()) != 0 || e.count(`SELECT count(*) FROM login_attempts`) != 0 {
					t.Error("a sign-in was started")
				}
			})
		}
		for _, ok := range []string{"/", "/en-US/inbox", "/a/b?x=1&y=%5C#frag", "/a?next=https://evil.example//x"} {
			b := e.newBrowser()
			if got := location(t, e.signIn(b, ok)); got != webOrigin+ok {
				t.Errorf("return_to %q ended at %q", ok, got)
			}
		}
	})

	t.Run("the redirect always goes to the web app", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		for _, returnTo := range []string{"/", "/x", "/a?next=https://evil.example//x"} {
			b := e.newBrowser()
			got := location(t, e.signIn(b, returnTo))
			u, err := url.Parse(got)
			if err != nil || u.Scheme+"://"+u.Host != webOrigin || u.User != nil {
				t.Errorf("return_to %q ended at %q", returnTo, got)
			}
			if got != webOrigin+returnTo {
				t.Errorf("return_to %q ended at %q", returnTo, got)
			}
		}
	})

	t.Run("cookie attributes", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()
		resp := e.signIn(b, "")
		c := assertCookie(t, resp, "__Host-session", true)
		if c.Domain != "" || c.Path != "/" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
			t.Errorf("session cookie = %+v", c)
		}
		raw := resp.Header.Values("Set-Cookie")
		var sessionLine string
		for _, l := range raw {
			if strings.HasPrefix(l, "__Host-session=") {
				sessionLine = l
			}
		}
		for _, want := range []string{"HttpOnly", "Secure", "SameSite=Lax", "Path=/"} {
			if !strings.Contains(sessionLine, want) {
				t.Errorf("Set-Cookie %q lacks %s", sessionLine, want)
			}
		}
		if strings.Contains(strings.ToLower(sessionLine), "domain") {
			t.Errorf("Set-Cookie %q has a Domain", sessionLine)
		}
	})

	t.Run("local development cookies", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{insecure: true})
		b := e.newBrowser()
		resp := e.signIn(b, "")
		c := assertCookie(t, resp, "windkraft_session", false)
		if c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
			t.Errorf("cookie = %+v", c)
		}
		if got := e.me(b).StatusCode; got != http.StatusOK {
			t.Errorf("me = %d", got)
		}
	})

	t.Run("a session ends at its absolute lifetime", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()
		location(t, e.signIn(b, ""))

		// Used every six days, so the idle timeout never fires.
		for range 4 {
			e.clock.Advance(6 * 24 * time.Hour)
			if got := e.me(b).StatusCode; got != http.StatusOK {
				t.Fatalf("me = %d, want 200", got)
			}
		}
		e.clock.Advance(6 * 24 * time.Hour) // Day 30: the lifetime is over.
		if got := e.me(b).StatusCode; got != http.StatusUnauthorized {
			t.Errorf("after the lifetime: me = %d, want 401", got)
		}
		if n := e.count(`SELECT count(*) FROM web_sessions`); n != 0 {
			t.Errorf("the expired session is still stored")
		}
	})

	t.Run("a session ends when it is idle", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()
		location(t, e.signIn(b, ""))

		e.clock.Advance(7*24*time.Hour - time.Minute)
		if got := e.me(b).StatusCode; got != http.StatusOK {
			t.Fatalf("just before the idle timeout: me = %d, want 200", got)
		}
		// The use above moved the time of the last use.
		e.clock.Advance(7*24*time.Hour + time.Second)
		resp := e.me(b)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("after the idle timeout: me = %d, want 401", resp.StatusCode)
		}
		if p := problemOf(t, resp); p.Code != gen.Unauthenticated {
			t.Errorf("code = %s", p.Code)
		}
	})

	t.Run("the time of the last use moves once a minute", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()
		location(t, e.signIn(b, ""))
		seen := func() time.Time {
			var ts time.Time
			if err := e.pool.QueryRow(t.Context(), `SELECT last_seen_at FROM web_sessions`).Scan(&ts); err != nil {
				t.Fatalf("read: %v", err)
			}
			return ts
		}
		start := seen()

		e.clock.Advance(30 * time.Second)
		e.me(b)
		if !seen().Equal(start) {
			t.Error("last_seen_at moved within a minute")
		}
		e.clock.Advance(31 * time.Second)
		e.me(b)
		if got := seen(); !got.Equal(start.Add(61 * time.Second)) {
			t.Errorf("last_seen_at = %v, want %v", got, start.Add(61*time.Second))
		}
	})

	t.Run("logout", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()
		location(t, e.signIn(b, ""))
		token := b.sessionCookie().Value

		// A foreign origin is refused, also with a session.
		resp := b.do(http.MethodPost, "/v1/auth/logout", map[string]string{"Origin": "https://evil.example"})
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("foreign origin: status = %d, want 403", resp.StatusCode)
		}
		if got := e.me(b).StatusCode; got != http.StatusOK {
			t.Fatalf("the session ended without a logout: me = %d", got)
		}

		resp = b.do(http.MethodPost, "/v1/auth/logout", map[string]string{"Origin": webOrigin})
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("logout = %d", resp.StatusCode)
		}
		var cleared *http.Cookie
		for _, c := range resp.Cookies() {
			if c.Name == "__Host-session" {
				cleared = c
			}
		}
		if cleared == nil || cleared.MaxAge >= 0 || cleared.Value != "" || !cleared.Secure || !cleared.HttpOnly || cleared.Path != "/" {
			t.Errorf("the cookie was not cleared: %+v", cleared)
		}
		if n := e.count(`SELECT count(*) FROM web_sessions`); n != 0 {
			t.Errorf("sessions = %d, want 0", n)
		}
		// The old token is dead, also when a client keeps sending it.
		old := e.newBrowser()
		old.put("__Host-session", token)
		if got := e.me(old).StatusCode; got != http.StatusUnauthorized {
			t.Errorf("after logout: me = %d, want 401", got)
		}
		// Logout without a session is not allowed either.
		resp = b.do(http.MethodPost, "/v1/auth/logout", map[string]string{"Origin": webOrigin})
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("logout without session = %d, want 401", resp.StatusCode)
		}
	})

	t.Run("garbage cookies are refused", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		for _, v := range []string{"", "x", strings.Repeat("a", 43), strings.Repeat("a", 44), strings.Repeat("!", 43)} {
			b := e.newBrowser()
			b.put("__Host-session", v)
			if got := e.me(b).StatusCode; got != http.StatusUnauthorized {
				t.Errorf("cookie %q: me = %d, want 401", v, got)
			}
		}
		// A session cookie under the name of local development is not read.
		b := e.newBrowser()
		location(t, e.signIn(b, ""))
		b.put("windkraft_session", b.sessionCookie().Value)
		delete(b.cookies, "__Host-session")
		if got := e.me(b).StatusCode; got != http.StatusUnauthorized {
			t.Errorf("me = %d, want 401", got)
		}
	})

	t.Run("the login routes are rate limited per client address", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{ipHeader: "X-Real-Ip"})
		from := func(ip, path string) *reply {
			b := e.newBrowser()
			return b.do(http.MethodGet, path, map[string]string{"X-Real-Ip": ip})
		}
		for i := range 30 {
			path := "/v1/auth/github/login"
			if i%2 == 1 {
				path = "/v1/auth/github/callback" // Both routes count into one limit.
			}
			if got := from("203.0.113.7", path).StatusCode; got != http.StatusFound {
				t.Fatalf("request %d = %d, want 302", i+1, got)
			}
		}
		resp := from("203.0.113.7", "/v1/auth/github/login")
		if resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("request 31 = %d, want 429", resp.StatusCode)
		}
		if p := problemOf(t, resp); p.Code != gen.RateLimited {
			t.Errorf("code = %s", p.Code)
		}
		if got := resp.Header.Get("Retry-After"); got != "61" {
			t.Errorf("Retry-After = %q, want 61", got)
		}
		if got := from("203.0.113.8", "/v1/auth/github/login").StatusCode; got != http.StatusFound {
			t.Errorf("another address = %d, want 302", got)
		}
		// Other routes do not count.
		b := e.newBrowser()
		if got := b.do(http.MethodGet, "/v1/me", map[string]string{"X-Real-Ip": "203.0.113.7"}).StatusCode; got != http.StatusUnauthorized {
			t.Errorf("me from the limited address = %d, want 401", got)
		}
		e.clock.Advance(61 * time.Second)
		if got := from("203.0.113.7", "/v1/auth/github/login").StatusCode; got != http.StatusFound {
			t.Errorf("after the window = %d, want 302", got)
		}
	})

	t.Run("the last line of the address header and its last entry count", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{ipHeader: "X-Forwarded-For"})
		var last int
		for i := range 31 {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, e.srv.URL+"/v1/auth/github/login", nil)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			// The client chooses the first line and the first entries. The proxy adds the last.
			req.Header.Add("X-Forwarded-For", "198.51.100."+strconv.Itoa(i+1))
			req.Header.Add("X-Forwarded-For", "192.0.2."+strconv.Itoa(i+1)+", 203.0.113.50")
			resp, err := e.newBrowser().client.Do(req)
			if err != nil {
				t.Fatalf("do: %v", err)
			}
			_ = resp.Body.Close()
			last = resp.StatusCode
		}
		if last != http.StatusTooManyRequests {
			t.Errorf("request 31 = %d, want 429", last)
		}
	})

	t.Run("a spoofed address header does not count without the setting", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		b := e.newBrowser()
		var last int
		for i := range 31 {
			last = b.do(http.MethodGet, "/v1/auth/github/login", map[string]string{"X-Forwarded-For": "198.51.100." + string(rune('0'+i%10))}).StatusCode
		}
		if last != http.StatusTooManyRequests {
			t.Errorf("request 31 = %d, want 429", last)
		}
	})

	t.Run("neither the client secret nor a token reaches a log line or an answer", func(t *testing.T) {
		e := newSignInEnv(t, pool, envOptions{})
		var secrets []string
		var answers []string
		record := func(resp *reply) {
			for _, c := range resp.Cookies() {
				if c.Name == "__Host-session" || strings.HasPrefix(c.Name, "__Host-login-") {
					secrets = append(secrets, c.Value)
				}
			}
			answers = append(answers, resp.Header.Get("Location"), resp.Body)
		}

		// A success, a failed exchange, a refused login and a bad state.
		b := e.newBrowser()
		_, authorize := e.start(b, "")
		secrets = append(secrets, authorize.Query().Get("state"))
		cb := e.approve(b, authorize)
		cbURL, err := url.Parse(cb)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		secrets = append(secrets, cbURL.Query().Get("code"))
		record(b.do(http.MethodGet, cb, nil))
		record(e.me(b))

		e.stub.FailTokenExchange(true)
		record(e.signIn(e.newBrowser(), ""))
		e.stub.FailTokenExchange(false)

		e.stub.SetUser(githubstub.User{ID: 9, Login: "mallory"})
		record(e.signIn(e.newBrowser(), ""))

		record(e.newBrowser().do(http.MethodGet, "/v1/auth/github/callback?code=abc&state=def", nil))

		logs := e.logs.String()
		if !strings.Contains(logs, "sign-in failed") {
			t.Fatal("the failures were not logged: the test proves nothing")
		}
		secrets = append(secrets, clientSecret)
		for _, s := range secrets {
			if s == "" {
				continue
			}
			if strings.Contains(logs, s) {
				t.Errorf("a secret reached the log: %.6s...", s)
			}
		}
		for _, a := range answers {
			if strings.Contains(a, clientSecret) {
				t.Error("the client secret reached an answer")
			}
		}
		if strings.Contains(logs, "access_token") || strings.Contains(logs, "stub_") {
			t.Error("an access token reached the log")
		}
	})
}

func (e *signInEnv) clearSessions() {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), `TRUNCATE web_sessions, login_attempts`); err != nil {
		e.t.Fatalf("truncate: %v", err)
	}
}

// failTouchDB fails the update of the last use of a session.
type failTouchDB struct{ auth.DB }

func (d failTouchDB) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if strings.Contains(sql, "SET last_seen_at") || strings.Contains(sql, "SET last_used_at") {
		return pgconn.CommandTag{}, errors.New("simulated failure")
	}
	return d.DB.Exec(ctx, sql, args...)
}

// newSignInEnvOn builds a second server over the same database, without
// emptying it.
func newSignInEnvOn(t *testing.T, e *signInEnv, o envOptions) *signInEnv {
	t.Helper()
	cfg := e.cfg
	cfg.AllowedLogins = o.logins
	svc, err := auth.New(auth.Options{Config: cfg, Origin: webOrigin, DB: e.pool, Now: e.clock.Now, HTTPClient: e.github})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	h, err := httpserver.New(httpserver.Options{
		Logger:         slog.New(slog.DiscardHandler),
		Metrics:        httpserver.NewMetrics(),
		AllowedOrigins: []string{webOrigin},
		AllowedHosts:   []string{"127.0.0.1"},
		API:            &httpserver.API{Server: httpserver.Server{Auth: svc, ServerVersion: o.version}},
		Sessions:       svc,
		Tokens:         svc,
	})
	if err != nil {
		t.Fatalf("httpserver.New: %v", err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	out := *e
	out.srv = srv
	return &out
}

// assertCookie checks the attributes every cookie of the service has and
// returns the cookie. It fails when the answer sets none of that name.
func assertCookie(t *testing.T, resp *reply, name string, secure bool) *http.Cookie {
	t.Helper()
	for _, c := range resp.Cookies() {
		if c.Name != name || c.MaxAge < 0 {
			continue
		}
		if !c.HttpOnly || c.Secure != secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" {
			t.Errorf("cookie %s has wrong attributes: %+v", name, c)
		}
		return c
	}
	t.Fatalf("the answer sets no cookie %q: %v", name, resp.Header.Values("Set-Cookie"))
	return nil
}
