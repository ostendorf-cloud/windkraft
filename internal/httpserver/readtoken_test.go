// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

// readAuth accepts one read token and remembers the requests it checked.
type readAuth struct {
	good  string
	run   uuid.UUID
	calls int
}

func (a *readAuth) AuthenticateRunRead(r *http.Request) (uuid.UUID, bool, error) {
	a.calls++
	if r.Header.Get("Authorization") != "Bearer "+a.good {
		return uuid.Nil, false, auth.ErrUnauthenticated
	}
	return a.run, false, nil
}

// noSession refuses every session, so only the read token can let a request in.
type noSession struct{}

func (noSession) CheckSession(context.Context, string) error {
	return auth.ErrUnauthenticated
}

func (noSession) Authenticate(context.Context, string) (auth.User, uuid.UUID, error) {
	return auth.User{}, uuid.Nil, auth.ErrUnauthenticated
}

func (noSession) SessionCookieName() string { return "__Host-session" }

const goodReadToken = "wkt_good"

func readHandler(t *testing.T, a httpserver.RunReadAuthenticator, routes ...httpserver.Route) http.Handler {
	t.Helper()
	h, _, _ := newTestHandler(t, func(o *httpserver.Options) {
		o.Sessions = noSession{}
		o.RunReadAuth = a
		o.Routes = routes
	})
	return h
}

func withReadToken(tok string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + tok}
}

func TestReadTokenOpensTheListedReadRoutes(t *testing.T) {
	t.Parallel()

	h, _, _ := newTestHandler(t, func(o *httpserver.Options) {
		o.Sessions = noSession{}
		o.RunReadAuth = &readAuth{good: goodReadToken, run: uuid.New()}
		o.API = tokenAPI(t, openPool(t), nil)
	})
	id := uuid.NewString()
	for _, tt := range []struct {
		path    string
		status  int
		content string
	}{
		{"/v1/priority-groups", http.StatusOK, `"items":[]`},
		{"/v1/projects", http.StatusOK, `"items":[]`},
		{"/v1/projects/" + id, http.StatusNotFound, `"code":"not_found"`},
		{"/v1/projects/" + id + "/board", http.StatusNotFound, `"code":"not_found"`},
		{"/v1/workflows", http.StatusOK, `"items":[]`},
		{"/v1/workflows/" + id, http.StatusNotFound, `"code":"not_found"`},
		{"/v1/workflows/" + id + "/export", http.StatusNotFound, `"code":"not_found"`},
		{"/v1/runners", http.StatusOK, `"items":[]`},
		{"/v1/runners/" + id, http.StatusNotFound, `"code":"not_found"`},
		{"/v1/tasks", http.StatusOK, `"items":[]`},
		{"/v1/tasks/similar?title=x", http.StatusOK, `"items":[]`},
		{"/v1/tasks/" + id, http.StatusNotFound, `"code":"not_found"`},
		{"/v1/tasks/" + id + "/comments", http.StatusNotFound, `"code":"not_found"`},
		{"/v1/inbox", http.StatusOK, `"items":[]`},
		{"/v1/sessions", http.StatusOK, `"items":[]`},
		{"/v1/sessions/" + id, http.StatusNotFound, `"code":"not_found"`},
		{"/v1/scheduler", http.StatusOK, `"agent_types":[`},
		{"/v1/releases", http.StatusOK, `"items":[]`},
		{"/v1/projects/" + id + "/releases", http.StatusNotFound, `"code":"not_found"`},
		{"/v1/projects/" + id + "/releases/next", http.StatusNotFound, `"code":"not_found"`},
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			t.Run(method+" "+tt.path, func(t *testing.T) {
				rec := do(h, method, tt.path, nil, withReadToken(goodReadToken))
				checkResponse(t, rec, tt.status, tt.content)
			})
		}
	}
}

