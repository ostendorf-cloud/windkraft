// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

// call sends a request with a JSON body, with the session cookie, a bearer
// token or neither. A request with a cookie carries the Origin of the web app,
// like a browser sends it.
func (e *signInEnv) call(cookie *http.Cookie, bearer, method, path string, body any) *reply {
	e.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("encode body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(e.t.Context(), method, e.srv.URL+path, reader)
	if err != nil {
		e.t.Fatalf("build request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
		req.Header.Set("Origin", webOrigin)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := (&http.Client{Transport: e.srv.Client().Transport, Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	data, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		e.t.Fatalf("read body: %v", err)
	}
	return &reply{StatusCode: resp.StatusCode, Header: resp.Header, Body: string(data)}
}

func decodeReply[T any](t *testing.T, r *reply, status int) T {
	t.Helper()
	if r.StatusCode != status {
		t.Fatalf("status = %d, want %d: %s", r.StatusCode, status, r.Body)
	}
	var v T
	if err := json.Unmarshal([]byte(r.Body), &v); err != nil {
		t.Fatalf("decode %q: %v", r.Body, err)
	}
	return v
}

func tokenAPI(t *testing.T, pool *pgxpool.Pool, svc *auth.Service) *httpserver.API {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	api, err := httpserver.NewAPI(pool, svc, logger, engine.NewService(engine.Options{Pool: pool, Logger: logger}))
	if err != nil {
		t.Fatal(err)
	}
	return api
}

// newTokenEnv signs octocat in and returns the environment with the session cookie.
func newTokenEnv(t *testing.T, pool *pgxpool.Pool) (*signInEnv, *http.Cookie) {
	t.Helper()
	e := newSignInEnv(t, pool, envOptions{router: func(o *httpserver.Options) {
		svc, ok := o.Sessions.(*auth.Service)
		if !ok {
			t.Fatal("expected auth service")
		}
		o.API = tokenAPI(t, pool, svc)
	}})
	b := e.newBrowser()
	e.signIn(b, "")
	cookie := b.sessionCookie()
	if cookie == nil {
		t.Fatal("the sign-in set no session cookie")
	}
	return e, cookie
}

func (e *signInEnv) createToken(cookie *http.Cookie, name string, days any) *reply {
	e.t.Helper()
	return e.call(cookie, "", http.MethodPost, "/v1/me/tokens", map[string]any{"name": name, "expires_in_days": days})
}

func openPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := dbtest.New(t)
	if err := db.Migrate(t.Context(), dsn, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := db.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestAPITokens(t *testing.T) {
	t.Parallel()
	pool := openPool(t)

	// The subtests share one database and run one after the other.
	t.Run("create, use, list and revoke", func(t *testing.T) {
		e, cookie := newTokenEnv(t, pool)

		created := decodeReply[gen.ApiTokenCreated](t, e.createToken(cookie, " claude ", 30), http.StatusCreated)
		if !token.Shape(created.Token, token.PersonalPrefix) {
			t.Fatalf("token %q has the wrong form", created.Token)
		}
		if created.ApiToken.Access != gen.AccessFull || created.ApiToken.Name != "claude" || created.ApiToken.LastUsedAt != nil {
			t.Errorf("row = %+v", created.ApiToken)
		}
		wantExpiry := e.clock.Now().AddDate(0, 0, 30)
		if created.ApiToken.ExpiresAt == nil || !created.ApiToken.ExpiresAt.Equal(wantExpiry) {
			t.Errorf("expires_at = %v, want %v", created.ApiToken.ExpiresAt, wantExpiry)
		}
		if n := e.count(`SELECT count(*) FROM api_tokens WHERE token_hash = $1`, token.Hash(created.Token)); n != 1 {
			t.Errorf("%d rows hold the hash", n)
		}
		if n := e.count(`SELECT count(*) FROM api_tokens WHERE position($1 in name) > 0 OR position($1 in encode(token_hash, 'hex')) > 0`, created.Token); n != 0 {
			t.Error("the table holds the token")
		}

		// The full token identifies its owner.
		me := decodeReply[gen.User](t, e.call(nil, created.Token, http.MethodGet, "/v1/me", nil), http.StatusOK)
		if me.GithubLogin != "octocat" {
			t.Errorf("me = %+v", me)
		}
		list := decodeReply[gen.ApiTokenList](t, e.call(cookie, "", http.MethodGet, "/v1/me/tokens", nil), http.StatusOK)
		if len(list.Items) != 1 || list.Items[0].Id != created.ApiToken.Id || list.Items[0].LastUsedAt == nil {
			t.Fatalf("list = %+v", list)
		}
		if strings.Contains(e.call(cookie, "", http.MethodGet, "/v1/me/tokens", nil).Body, created.Token) {
			t.Error("the list holds the token")
		}

		del := e.call(cookie, "", http.MethodDelete, "/v1/me/tokens/"+created.ApiToken.Id.String(), nil)
		if del.StatusCode != http.StatusNoContent {
			t.Fatalf("delete = %d: %s", del.StatusCode, del.Body)
		}
		if got := e.call(nil, created.Token, http.MethodGet, "/v1/me", nil); got.StatusCode != http.StatusUnauthorized {
			t.Errorf("a revoked token answers %d", got.StatusCode)
		}
		p := problemOf(t, e.call(cookie, "", http.MethodDelete, "/v1/me/tokens/"+created.ApiToken.Id.String(), nil))
		if p.Code != gen.NotFound {
			t.Errorf("a second delete answers %s", p.Code)
		}
	})

	t.Run("a token does not manage tokens", func(t *testing.T) {
		e, cookie := newTokenEnv(t, pool)
		created := decodeReply[gen.ApiTokenCreated](t, e.createToken(cookie, "claude", nil), http.StatusCreated)
		if created.ApiToken.ExpiresAt != nil {
			t.Errorf("a token without a lifetime expires at %v", created.ApiToken.ExpiresAt)
		}
		id := created.ApiToken.Id.String()
		for name, tt := range map[string]struct {
			method, path string
			body         any
		}{
			"list":   {http.MethodGet, "/v1/me/tokens", nil},
			"create": {http.MethodPost, "/v1/me/tokens", map[string]any{"name": "x", "expires_in_days": 30}},
			"delete": {http.MethodDelete, "/v1/me/tokens/" + id, nil},
			"logout": {http.MethodPost, "/v1/auth/logout", nil},
		} {
			r := e.call(nil, created.Token, tt.method, tt.path, tt.body)
			if r.StatusCode != http.StatusForbidden || problemOf(t, r).Code != gen.SessionRequired {
				t.Errorf("%s with a token = %d: %s", name, r.StatusCode, r.Body)
			}
		}
		if n := e.count(`SELECT count(*) FROM api_tokens`); n != 1 {
			t.Errorf("%d tokens, want 1", n)
		}
	})

	t.Run("a token steers tasks", func(t *testing.T) {
		e, cookie := newTokenEnv(t, pool)
		created := decodeReply[gen.ApiTokenCreated](t, e.createToken(cookie, "claude", nil), http.StatusCreated)
		id := uuid.NewString()
		inbox := decodeReply[gen.InboxList](t, e.call(nil, created.Token, http.MethodGet, "/v1/inbox", nil), http.StatusOK)
		if inbox.Items == nil || len(inbox.Items) != 0 {
			t.Errorf("expected empty inbox, got %+v", inbox)
		}
		// Each operation must reach the lookup of the missing task.
		for name, tt := range map[string]struct {
			method, path string
			body         any
		}{
			"respond":        {http.MethodPost, "/v1/tasks/" + id + "/respond", map[string]any{"request_id": id, "outcome": "approve"}},
			"create comment": {http.MethodPost, "/v1/tasks/" + id + "/comments", map[string]any{"body": "hi"}},
			"list comments":  {http.MethodGet, "/v1/tasks/" + id + "/comments", nil},
			"move":           {http.MethodPost, "/v1/tasks/" + id + "/move", map[string]any{"step_key": "implement"}},
			"escalate":       {http.MethodPost, "/v1/tasks/" + id + "/pass-on", map[string]any{"reason": "Sign in."}},
			"retry":          {http.MethodPost, "/v1/tasks/" + id + "/retry", nil},
			"start anyway":   {http.MethodPost, "/v1/tasks/" + id + "/start-anyway", nil},
			"cancel":         {http.MethodPost, "/v1/tasks/" + id + "/cancel", nil},
			"get":            {http.MethodGet, "/v1/tasks/" + id, nil},
		} {
			r := e.call(nil, created.Token, tt.method, tt.path, tt.body)
			if r.StatusCode != http.StatusNotFound || problemOf(t, r).Code != gen.NotFound {
				t.Errorf("%s: expected missing task, got %d %s", name, r.StatusCode, r.Body)
			}
		}
	})

	t.Run("bad credentials", func(t *testing.T) {
		e, cookie := newTokenEnv(t, pool)
		created := decodeReply[gen.ApiTokenCreated](t, e.createToken(cookie, "claude", 90), http.StatusCreated)
		runnerToken, _, err := token.Generate()
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		unknown, _, err := token.GeneratePersonal()
		if err != nil {
			t.Fatalf("GeneratePersonal: %v", err)
		}
		for name, bearer := range map[string]string{
			"unknown":           unknown,
			"runner token":      runnerToken,
			"session":           cookie.Value,
			"malformed":         "wkp_short",
			"invalid character": "wkp_" + strings.Repeat("a", 42) + "!",
			"altered":           created.Token[:len(created.Token)-1] + "x",
		} {
			// A valid session cookie does not rescue a bad header.
			r := e.call(cookie, bearer, http.MethodGet, "/v1/me", nil)
			if r.StatusCode != http.StatusUnauthorized || problemOf(t, r).Code != gen.Unauthenticated {
				t.Errorf("%s = %d: %s", name, r.StatusCode, r.Body)
			}
			if strings.Contains(r.Body, bearer) || strings.Contains(e.logs.String(), bearer) {
				t.Errorf("%s: the credential reached the answer or the log", name)
			}
		}
		for name, header := range map[string]string{
			"basic":       "Basic " + created.Token,
			"no scheme":   created.Token,
			"empty value": "Bearer ",
		} {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, e.srv.URL+"/v1/me", nil)
			if err != nil {
				t.Fatalf("build request: %v", err)
			}
			req.Header.Set("Authorization", header)
			resp, err := e.srv.Client().Do(req)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("%s = %d, want 401", name, resp.StatusCode)
			}
		}
		// The cookie still works without the header.
		if r := e.call(cookie, "", http.MethodGet, "/v1/me", nil); r.StatusCode != http.StatusOK {
			t.Errorf("the session = %d", r.StatusCode)
		}
		// The token is not a cookie.
		//nolint:gosec // A test cookie that is only sent.
		if r := e.call(&http.Cookie{Name: "__Host-session", Value: created.Token}, "", http.MethodGet, "/v1/me", nil); r.StatusCode != http.StatusUnauthorized {
			t.Errorf("a token in the cookie = %d", r.StatusCode)
		}
	})

	t.Run("the request is validated", func(t *testing.T) {
		e, cookie := newTokenEnv(t, pool)
		for name, tt := range map[string]struct {
			name string
			days any
			want int
		}{
			"7 days":       {"x", 7, http.StatusBadRequest},
			"zero days":    {"x", 0, http.StatusBadRequest},
			"negative":     {"x", -1, http.StatusBadRequest},
			"a string":     {"x", "90", http.StatusBadRequest},
			"empty name":   {"", 30, http.StatusBadRequest},
			"blank name":   {"   ", 30, http.StatusBadRequest},
			"long name":    {strings.Repeat("a", 101), 30, http.StatusBadRequest},
			"longest name": {strings.Repeat("ä", 100), 30, http.StatusCreated},
			"90 days":      {"x", 90, http.StatusCreated},
			"365 days":     {"x", 365, http.StatusCreated},
			"unlimited":    {"x", nil, http.StatusCreated},
			"30 days":      {"x", 30, http.StatusCreated},
		} {
			if r := e.createToken(cookie, tt.name, tt.days); r.StatusCode != tt.want {
				t.Errorf("%s = %d, want %d: %s", name, r.StatusCode, tt.want, r.Body)
			}
		}
		// The field is required.
		if r := e.call(cookie, "", http.MethodPost, "/v1/me/tokens", map[string]any{"name": "x"}); r.StatusCode != http.StatusBadRequest {
			t.Errorf("a request without expires_in_days = %d", r.StatusCode)
		}
		if r := e.call(cookie, "", http.MethodDelete, "/v1/me/tokens/not-a-uuid", nil); r.StatusCode != http.StatusBadRequest {
			t.Errorf("a bad ID = %d", r.StatusCode)
		}
	})

	t.Run("the limit", func(t *testing.T) {
		e, cookie := newTokenEnv(t, pool)
		for i := range auth.MaxAPITokens {
			if r := e.createToken(cookie, "token "+strconv.Itoa(i), nil); r.StatusCode != http.StatusCreated {
				t.Fatalf("token %d = %d: %s", i, r.StatusCode, r.Body)
			}
		}
		r := e.createToken(cookie, "one too many", nil)
		if r.StatusCode != http.StatusConflict || problemOf(t, r).Code != gen.TokenLimitReached {
			t.Fatalf("the 51st = %d: %s", r.StatusCode, r.Body)
		}
		// A revoked token makes room.
		list := decodeReply[gen.ApiTokenList](t, e.call(cookie, "", http.MethodGet, "/v1/me/tokens", nil), http.StatusOK)
		if len(list.Items) != auth.MaxAPITokens {
			t.Fatalf("%d tokens listed", len(list.Items))
		}
		if list.Items[0].Name != "token 49" {
			t.Errorf("the list starts with %q, want the newest", list.Items[0].Name)
		}
		e.call(cookie, "", http.MethodDelete, "/v1/me/tokens/"+list.Items[0].Id.String(), nil)
		if r := e.createToken(cookie, "again", nil); r.StatusCode != http.StatusCreated {
			t.Errorf("after a revoke = %d", r.StatusCode)
		}
	})

	t.Run("the limit holds for requests at once", func(t *testing.T) {
		e, _ := newTokenEnv(t, pool)
		user, err := e.svcUser()
		if err != nil {
			t.Fatal(err)
		}
		results := make(chan error, 80)
		for range 80 {
			go func() {
				_, _, err := e.svc.CreateAPIToken(t.Context(), user, "x", nil, "full")
				results <- err
			}()
		}
		var created, refused int
		for range 80 {
			switch err := <-results; {
			case err == nil:
				created++
			case errors.Is(err, auth.ErrTokenLimit):
				refused++
			default:
				t.Errorf("CreateAPIToken: %v", err)
			}
		}
		if created != auth.MaxAPITokens || refused != 30 {
			t.Errorf("created %d, refused %d", created, refused)
		}
	})

	t.Run("a person manages their own tokens only", func(t *testing.T) {
		e, cookie := newTokenEnv(t, pool)
		created := decodeReply[gen.ApiTokenCreated](t, e.createToken(cookie, "mine", nil), http.StatusCreated)
		other := uuid.New()
		if _, err := pool.Exec(t.Context(), `INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at)
			VALUES ($1, 99, 'other', 'https://example.com/a.png', now(), now())`, other); err != nil {
			t.Fatalf("insert user: %v", err)
		}
		if err := e.svc.DeleteAPIToken(t.Context(), auth.User{ID: other}, created.ApiToken.Id); !errors.Is(err, auth.ErrTokenNotFound) {
			t.Errorf("another person revoked the token: %v", err)
		}
		if list, err := e.svc.ListAPITokens(t.Context(), auth.User{ID: other}); err != nil || len(list) != 0 {
			t.Errorf("another person lists %v, %v", list, err)
		}
		if r := e.call(nil, created.Token, http.MethodGet, "/v1/me", nil); r.StatusCode != http.StatusOK {
			t.Errorf("the token = %d", r.StatusCode)
		}
	})
}

func (e *signInEnv) svcUser() (auth.User, error) {
	var u auth.User
	err := e.pool.QueryRow(e.t.Context(), `SELECT id, github_id, github_login, avatar_url FROM users LIMIT 1`).
		Scan(&u.ID, &u.GitHubID, &u.Login, &u.AvatarURL)
	return u, err
}

func TestAuthenticateToken(t *testing.T) {
	t.Parallel()
	pool := openPool(t)

	t.Run("expiry, owner and last use", func(t *testing.T) {
		e, _ := newTokenEnv(t, pool)
		ctx := t.Context()
		user, err := e.svcUser()
		if err != nil {
			t.Fatal(err)
		}
		month := 30
		short, _, err := e.svc.CreateAPIToken(ctx, user, "short", &month, "full")
		if err != nil {
			t.Fatalf("CreateAPIToken: %v", err)
		}
		forever, row, err := e.svc.CreateAPIToken(ctx, user, "forever", nil, "full")
		if err != nil {
			t.Fatalf("CreateAPIToken: %v", err)
		}
		lastUsed := func() *time.Time {
			var at *time.Time
			if err := pool.QueryRow(ctx, `SELECT last_used_at FROM api_tokens WHERE id = $1`, row.ID).Scan(&at); err != nil {
				t.Fatalf("read last_used_at: %v", err)
			}
			return at
		}

		if lastUsed() != nil {
			t.Error("a new token was used")
		}
		got, id, err := e.svc.AuthenticateToken(ctx, forever)
		if err != nil || got.Login != "octocat" || id.ID != row.ID {
			t.Fatalf("AuthenticateToken = %+v, %v, %v", got, id, err)
		}
		first := lastUsed()
		if first == nil || !first.Equal(e.clock.Now()) {
			t.Fatalf("last_used_at = %v, want %v", first, e.clock.Now())
		}

		// Within a minute the row is not written again.
		e.clock.Advance(59 * time.Second)
		if _, _, err := e.svc.AuthenticateToken(ctx, forever); err != nil {
			t.Fatalf("AuthenticateToken: %v", err)
		}
		if got := lastUsed(); got == nil || !got.Equal(*first) {
			t.Errorf("last_used_at moved to %v within a minute", got)
		}
		e.clock.Advance(time.Second)
		if _, _, err := e.svc.AuthenticateToken(ctx, forever); err != nil {
			t.Fatalf("AuthenticateToken: %v", err)
		}
		if got := lastUsed(); got == nil || !got.Equal(e.clock.Now()) {
			t.Errorf("last_used_at = %v after a minute, want %v", got, e.clock.Now())
		}

		// The lifetime ends at the second.
		e.clock.Advance(30*24*time.Hour - 61*time.Second)
		if _, _, err := e.svc.AuthenticateToken(ctx, short); err != nil {
			t.Errorf("a token one second before its end: %v", err)
		}
		e.clock.Advance(time.Second)
		if _, _, err := e.svc.AuthenticateToken(ctx, short); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("a token at its end: %v", err)
		}
		if r := e.call(nil, short, http.MethodGet, "/v1/me", nil); r.StatusCode != http.StatusUnauthorized {
			t.Errorf("an expired token answers %d", r.StatusCode)
		}
		if _, _, err := e.svc.AuthenticateToken(ctx, forever); err != nil {
			t.Errorf("a token without a lifetime: %v", err)
		}

		// The owner leaves the list: the token stops, and works again when they return.
		cfg := e.cfg
		cfg.AllowedLogins = []string{"someone-else"}
		svc, err := auth.New(auth.Options{Config: cfg, Origin: webOrigin, DB: pool, Now: e.clock.Now})
		if err != nil {
			t.Fatalf("auth.New: %v", err)
		}
		if _, _, err := svc.AuthenticateToken(ctx, forever); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("a token of a person who left the list: %v", err)
		}
		if _, _, err := e.svc.AuthenticateToken(ctx, forever); err != nil {
			t.Errorf("the token of a person on the list: %v", err)
		}

		// The tokens go with the person.
		if _, err := pool.Exec(ctx, `DELETE FROM web_sessions`); err != nil {
			t.Fatalf("delete sessions: %v", err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, user.ID); err != nil {
			t.Fatalf("delete the user: %v", err)
		}
		if n := e.count(`SELECT count(*) FROM api_tokens`); n != 0 {
			t.Errorf("%d tokens outlive their owner", n)
		}
	})

	t.Run("a failed update of the last use does not refuse the token", func(t *testing.T) {
		e, _ := newTokenEnv(t, pool)
		user, err := e.svcUser()
		if err != nil {
			t.Fatal(err)
		}
		tok, _, err := e.svc.CreateAPIToken(t.Context(), user, "x", nil, "full")
		if err != nil {
			t.Fatalf("CreateAPIToken: %v", err)
		}
		svc, err := auth.New(auth.Options{Config: e.cfg, Origin: webOrigin, DB: failTouchDB{pool}, Now: e.clock.Now})
		if err != nil {
			t.Fatalf("auth.New: %v", err)
		}
		if _, _, err := svc.AuthenticateToken(t.Context(), tok); err != nil {
			t.Errorf("AuthenticateToken: %v", err)
		}
	})

	t.Run("refused values never reach the database", func(t *testing.T) {
		svc, err := auth.New(auth.Options{Config: config.Auth{}, Origin: webOrigin, DB: &noDB{}})
		if err != nil {
			t.Fatalf("auth.New: %v", err)
		}
		for name, value := range map[string]string{
			"empty":        "",
			"no prefix":    strings.Repeat("a", 47),
			"runner token": token.Prefix + strings.Repeat("a", 43),
			"short":        token.PersonalPrefix + "abc",
			"long":         token.PersonalPrefix + strings.Repeat("a", 44),
			"bad letters":  token.PersonalPrefix + strings.Repeat("!", 43),
		} {
			if _, _, err := svc.AuthenticateToken(t.Context(), value); !errors.Is(err, auth.ErrUnauthenticated) {
				t.Errorf("%s: %v", name, err)
			}
		}
	})
}

func TestLimitedPersonalTokens(t *testing.T) {
	t.Parallel()
	e, cookie := newTokenEnv(t, openPool(t))
	const current = "/v1/me/token"
	create := func(access string) *reply {
		return e.call(cookie, "", "POST", "/v1/me/tokens", map[string]any{"name": "test", "access": access, "expires_in_days": 30})
	}
	decodeReply[gen.Problem](t, create("unknown"), 400)
	decodeReply[gen.Problem](t, e.call(cookie, "", "GET", current, nil), 404)
	decodeReply[gen.Problem](t, e.call(nil, "invalid", "GET", current, nil), 401)
	for _, access := range []string{"full", "read", "create_tasks"} {
		created := decodeReply[gen.ApiTokenCreated](t, create(access), 201)
		list := decodeReply[gen.ApiTokenList](t, e.call(cookie, "", "GET", "/v1/me/tokens", nil), 200)
		if string(created.ApiToken.Access) != access || len(list.Items) != 1 || list.Items[0].Access != created.ApiToken.Access {
			t.Fatal("wrong access")
		}
		call := func(method, path string) *reply { return e.call(nil, created.Token, method, path, nil) }
		got := decodeReply[map[string]string](t, call("GET", current), 200)
		if len(got) != 1 || got["access"] != access {
			t.Error("wrong current token response")
		}
		forbidden := func(method, path string) {
			if p := decodeReply[gen.Problem](t, call(method, path), 403); p.Code != gen.Forbidden {
				t.Errorf("%s: %v", path, p.Code)
			}
		}
		switch access {
		case "read":
			decodeReply[gen.User](t, call("GET", "/v1/me"), 200)
			forbidden("POST", "/v1/tasks")
			forbidden("GET", "/v1/me/tokens")
		case "create_tasks":
			forbidden("GET", "/v1/tasks")
			forbidden("GET", "/v1/me")
			if list := decodeReply[gen.ProjectList](t, call("GET", "/v1/projects"), http.StatusOK); list.Items == nil || len(list.Items) != 0 {
				t.Errorf("expected empty projects, got %+v", list)
			}
		}
		if r := e.call(cookie, "", "DELETE", "/v1/me/tokens/"+created.ApiToken.Id.String(), nil); r.StatusCode != 204 {
			t.Fatal(r.StatusCode)
		}
		decodeReply[gen.Problem](t, call("GET", current), 401)
	}
	expired := decodeReply[gen.ApiTokenCreated](t, create("read"), 201)
	e.clock.Advance(31 * 24 * time.Hour)
	decodeReply[gen.Problem](t, e.call(nil, expired.Token, "GET", current, nil), 401)
	decodeReply[gen.Problem](t, e.call(nil, expired.Token, "POST", "/v1/tasks", nil), 401)
}
