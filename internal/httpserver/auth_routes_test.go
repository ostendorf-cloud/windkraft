// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

// noDB fails every call. A request without a session must never reach it.
type noDB struct{ calls int }

var errNoDB = errors.New("the database must not be used")

func (d *noDB) Begin(context.Context) (pgx.Tx, error) { d.calls++; return nil, errNoDB }

func (d *noDB) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	d.calls++
	return pgconn.CommandTag{}, errNoDB
}

func (d *noDB) Query(context.Context, string, ...any) (pgx.Rows, error) {
	d.calls++
	return nil, errNoDB
}

func (d *noDB) QueryRow(context.Context, string, ...any) pgx.Row {
	d.calls++
	return errRow{}
}

type errRow struct{}

func (errRow) Scan(...any) error { return errNoDB }

// TestEveryRouteRequiresASession walks every operation of the contract with
// the real session middleware and proves each one answers 401 without a
// session, except the public and enrollment operations. The manual routes
// have their own tests.
func TestEveryRouteRequiresASession(t *testing.T) {
	t.Parallel()

	openOperations := map[string]struct {
		status  int
		content string
	}{
		"startGithubLogin":     {http.StatusFound, ""},
		"finishGithubLogin":    {http.StatusFound, ""},
		"getInstance":          {http.StatusOK, `"label":null`},
		"getHostInstallScript": {http.StatusOK, "test"},
		"enrollHost":           {http.StatusCreated, `"host_id":`},
	}
	db := &noDB{}
	svc, err := auth.New(auth.Options{
		Config: config.Auth{AllowedLogins: []string{"octocat"}, SessionLifetime: time.Hour, SessionIdleTimeout: time.Hour},
		Origin: testOrigin,
		DB:     db,
	})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	h, err := httpserver.New(httpserver.Options{
		Logger:         slog.New(slog.DiscardHandler),
		Metrics:        httpserver.NewMetrics(),
		AllowedOrigins: []string{testOrigin},
		AllowedHosts:   []string{testHost},
		API:            openAPI{&httpserver.API{Server: httpserver.Server{Auth: svc}}},
		Sessions:       svc,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatalf("load the embedded spec: %v", err)
	}
	var protectedRoutes, open int
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			if slices.Contains(handByHand, op.OperationID) {
				continue
			}
			t.Run(op.OperationID, func(t *testing.T) {
				target, reqBody, header := buildRequest(t, path, item, op)
				rec := do(h, method, target, reqBody, header)

				if want, ok := openOperations[op.OperationID]; ok {
					checkResponse(t, rec, want.status, want.content)
					if want.status == http.StatusFound && rec.Header().Get("Location") == "" {
						t.Error("missing login redirect")
					}
					return
				}
				if rec.Code != http.StatusUnauthorized {
					t.Fatalf("%s %s = %d, want 401: %s", method, target, rec.Code, rec.Body.String())
				}
				if p := decodeProblem(t, rec); p.Code != gen.Unauthenticated {
					t.Errorf("code = %s, want unauthenticated", p.Code)
				}
			})
			if _, ok := openOperations[op.OperationID]; ok {
				open++
			} else {
				protectedRoutes++
			}
		}
	}
	if db.calls != 0 {
		t.Errorf("unauthenticated requests made %d database calls", db.calls)
	}
	if open != len(openOperations) {
		t.Errorf("found %d open routes, want %d", open, len(openOperations))
	}
	if protectedRoutes < 38 {
		t.Errorf("walked only %d protected routes, the contract has more", protectedRoutes)
	}

	t.Run("a bad cookie", func(t *testing.T) {
		for _, v := range []string{"", "short", "%%%"} {
			rec := do(h, http.MethodGet, "/v1/projects", nil, map[string]string{"Cookie": "__Host-session=" + v})
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("cookie %q = %d, want 401", v, rec.Code)
			}
		}
	})
	t.Run("routes of later steps are closed too", func(t *testing.T) {
		for _, p := range []string{"/v1/events", "/v1/runs/0190a000-0000-7000-8000-000000000000/terminal", "/v1/nothing"} {
			if rec := do(h, http.MethodGet, p, nil, nil); rec.Code != http.StatusUnauthorized {
				t.Errorf("GET %s = %d, want 401", p, rec.Code)
			}
		}
	})
	t.Run("the probes and unknown paths outside the API need no session", func(t *testing.T) {
		if rec := do(h, http.MethodGet, "/healthz", nil, nil); rec.Code != http.StatusOK {
			t.Errorf("/healthz = %d", rec.Code)
		}
		if rec := do(h, http.MethodGet, "/nothing", nil, nil); rec.Code != http.StatusNotFound {
			t.Errorf("/nothing = %d, want 404", rec.Code)
		}
	})
}

