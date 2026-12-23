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
	t.Run("shutdown began", func(t *testing.T) {
		t.Parallel()
		lc := httpserver.NewLifecycle()
		h, _, _ := newTestHandler(t, func(o *httpserver.Options) { o.Lifecycle = lc })
		if rec := do(h, http.MethodGet, "/readyz", nil, nil); rec.Code != http.StatusOK {
			t.Fatalf("readyz before shutdown = %d", rec.Code)
		}
		lc.Begin()
		if rec := do(h, http.MethodGet, "/readyz", nil, nil); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("readyz after shutdown began = %d, want 503", rec.Code)
		}
		if rec := do(h, http.MethodGet, "/healthz", nil, nil); rec.Code != http.StatusOK {
			t.Errorf("healthz after shutdown began = %d, want 200", rec.Code)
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
	t.Run("no answer", func(t *testing.T) {
		t.Parallel()
		// The server keeps its port, so no other process can answer on it.
		srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
		t.Cleanup(srv.Close)
		if err := httpserver.Healthcheck(t.Context(), strings.TrimPrefix(srv.URL, "http://")); err == nil {
			t.Error("Healthcheck succeeded without an answer")
		}
	})
	t.Run("bad address", func(t *testing.T) {
		t.Parallel()
		if err := httpserver.Healthcheck(t.Context(), "nonsense"); err == nil {
			t.Error("Healthcheck accepted a bad address")
		}
	})
}

func TestRunFinishesRunningRequestsAfterTheSignal(t *testing.T) {
	t.Parallel()

	started, release := make(chan struct{}), make(chan struct{})
	streamStarted, streamEnded := make(chan struct{}), make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/slow", func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusAccepted)
	})
	// A stream ends as soon as the shutdown begins.
	mux.HandleFunc("/stream", func(_ http.ResponseWriter, r *http.Request) {
		close(streamStarted)
		<-httpserver.ShuttingDown(r.Context())
		close(streamEnded)
	})

	svc, err := httpserver.Listen(t.Context(), httpserver.NewServer("127.0.0.1:0", mux))
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	base := "http://" + svc.Listener.Addr().String()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	lc := httpserver.NewLifecycle()
	runDone := make(chan error, 1)
	go func() { runDone <- httpserver.Run(ctx, nopLogger(), 5*time.Second, 0, lc, svc) }()

	client := newClient(t)
	get := func(path string) <-chan int {
		out := make(chan int, 1)
		go func() {
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, base+path, nil)
			resp, err := client.Do(req)
			if err != nil {
				out <- -1
				return
			}
			_ = resp.Body.Close()
			out <- resp.StatusCode
		}()
		return out
	}
	slow := get("/slow")
	stream := get("/stream")
	recv(t, started, "the slow request to start")
	recv(t, streamStarted, "the stream request to start")

	cancel() // The signal: stop accepting, tell the streams, finish the running request.
	recv(t, lc.Done(), "the shutdown to begin")
	recv(t, streamEnded, "the stream handler to end")
	if got := recv(t, stream, "the stream answer"); got != http.StatusOK {
		t.Errorf("stream answer = %d", got)
	}
	select {
	case err := <-runDone:
		t.Fatalf("Run returned while a request was running: %v", err)
	default:
	}

	close(release)
	if got := recv(t, slow, "the slow answer"); got != http.StatusAccepted {
		t.Errorf("slow answer = %d, want 202", got)
	}
	if err := recv(t, runDone, "Run to return"); err != nil {
		t.Errorf("Run = %v, want nil", err)
	}
}

func TestListenReportsAnError(t *testing.T) {
	t.Parallel()

	if _, err := httpserver.Listen(t.Context(), httpserver.NewServer("not-an-address", http.NotFoundHandler())); err == nil {
		t.Error("Listen succeeded with a bad address")
	}
}

func TestRunKeepsListeningDuringTheDrainDelay(t *testing.T) {
	t.Parallel()

	lc := httpserver.NewLifecycle()
	h, _, _ := newTestHandler(t, func(o *httpserver.Options) { o.Lifecycle = lc })
	svc, err := httpserver.Listen(t.Context(), httpserver.NewServer("127.0.0.1:0", h))
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	base := "http://" + svc.Listener.Addr().String()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runDone := make(chan error, 1)
	go func() { runDone <- httpserver.Run(ctx, nopLogger(), 5*time.Second, 400*time.Millisecond, lc, svc) }()

	cancel()
	recv(t, lc.Done(), "the shutdown to begin")
	// The listener is still open for the drain delay, and readiness fails.
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+"/readyz", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Host = testHost
	resp, err := newClient(t).Do(req)
	if err != nil {
		t.Fatalf("readyz during the drain: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("readyz during the drain = %d, want 503", resp.StatusCode)
	}
	if err := recv(t, runDone, "Run to return"); err != nil {
		t.Errorf("Run = %v", err)
	}
}

func TestRunSkipsTheDrainDelayWhenAServerFailed(t *testing.T) {
	t.Parallel()

	svc, err := httpserver.Listen(t.Context(), httpserver.NewServer("127.0.0.1:0", http.NotFoundHandler()))
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	// A closed listener makes Serve fail at once.
	if err := svc.Listener.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- httpserver.Run(t.Context(), nopLogger(), time.Second, time.Hour, httpserver.NewLifecycle(), svc)
	}()
	if err := recv(t, done, "Run to return without the drain delay"); err == nil {
		t.Error("Run returned nil for a failed server")
	}
}
