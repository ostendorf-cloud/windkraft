// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

func TestMigrateConnectAndReadyz(t *testing.T) {
	t.Parallel()
	url := dbtest.New(t)
	ctx := t.Context()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	// There are no migrations yet: running them is a no-op that still needs a live database.
	for range 2 {
		if err := db.Migrate(ctx, url, logger); err != nil {
			t.Fatalf("Migrate: %v", err)
		}
	}

	pool, err := db.Connect(ctx, url)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(pool.Close)

	h, err := httpserver.New(httpserver.Options{
		Logger:   logger,
		Metrics:  httpserver.NewMetrics(),
		Database: pool,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	readyz := func() int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/readyz", nil))
		return rec.Code
	}
	if code := readyz(); code != http.StatusOK {
		t.Errorf("readyz with a live database = %d, want 200", code)
	}

	pool.Close()
	if code := readyz(); code != http.StatusServiceUnavailable {
		t.Errorf("readyz with a closed pool = %d, want 503", code)
	}
}

func TestConnectHidesPassword(t *testing.T) {
	t.Parallel()

	_, err := db.Connect(context.Background(), "postgres://user:s3cr3t-pass@127.0.0.1:1/x?sslmode=disable&connect_timeout=1")
	if err == nil {
		t.Fatal("Connect succeeded against a closed port")
	}
	if strings.Contains(err.Error(), "s3cr3t-pass") {
		t.Errorf("the password is in the error: %v", err)
	}

	err = db.Migrate(context.Background(), "postgres://user:s3cr3t-pass@127.0.0.1:1/x?sslmode=disable&connect_timeout=1", slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err == nil || strings.Contains(err.Error(), "s3cr3t-pass") {
		t.Errorf("Migrate error = %v", err)
	}
}