type fakeRunnerAuth struct{ accept bool }

func (f fakeRunnerAuth) AuthenticateRunner(r *http.Request) (*http.Request, error) {
	if f.accept {
		return r, nil
	}
	return r, auth.ErrUnauthenticated
}

// TestRunnerConnectHook proves the runner connection leaves the session check
// to the bearer check of the runner.
func TestRunnerConnectHook(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		runner httpserver.RunnerAuthenticator
		want   int
	}{
		{"bearer check rejects", fakeRunnerAuth{accept: false}, http.StatusUnauthorized},
		// The route is not mounted yet: a runner that passes the check meets a 404.
		{"bearer check accepts", fakeRunnerAuth{accept: true}, http.StatusNotFound},
		{"no bearer check, route not mounted", nil, http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			svc, err := auth.New(auth.Options{Config: config.Auth{}, Origin: testOrigin, DB: &noDB{}})
			if err != nil {
				t.Fatalf("auth.New: %v", err)
			}
			h, err := httpserver.New(httpserver.Options{
				Logger:         slog.New(slog.DiscardHandler),
				Metrics:        httpserver.NewMetrics(),
				AllowedOrigins: []string{testOrigin},
				AllowedHosts:   []string{testHost},
				Sessions:       svc,
				API:            &httpserver.API{},
				RunnerAuth:     tt.runner,
			})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if rec := do(h, http.MethodGet, "/v1/runner/connect", nil, nil); rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

func TestNewRequiresAPI(t *testing.T) {
	t.Parallel()
	h, err := httpserver.New(httpserver.Options{
		AllowedOrigins: []string{testOrigin}, AllowedHosts: []string{testHost}, Sessions: allowAll{},
	})
	if h != nil || err == nil || err.Error() != "httpserver: API is required" {
		t.Errorf("New returned handler %T and error %v, want nil handler and missing API error", h, err)
	}
}

func TestNewRequiresSessions(t *testing.T) {
	t.Parallel()
	h, err := httpserver.New(httpserver.Options{
		AllowedOrigins: []string{testOrigin}, AllowedHosts: []string{testHost}, API: &httpserver.API{},
	})
	if h != nil || err == nil || err.Error() != "httpserver: Sessions is required" {
		t.Errorf("New returned handler %T and error %v, want nil handler and missing Sessions error", h, err)
	}
}

type openAPI struct{ *httpserver.API }

func (openAPI) EnrollHost(context.Context, gen.EnrollHostRequestObject) (gen.EnrollHostResponseObject, error) {
	return gen.EnrollHost201JSONResponse{}, nil
}

func (openAPI) GetHostInstallScript(context.Context, gen.GetHostInstallScriptRequestObject) (gen.GetHostInstallScriptResponseObject, error) {
	return gen.GetHostInstallScript200TextxShellscriptResponse{Body: strings.NewReader("test"), ContentLength: 4}, nil
}

func (openAPI) StartGithubLogin(context.Context, gen.StartGithubLoginRequestObject) (gen.StartGithubLoginResponseObject, error) {
	location := testOrigin + "/login"
	return gen.StartGithubLogin302Response{Headers: gen.StartGithubLogin302ResponseHeaders{Location: &location}}, nil
}

func TestDocumentedRoutesWithoutSession(t *testing.T) {
	t.Parallel()
	want := httpserver.RoutesWithoutSession()
	slices.Sort(want)
	for _, lang := range []string{"en", "de"} {
		t.Run(lang, func(t *testing.T) {
			dir, heading := "../../docs", "## Sign-in"
			if lang == "de" {
				dir, heading = "../../docs/de", "## Anmeldung"
			}
			page, err := os.ReadFile(dir + "/04.reference/1.server-configuration.md")
			if err != nil {
				t.Fatal(err)
			}
			_, section, _ := strings.Cut(string(page), heading+"\n")
			section, _, _ = strings.Cut(section, "\n## ")
			var got []string
			for _, line := range strings.Split(section, "\n") {
				if strings.HasPrefix(line, "| `") {
					pattern, _, _ := strings.Cut(line[3:], "`")
					if strings.Contains(pattern, " /v1/") {
						got = append(got, pattern)
					}
				}
			}
			slices.Sort(got)
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("routes without a session (-router +reference):\n%s", diff)
			}
		})
	}
}
