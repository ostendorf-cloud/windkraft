// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

func TestHealthz(t *testing.T) {
	t.Parallel()
	// The database is down: the process still lives.
	h, _, _ := newTestHandler(t, func(o *httpserver.Options) { o.Database = fakePinger{err: errors.New("down")} })

	rec := do(h, http.MethodGet, "/healthz", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ok") {
		t.Errorf("healthz = %d %q", rec.Code, rec.Body.String())
	}
}

func TestReadyz(t *testing.T) {
	t.Parallel()

	t.Run("database answers", func(t *testing.T) {
		t.Parallel()
		h, _, _ := newTestHandler(t, nil)
		if rec := do(h, http.MethodGet, "/readyz", nil, nil); rec.Code != http.StatusOK {
			t.Errorf("readyz = %d", rec.Code)
		}
	})
	t.Run("database down", func(t *testing.T) {
		t.Parallel()
		h, _, _ := newTestHandler(t, func(o *httpserver.Options) {
			o.Database = fakePinger{err: errors.New("dial tcp 10.0.0.5: connection refused")}
		})
		rec := do(h, http.MethodGet, "/readyz", nil, nil)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("readyz = %d, want 503", rec.Code)
		}
		if p := decodeProblem(t, rec); p.Code != gen.Internal {
			t.Errorf("code = %s", p.Code)
		}
		if strings.Contains(rec.Body.String(), "10.0.0.5") {
			t.Error("the cause is in the answer")
		}
	})
	t.Run("without sign-in", func(t *testing.T) {
		t.Parallel()
		h, _, _ := newTestHandler(t, nil)
		if rec := do(h, http.MethodGet, "/readyz", nil, map[string]string{}); rec.Code != http.StatusOK {
			t.Errorf("readyz = %d", rec.Code)
		}
	})
}

func TestHealthcheck(t *testing.T) {
	t.Parallel()

	t.Run("healthy", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/healthz" {
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(srv.Close)
		if err := httpserver.Healthcheck(t.Context(), strings.TrimPrefix(srv.URL, "http://")); err != nil {
			t.Errorf("Healthcheck: %v", err)
		}
	})
	t.Run("unhealthy", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		t.Cleanup(srv.Close)
		if err := httpserver.Healthcheck(t.Context(), strings.TrimPrefix(srv.URL, "http://")); err == nil {
			t.Error("Healthcheck succeeded on a 503")
		}
	})
	t.Run("nothing listens", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.NotFoundHandler())
		addr := strings.TrimPrefix(srv.URL, "http://")
		srv.Close()
		if err := httpserver.Healthcheck(t.Context(), addr); err == nil {
			t.Error("Healthcheck succeeded with no server")
		}
	})
	t.Run("bad address", func(t *testing.T) {
		t.Parallel()
		if err := httpserver.Healthcheck(t.Context(), "nonsense"); err == nil {
			t.Error("Healthcheck accepted a bad address")
		}
	})
}

func TestRunStopsOnContextAndFinishesRequests(t *testing.T) {
	t.Parallel()

	addr := freeAddr(t)
	started, release := make(chan struct{}), make(chan struct{})
	srv := httpserver.NewServer(addr, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusAccepted)
	}))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runDone := make(chan error, 1)
	go func() { runDone <- httpserver.Run(ctx, nopLogger(), 5*time.Second, srv) }()

	type result struct {
		status int
		err    error
	}
	got := make(chan result, 1)
	go func() {
		var resp *http.Response
		var err error
		// The listener opens inside Run, so retry until it is up.
		for range 100 {
			var req *http.Request
			req, err = http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/", nil)
			if err != nil {
				break
			}
			if resp, err = http.DefaultClient.Do(req); err == nil {
				_ = resp.Body.Close()
				got <- result{status: resp.StatusCode}
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		got <- result{err: err}
	}()

	<-started
	cancel() // The signal: stop accepting, finish the running request.
	select {
	case err := <-runDone:
		t.Fatalf("Run returned before the request finished: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)

	if r := <-got; r.err != nil || r.status != http.StatusAccepted {
		t.Errorf("request = %+v, want 202", r)
	}
	if err := <-runDone; err != nil {
		t.Errorf("Run = %v, want nil", err)
	}
}

func TestRunReportsListenError(t *testing.T) {
	t.Parallel()

	srv := httpserver.NewServer("not-an-address", http.NotFoundHandler())
	if err := httpserver.Run(t.Context(), nopLogger(), time.Second, srv); err == nil {
		t.Error("Run succeeded with a bad address")
	}
}
