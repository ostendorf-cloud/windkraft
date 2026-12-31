// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
)

// waitingAPI answers GetMe with the error of fail, which gets the context of the request.
type waitingAPI struct {
	httpserver.Server
	fail func(context.Context) error
}

func (a waitingAPI) GetMe(ctx context.Context, _ gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	return nil, a.fail(ctx)
}

// checkOutcome checks the one log line of a failed request and its series of
// the request counter. The handler of the request must have returned.
func checkOutcome(t *testing.T, logs *logBuffer, metrics *httpserver.Metrics, level string, status int, cause string) {
	t.Helper()
	lines := logs.lines(t)
	if len(lines) != 1 {
		t.Fatalf("got %d log lines, want 1: %v", len(lines), lines)
	}
	l := lines[0]
	if l["level"] != level || l["status"] != float64(status) {
		t.Errorf("level = %v, status = %v, want %s and %d", l["level"], l["status"], level, status)
	}
	if got, _ := l["error"].(string); !strings.Contains(got, cause) {
		t.Errorf("error = %q, want it to hold %q", got, cause)
	}

	families, err := metrics.Registry().Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	var series []string
	for _, f := range families {
		if f.GetName() != "windkraft_http_requests_total" {
			continue
		}
		for _, m := range f.GetMetric() {
			for _, label := range m.GetLabel() {
				if label.GetName() == "status" {
					series = append(series, fmt.Sprintf("%s=%g", label.GetValue(), m.GetCounter().GetValue()))
				}
			}
		}
	}
	if want := strconv.Itoa(status) + "=1"; len(series) != 1 || series[0] != want {
		t.Errorf("series of the request counter = %v, want [%s]", series, want)
	}
}

// signalReturn closes the channel when the one request of h has returned, so
// its log line is written.
func signalReturn(h http.Handler) (http.Handler, <-chan struct{}) {
	returned := make(chan struct{})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(returned)
		h.ServeHTTP(w, r)
	}), returned
}

// send sends one request for /v1/me in the background and drops the answer.
func send(ctx context.Context, t *testing.T, base string) <-chan struct{} {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/me", nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Host = testHost
	req.Header.Set("Cookie", "__Host-session=x")
	client := newClient(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := client.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	return done
}

func TestRequestTheClientGaveUp(t *testing.T) {
	t.Parallel()
	ended := func(ctx context.Context, cancel context.CancelFunc) error {
		defer cancel()
		<-ctx.Done()
		return fmt.Errorf("sum the tokens: %w", ctx.Err())
	}
	tests := []struct {
		name   string
		leaves bool
		fail   func(context.Context) error
		level  string
		status int
		cause  string
	}{
		{
			name: "the client went away", leaves: true,
			fail: func(ctx context.Context) error {
				<-ctx.Done()
				return fmt.Errorf("sum the tokens: %w", ctx.Err())
			},
			level: "INFO", status: 499, cause: "context canceled",
		},
		{
			name: "a canceled inner context, the client still waits",
			fail: func(ctx context.Context) error {
				inner, cancel := context.WithCancel(ctx)
				cancel()
				return ended(inner, cancel)
			},
			level: "ERROR", status: 500, cause: "context canceled",
		},
		{
			name: "a time limit of the server",
			fail: func(ctx context.Context) error {
				return ended(context.WithTimeout(ctx, time.Nanosecond))
			},
			level: "ERROR", status: 500, cause: "context deadline exceeded",
		},
		{
			name: "another fault while the client goes away", leaves: true,
			fail: func(ctx context.Context) error {
				<-ctx.Done()
				return errors.New("the disk is full")
			},
			level: "ERROR", status: 500, cause: "the disk is full",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			entered := make(chan struct{})
			api := waitingAPI{fail: func(ctx context.Context) error {
				close(entered)
				return tt.fail(ctx)
			}}
			h, logs, metrics := newTestHandler(t, func(o *httpserver.Options) { o.API = api })
			h, returned := signalReturn(h)
			srv := httptest.NewServer(h)
			t.Cleanup(srv.Close)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			sent := send(ctx, t, srv.URL)
			recv(t, entered, "the handler")
			if tt.leaves {
				cancel()
			}
			recv(t, returned, "the end of the handler")
			recv(t, sent, "the end of the request")

			checkOutcome(t, logs, metrics, tt.level, tt.status, tt.cause)
		})
	}
}

