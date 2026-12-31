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

// signInOperations are the operations that need no session.
var signInOperations = []string{"startGithubLogin", "finishGithubLogin"}

// openOperations are all operations that need no session: the sign-in, the
// label of the instance and what the command of a host calls.
var openOperations = append([]string{"getInstance", "getHostInstallScript", "enrollHost"}, signInOperations...)

func isOpenOperation(id string) bool {
	return slices.ContainsFunc(openOperations, func(s string) bool { return strings.EqualFold(s, id) })
}

// TestEveryRouteRequiresASession walks every operation of the contract with
// the real session middleware and proves each one answers 401 without a
// session, except the two login routes
// and the label of the instance. It also proves the request never
// touches the database.
func TestEveryRouteRequiresASession(t *testing.T) {
	t.Parallel()

	svc, err := auth.New(auth.Options{
		Config: config.Auth{AllowedLogins: []string{"octocat"}, SessionLifetime: time.Hour, SessionIdleTimeout: time.Hour},
		Origin: testOrigin,
		DB:     &noDB{},
	})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	h, err := httpserver.New(httpserver.Options{
		Logger:         slog.New(slog.DiscardHandler),
		Metrics:        httpserver.NewMetrics(),
		AllowedOrigins: []string{testOrigin},
		AllowedHosts:   []string{testHost},
		API:            httpserver.Server{Auth: svc},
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

				if isOpenOperation(op.OperationID) {
					if rec.Code == http.StatusUnauthorized {
						t.Errorf("%s %s = 401, the operation needs no session", method, target)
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
			if isOpenOperation(op.OperationID) {
				open++
			} else {
				protectedRoutes++
			}
		}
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

func TestNewRequiresSessions(t *testing.T) {
	t.Parallel()
	if _, err := httpserver.New(httpserver.Options{AllowedOrigins: []string{testOrigin}, AllowedHosts: []string{testHost}}); err == nil {
		t.Error("New accepted a missing session check")
	}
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
