// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"os"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestOrchestratorEventsRoundMigration checks that an ended round can wake a
// turn and that the migration goes down with such an event.
func TestOrchestratorEventsRoundMigration(t *testing.T) {
	t.Parallel()
	const before, version = 20261224044738, 20261224065746
	ctx := t.Context()
	conn, err := sql.Open("pgx", dbtest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, version); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	const insert = `INSERT INTO orchestrator_events (kind, dedupe, due_at) VALUES ('round_ended', 'r', now())`
	if _, err := conn.ExecContext(ctx, insert); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	var n int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM orchestrator_events`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d events after down, %v", n, err)
	}
	if _, err := conn.ExecContext(ctx, insert); err == nil {
		t.Error("the old check took round_ended")
	}
	if _, err := provider.UpTo(ctx, version); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}