func TestRequestTheShutdownCutOffStaysAnError(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{})
	api := waitingAPI{fail: func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		return fmt.Errorf("sum the tokens: %w", ctx.Err())
	}}
	h, logs, metrics := newTestHandler(t, func(o *httpserver.Options) { o.API = api })
	h, returned := signalReturn(h)
	svc, err := httpserver.Listen(t.Context(), &http.Server{Addr: "127.0.0.1:0", Handler: h, ReadHeaderTimeout: waitLimit})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ran := make(chan error, 1)
	go func() {
		ran <- httpserver.Run(ctx, nopLogger(), 50*time.Millisecond, 0, httpserver.NewLifecycle(), svc)
	}()
	sent := send(t.Context(), t, "http://"+svc.Listener.Addr().String())
	recv(t, entered, "the handler")
	stop()
	if err := recv(t, ran, "the end of Run"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Run = %v, want the deadline of the shutdown", err)
	}
	recv(t, returned, "the end of the handler")
	recv(t, sent, "the end of the request")

	checkOutcome(t, logs, metrics, "ERROR", 500, "context canceled")
}

func TestTerminalLogsTheCause(t *testing.T) {
	t.Parallel()
	// A socket directory without a server: nothing listens there.
	pool, err := pgxpool.New(t.Context(), "postgres:///windkraft?sslmode=disable&host="+url.QueryEscape(t.TempDir()))
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	store, err := runnerhub.OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	terminal := runnerhub.NewHandlers(runnerhub.HandlerOptions{Pool: pool, Store: store}).ServeTerminal()

	gone, cancel := context.WithCancel(context.Background())
	cancel()
	tests := []struct {
		name   string
		ctx    context.Context
		level  string
		status int
		cause  string
	}{
		{"the client went away", gone, "INFO", 499, "context canceled"},
		{"the database is gone", context.Background(), "ERROR", 500, "failed to connect"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, logs, metrics := newTestHandler(t, func(o *httpserver.Options) {
				o.Routes = []httpserver.Route{{Pattern: "GET /v1/runs/{run_id}/terminal", Handler: terminal}}
			})
			req := httptest.NewRequestWithContext(tt.ctx, http.MethodGet, "/v1/runs/0190a000-0000-7000-8000-000000000000/terminal", nil)
			req.Host = testHost
			req.Header.Set("Cookie", "__Host-session=x")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if p := decodeProblem(t, rec); p.Code != gen.Internal || p.Detail != nil || strings.Contains(rec.Body.String(), tt.cause) {
				t.Errorf("unsafe failure: %s", rec.Body)
			}
			if strings.Count(logs.String(), tt.cause) != 1 {
				t.Errorf("want one cause: %s", logs)
			}

			checkOutcome(t, logs, metrics, tt.level, tt.status, tt.cause)
		})
	}
}

func TestTerminalValidation(t *testing.T) {
	t.Parallel()
	store, err := runnerhub.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	terminal := runnerhub.NewHandlers(runnerhub.HandlerOptions{Store: store}).ServeTerminal()
	h, _, _ := newTestHandler(t, func(o *httpserver.Options) {
		o.Routes = []httpserver.Route{{Pattern: "GET /v1/runs/{run_id}/terminal", Handler: terminal}}
	})
	const valid = "0190a000-0000-7000-8000-000000000000/terminal"
	for _, tt := range []struct{ path, field string }{{"bad/terminal", "run_id"}, {valid + "?offset=bad", "offset"}, {valid + "?offset=-1", "offset"}} {
		t.Run(tt.path, func(t *testing.T) {
			rec := do(h, http.MethodGet, "/v1/runs/"+tt.path, nil, map[string]string{"Cookie": "__Host-session=x"})
			t.Logf("%d %s", rec.Code, rec.Body)
			p := decodeProblem(t, rec)
			if rec.Code != http.StatusBadRequest || p.Code != gen.ValidationFailed ||
				p.Errors == nil || len(*p.Errors) != 1 || (*p.Errors)[0].Field != tt.field || (*p.Errors)[0].Code != gen.InvalidFormat {
				t.Errorf("want invalid_format for %s", tt.field)
			}
		})
	}
}