func TestReadTokenRefusesWritesAndClosedRoutes(t *testing.T) {
	t.Parallel()

	h := readHandler(t, &readAuth{good: goodReadToken, run: uuid.New()})
	id := uuid.NewString()
	tests := []struct{ method, path string }{
		{http.MethodPost, "/v1/tasks"},
		{http.MethodPost, "/v1/tasks/target-release"},
		{http.MethodPost, "/v1/projects/" + id + "/lift-merge-hold"},
		{http.MethodPost, "/v1/tasks/" + id + "/start-anyway"},
		{http.MethodPost, "/v1/tasks/" + id + "/reopen"},
		{http.MethodPost, "/v1/tasks/" + id + "/pass-on"},
		{http.MethodPut, "/v1/tasks/" + id + "/level"},
		{http.MethodPost, "/v1/projects/" + id + "/releases/0.9.0/publish"},
		{http.MethodPost, "/v1/tasks/" + id + "/comments"},
		{http.MethodPatch, "/v1/tasks/" + id},
		{http.MethodPost, "/v1/priority-groups"},
		{http.MethodPatch, "/v1/priority-groups/" + id},
		{http.MethodDelete, "/v1/priority-groups/" + id},
		{http.MethodPut, "/v1/projects/" + id + "/priority-group"},
		{http.MethodGet, "/v1/tasks/" + id + "/opinions"},
		{http.MethodPost, "/v1/tasks/" + id + "/opinions"},
		{http.MethodPut, "/v1/runners/" + id},
		{http.MethodDelete, "/v1/projects/" + id},
		{http.MethodPost, "/v1/runners/" + id + "/rotate-token"},
		{http.MethodGet, "/v1/me"},
		{http.MethodGet, "/v1/me/token"},
		{http.MethodGet, "/v1/runner-login"},
		{http.MethodPatch, "/v1/runner-login"},
		{http.MethodDelete, "/v1/runner-login"},
		{http.MethodGet, "/v1/settings"},
		{http.MethodGet, "/v1/push/config"},
		{http.MethodGet, "/v1/push/subscriptions"},
		{http.MethodGet, "/v1/events"},
		{http.MethodGet, "/v1/runs/" + id + "/terminal"},
		{http.MethodGet, "/v1/runs/" + id + "/recording"},
		{http.MethodGet, "/v1/does-not-exist"},
		{http.MethodGet, "/v1/auth/logout"},
	}
	for _, tt := range tests {
		// A browser origin lets the writes past the origin check, so the read
		// token is what refuses them.
		header := withReadToken(goodReadToken)
		header["Origin"] = testOrigin
		rec := do(h, tt.method, tt.path, nil, header)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s with a read token: status %d, want 403", tt.method, tt.path, rec.Code)
			continue
		}
		if p := decodeProblem(t, rec); p.Code != gen.Forbidden {
			t.Errorf("%s %s: code %q, want forbidden", tt.method, tt.path, p.Code)
		}
	}
}

func TestReadTokenOnTheRunnerConnectionIsRefused(t *testing.T) {
	t.Parallel()

	reached := false
	h := readHandler(t, &readAuth{good: goodReadToken, run: uuid.New()}, httpserver.Route{
		Pattern: "GET /v1/runner/connect",
		Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }),
	})
	rec := do(h, http.MethodGet, "/v1/runner/connect", nil, withReadToken(goodReadToken))
	if rec.Code != http.StatusUnauthorized || reached {
		t.Errorf("runner connection with a read token: status %d, reached %v, want 401 and not reached", rec.Code, reached)
	}
}

func TestReadTokenThatIsNotValidIsUnauthenticated(t *testing.T) {
	t.Parallel()

	a := &readAuth{good: goodReadToken, run: uuid.New()}
	h := readHandler(t, a)
	for name, header := range map[string]string{ //nolint:gosec // Made-up tokens of a test.
		"an unknown read token": "Bearer wkt_other",
		"a lower case scheme":   "bearer wkt_other",
	} {
		rec := do(h, http.MethodGet, "/v1/tasks", nil, map[string]string{"Authorization": header})
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, rec.Code)
		}
	}
	// A refused token on a closed route is 401 too: the token is checked first.
	rec := do(h, http.MethodGet, "/v1/settings", nil, withReadToken("wkt_other"))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("unknown token on a closed route: status %d, want 401", rec.Code)
	}
}

func TestRunnerTokenDoesNotOpenTheReadRoutes(t *testing.T) {
	t.Parallel()

	a := &readAuth{good: goodReadToken, run: uuid.New()}
	h := readHandler(t, a)
	rec := do(h, http.MethodGet, "/v1/tasks", nil, withReadToken("wkr_runnertoken"))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("runner token on GET /v1/tasks: status %d, want 401", rec.Code)
	}
	if a.calls != 0 {
		t.Errorf("the read check ran %d times for a runner token", a.calls)
	}
}

func TestReadTokenWithoutACheckIsUnauthenticated(t *testing.T) {
	t.Parallel()

	h := readHandler(t, nil)
	rec := do(h, http.MethodGet, "/v1/tasks", nil, withReadToken(goodReadToken))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("read token without a check: status %d, want 401", rec.Code)
	}
}

func TestReadTokenIsCheckedAloneAndNeverFallsBackToTheCookie(t *testing.T) {
	t.Parallel()

	a := &readAuth{good: goodReadToken, run: uuid.New()}
	h, _, _ := newTestHandler(t, func(o *httpserver.Options) {
		o.Sessions = allowAll{} // every cookie is a valid session
		o.RunReadAuth = a
	})
	header := withReadToken("wkt_other")
	header["Cookie"] = "__Host-session=valid"
	rec := do(h, http.MethodGet, "/v1/tasks", nil, header)
	if rec.Code != http.StatusUnauthorized || a.calls != 1 {
		t.Errorf("bad read token with a valid cookie: status %d, read checks %d, want 401 and one", rec.Code, a.calls)
	}
	if strings.Contains(rec.Body.String(), "wkt_") {
		t.Error("the answer holds the token")
	}
}
