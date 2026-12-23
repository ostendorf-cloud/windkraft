// SPDX-License-Identifier: Elastic-2.0

package alert_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/alert"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

type request struct {
	body   []byte
	header http.Header
}

type receiver struct {
	*httptest.Server
	mu   sync.Mutex
	got  []request
	code func(n int) int
}

func newReceiver(t *testing.T, code func(n int) int) *receiver {
	t.Helper()
	r := &receiver{code: code}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.got = append(r.got, request{body: body, header: req.Header.Clone()})
		n := len(r.got)
		r.mu.Unlock()
		w.WriteHeader(r.code(n))
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *receiver) requests() []request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]request(nil), r.got...)
}

func ok(int) int { return http.StatusNoContent }

func sample() engine.Alert {
	task, project, run := uuid.New(), uuid.New(), uuid.New()
	return engine.Alert{
		Event: engine.AlertTaskNeedsAttention, Status: engine.AlertFiring, Severity: engine.SeverityWarning,
		Message: "Task #12 needs attention: run_failed (The run failed twice.)",
		TaskID:  &task, TaskNumber: 12, ProjectID: &project, RunID: &run, Reason: "run_failed",
		OccurredAt: time.Date(2026, 12, 20, 15, 22, 0, 0, time.UTC),
	}
}

