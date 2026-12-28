// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

const (
	personalToken = "wkp_good"
	readToken     = "wkt_good"
)

// noSessions refuses every session, so only a token lets a request in.
type noSessions struct{}

func (noSessions) CheckSession(context.Context, string) error {
	return auth.ErrUnauthenticated
}

func (noSessions) Authenticate(context.Context, string) (auth.User, uuid.UUID, error) {
	return auth.User{}, uuid.Nil, auth.ErrUnauthenticated
}

func (noSessions) SessionCookieName() string { return "__Host-session" }

// fakeTokens accepts one personal token and one read token of a run.
type fakeTokens struct{ user auth.User }

func (f fakeTokens) CheckToken(ctx context.Context, value string) error {
	_, _, err := f.AuthenticateToken(ctx, value)
	return err
}

func (f fakeTokens) AuthenticateToken(_ context.Context, value string) (auth.User, auth.APIToken, error) {
	if value != personalToken {
		return auth.User{}, auth.APIToken{}, auth.ErrUnauthenticated
	}
	return f.user, auth.APIToken{ID: uuid.New(), Access: "full"}, nil
}

func (fakeTokens) AuthenticateRunRead(r *http.Request) (uuid.UUID, bool, error) {
	if r.Header.Get("Authorization") != "Bearer "+readToken {
		return uuid.Nil, false, auth.ErrUnauthenticated
	}
	return uuid.New(), false, nil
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

// turnEnv is a server with a runner and a project.
type turnEnv struct {
	*schedEnv
	project gen.Project
	runner  uuid.UUID
}

func newTurnEnv(t *testing.T) *turnEnv {
	t.Helper()
	e := &turnEnv{schedEnv: newSchedEnv(t)}
	w := e.workflow("flow", "plan")
	e.project = e.schedEnv.project("shop", w.Id)
	e.runner = e.runnerOf("r1", "personal", 4, true)
	return e
}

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
