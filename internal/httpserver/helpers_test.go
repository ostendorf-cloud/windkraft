// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

const (
	testOrigin = "https://app.example.com"
	testHost   = "api.example.com"
)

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
	}
	if mutate != nil {
		mutate(&opts)
	}
	return httpserver.New(opts), logs, metrics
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

func nopLogger() *slog.Logger { return slog.New(slog.NewJSONHandler(io.Discard, nil)) }

// freeAddr returns a local address nothing listens on right now.
func freeAddr(t *testing.T) string {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("find a free address: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}
