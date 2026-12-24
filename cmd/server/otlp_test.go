// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"

	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// listening counts the log lines of the servers that are up.
type listening chan struct{}

func (l listening) Write(p []byte) (int, error) {
	if strings.Contains(string(p), `"msg":"listening"`) {
		l <- struct{}{}
	}
	return len(p), nil
}

// TestServeSendsTheMetricsWhenItStops runs the whole server: the last export
// happens after it stopped and while the database is still open.
func TestServeSendsTheMetricsWhenItStops(t *testing.T) {
	for _, entry := range os.Environ() {
		if name, value, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "OTEL_") {
			t.Setenv(name, value) // restores the value at the end
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	requests := make(chan []byte, 10)
	receiver := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read the request: %v", err)
		}
		requests <- body
	}))
	t.Cleanup(receiver.Close)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", receiver.URL)

	env := map[string]string{
		"WINDKRAFT_DATABASE_URL":         dbtest.NewMigrated(t),
		"WINDKRAFT_LISTEN_ADDR":          "127.0.0.1:0",
		"WINDKRAFT_METRICS_ADDR":         "localhost:0",
		"WINDKRAFT_ALLOWED_ORIGINS":      "http://localhost:3000",
		"WINDKRAFT_ALLOWED_HOSTS":        "localhost",
		"WINDKRAFT_DATA_DIR":             t.TempDir(),
		"WINDKRAFT_GITHUB_CLIENT_ID":     "client",
		"WINDKRAFT_GITHUB_CLIENT_SECRET": "secret",
		"WINDKRAFT_ALLOWED_LOGINS":       "octocat",
		"WINDKRAFT_PUBLIC_API_URL":       "http://localhost:8080",
		"WINDKRAFT_INSECURE_COOKIES":     "true",
		"OTEL_EXPORTER_OTLP_ENDPOINT":    receiver.URL,
	}
	cfg, err := config.Load(func(name string) (string, bool) {
		v, ok := env[name]
		return v, ok
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	up := make(listening, 10)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serve(ctx, slog.New(slog.NewJSONHandler(up, nil)), cfg) }()
	for range 2 {
		select {
		case <-up:
		case err := <-done:
			t.Fatalf("serve ended: %v", err)
		case <-time.After(30 * time.Second):
			t.Fatal("the server did not start")
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("the server did not stop")
	}

	if len(requests) != 1 {
		t.Fatalf("%d requests, want exactly the last one", len(requests))
	}
	data := &metricspb.MetricsData{}
	if err := proto.Unmarshal(<-requests, data); err != nil {
		t.Fatalf("read the request: %v", err)
	}
	for _, rm := range data.GetResourceMetrics() {
		for _, sm := range rm.GetScopeMetrics() {
			for _, m := range sm.GetMetrics() {
				// The gauge exists only when the database could be read.
				if m.GetName() == "windkraft_runners" {
					return
				}
			}
		}
	}
	t.Error("the request holds no windkraft_runners")
}