func newSender(t *testing.T, url, secret string, logs io.Writer) *alert.Sender {
	t.Helper()
	s := alert.New(alert.Options{
		URL: url, Secret: secret, Logger: slog.New(slog.NewJSONHandler(logs, nil)),
		Backoff: []time.Duration{time.Millisecond, time.Millisecond},
	})
	t.Cleanup(func() { s.Close(context.Background()) })
	return s
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestPayloadShapeAndSignature(t *testing.T) {
	t.Parallel()
	r := newReceiver(t, ok)
	s := newSender(t, r.URL+"/hook?token=abc", "s3cret", io.Discard)
	a := sample()
	s.Alert(t.Context(), a)
	waitFor(t, "the request", func() bool { return len(r.requests()) == 1 })

	req := r.requests()[0]
	if ct := req.header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	if want := alert.Sign([]byte("s3cret"), req.body); req.header.Get(alert.SignatureHeader) != want || !strings.HasPrefix(want, "sha256=") {
		t.Errorf("signature = %q, want %q", req.header.Get(alert.SignatureHeader), want)
	}
	var got map[string]any
	if err := json.Unmarshal(req.body, &got); err != nil {
		t.Fatalf("body: %v", err)
	}
	if got["event"] != "task_needs_attention" || got["status"] != "firing" || got["severity"] != "warning" ||
		got["reason"] != "run_failed" || got["occurred_at"] != "2026-12-20T15:22:00Z" || got["message"] != a.Message {
		t.Errorf("body = %s", req.body)
	}
	task, _ := got["task"].(map[string]any)
	if task["id"] != a.TaskID.String() || task["number"] != float64(12) || task["project_id"] != a.ProjectID.String() {
		t.Errorf("task = %v", got["task"])
	}
	if run, _ := got["run"].(map[string]any); run["id"] != a.RunID.String() {
		t.Errorf("run = %v", got["run"])
	}
	if _, has := got["runner"]; has {
		t.Errorf("runner is set: %s", req.body)
	}
}

func TestOptionalFieldsAreOmitted(t *testing.T) {
	t.Parallel()
	body, err := alert.Body(engine.Alert{
		Event: engine.AlertNoRunnerConnected, Status: engine.AlertFiring, Severity: engine.SeverityCritical,
		Message: "No runner is connected.", OccurredAt: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"task"`, `"run"`, `"runner"`, `"reason"`} {
		if bytes.Contains(body, []byte(key)) {
			t.Errorf("%s is in %s", key, body)
		}
	}
}

func TestNoSignatureWithoutSecret(t *testing.T) {
	t.Parallel()
	r := newReceiver(t, ok)
	s := newSender(t, r.URL, "", io.Discard)
	s.Alert(t.Context(), sample())
	waitFor(t, "the request", func() bool { return len(r.requests()) == 1 })
	if v := r.requests()[0].header.Get(alert.SignatureHeader); v != "" {
		t.Errorf("signature = %q", v)
	}
}

func TestRetriesAfter503ThenSucceeds(t *testing.T) {
	t.Parallel()
	r := newReceiver(t, func(n int) int {
		if n == 1 {
			return http.StatusServiceUnavailable
		}
		return http.StatusOK
	})
	s := newSender(t, r.URL, "", io.Discard)
	s.Alert(t.Context(), sample())
	waitFor(t, "two requests", func() bool { return len(r.requests()) == 2 })
	time.Sleep(50 * time.Millisecond)
	if n := len(r.requests()); n != 2 {
		t.Errorf("requests = %d, want 2", n)
	}
}

func TestGivesUpAfterThreeAttempts(t *testing.T) {
	t.Parallel()
	r := newReceiver(t, func(int) int { return http.StatusTooManyRequests })
	s := newSender(t, r.URL, "", io.Discard)
	s.Alert(t.Context(), sample())
	waitFor(t, "three requests", func() bool { return len(r.requests()) == 3 })
	time.Sleep(50 * time.Millisecond)
	if n := len(r.requests()); n != 3 {
		t.Errorf("requests = %d, want 3", n)
	}
}

func TestNoRetryAfter400(t *testing.T) {
	t.Parallel()
	r := newReceiver(t, func(int) int { return http.StatusBadRequest })
	s := newSender(t, r.URL, "", io.Discard)
	s.Alert(t.Context(), sample())
	waitFor(t, "the request", func() bool { return len(r.requests()) == 1 })
	time.Sleep(50 * time.Millisecond)
	if n := len(r.requests()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer target.Close()
	var posts atomic.Int32
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		posts.Add(1)
		http.Redirect(w, req, target.URL, http.StatusTemporaryRedirect)
	}))
	defer front.Close()
	s := newSender(t, front.URL, "", io.Discard)
	s.Alert(t.Context(), sample())
	waitFor(t, "the request", func() bool { return posts.Load() == 1 })
	time.Sleep(50 * time.Millisecond)
	if hits.Load() != 0 || posts.Load() != 1 {
		t.Errorf("hits = %d, posts = %d", hits.Load(), posts.Load())
	}
}

func TestFullQueueDropsWithoutBlocking(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	defer close(release)
	logs := &syncBuffer{}
	s := newSender(t, srv.URL, "", logs)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 1000 {
			s.Alert(context.Background(), sample())
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Alert blocked on a full queue")
	}
	if n := strings.Count(logs.String(), "the queue is full"); n != 1 {
		t.Errorf("queue warnings = %d, want 1 for the burst", n)
	}
}

func TestOffWithoutURL(t *testing.T) {
	t.Parallel()
	s := alert.New(alert.Options{})
	s.Alert(t.Context(), sample()) // Must not panic or start a worker.
	s.Close(t.Context())
	if s.Enabled() {
		t.Error("a sender without a URL is on")
	}
}

func TestURLIsNeverLogged(t *testing.T) {
	t.Parallel()
	// Instead of closing, the server keeps its port and drops the request, so no other process can answer on it.
	var down atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if down.Load() {
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	url := srv.URL + "/hook/SECRETPATH?token=SECRETQUERY"
	logs := &syncBuffer{}
	s := newSender(t, url, "", logs)
	s.Alert(t.Context(), sample())
	waitFor(t, "the warning", func() bool { return strings.Contains(logs.String(), "not delivered") })
	down.Store(true)
	// A request that fails on the network quotes the URL in the client error.
	s.Alert(t.Context(), sample())
	waitFor(t, "two warnings", func() bool { return strings.Count(logs.String(), "not delivered") >= 2 })
	out := logs.String()
	if strings.Contains(out, "SECRETPATH") || strings.Contains(out, "SECRETQUERY") {
		t.Errorf("the URL is in the log: %s", out)
	}
	if !strings.Contains(out, "http://127.0.0.1") {
		t.Errorf("the log names no host: %s", out)
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestBodyOfARunnerThatIsNotReady(t *testing.T) {
	t.Parallel()
	id := uuid.MustParse("01920000-0000-7000-8000-000000000001")
	body, err := alert.Body(engine.Alert{
		Event: engine.AlertRunnerNotReady, Status: engine.AlertFiring, Severity: engine.SeverityWarning,
		Message: "Runner box is not ready: no route", RunnerID: &id, Reason: "network", OccurredAt: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"event":"runner_not_ready","status":"firing","severity":"warning","message":"Runner box is not ready: no route",` +
		`"runner":{"id":"01920000-0000-7000-8000-000000000001"},"reason":"network","occurred_at":"2026-12-22T09:00:00Z"}`
	if string(body) != want {
		t.Errorf("body = %s", body)
	}
}
