// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

const (
	testOrigin = "https://app.example.com"
	testHost   = "api.example.com"

	// waitLimit bounds every wait on a channel in a test.
	waitLimit = 10 * time.Second
)

// allowAll is a session authenticator for tests that are not about the
// sign-in: it accepts every request.
type allowAll struct{}

func (allowAll) CheckSession(context.Context, string) error {
	return nil
}

func (allowAll) Authenticate(context.Context, string) (auth.User, uuid.UUID, error) {
	return auth.User{ID: uuid.Nil, Login: "tester"}, uuid.Nil, nil
}

func (allowAll) SessionCookieName() string { return "__Host-session" }

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

// logBuffer collects the JSON log lines of a handler.
type logBuffer struct{ bytes.Buffer }

func (b *logBuffer) lines(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(b.String()), "\n") {
		if line == "" {
			continue
		}
		checkRequestIDKey(t, line)
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line is not JSON: %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func newTestHandler(t *testing.T, mutate func(*httpserver.Options)) (http.Handler, *logBuffer, *httpserver.Metrics) {
	t.Helper()
	logs := &logBuffer{}
	metrics := httpserver.NewMetrics()
	opts := httpserver.Options{
		Logger:         slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Metrics:        metrics,
		Database:       fakePinger{},
		AllowedOrigins: []string{testOrigin},
		AllowedHosts:   []string{testHost},
		NewID:          func() string { return "generated-id" },
		Sessions:       allowAll{},
	}
	if mutate != nil {
		mutate(&opts)
	}
	h, err := httpserver.New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return h, logs, metrics
}

// do sends a request through the handler. The host is allowed unless the
// test sets another one in header "Host".
func do(h http.Handler, method, target string, body io.Reader, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, target, body)
	req.Host = testHost
	for k, v := range header {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeProblem(t *testing.T, rec *httptest.ResponseRecorder) gen.Problem {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != httpserver.ProblemContentType {
		t.Fatalf("content type = %q, want %q (body %q)", ct, httpserver.ProblemContentType, rec.Body.String())
	}
	var p gen.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("body is not a Problem: %v", err)
	}
	if p.Status != rec.Code {
		t.Errorf("problem status %d differs from HTTP status %d", p.Status, rec.Code)
	}
	return p
}

// newClient returns a client with a transport of its own, for a server that has no Client method.
func newClient(t *testing.T) *http.Client {
	t.Helper()
	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport}
}

func nopLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

// recv waits for a value, but never longer than waitLimit.
func recv[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(waitLimit):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

func checkRequestIDKey(t *testing.T, line string) {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(line))
	if _, err := decoder.Token(); err != nil {
		t.Fatal(err)
	}
	count := 0
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			t.Fatal(err)
		}
		if key == "request_id" {
			count++
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			t.Fatal(err)
		}
	}
	if count > 1 {
		t.Errorf("duplicate request_id in %s", line)
	}
}
