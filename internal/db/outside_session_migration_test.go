// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// Turns from before the upgrade are built in. Going back drops the open turn of
// a session outside, so that no run starts for it.
func TestOutsideSessionMigrationUpAndDown(t *testing.T) {
	t.Parallel()
	conn, err := sql.Open("pgx", dbtest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	const before, version = 20261224044738, 20261224065650
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	up := func(to int64) {
		t.Helper()
		if _, err := provider.UpTo(t.Context(), to); err != nil {
			t.Fatalf("migrate up to %d: %v", to, err)
		}
	}
	up(before)
	exec(`INSERT INTO orchestrator_turns (stage, state) VALUES ('decide', 'done')`)
	up(version)
	exec(`INSERT INTO orchestrator_turns (source, stage, state, wait_id, interrupted_from)
		SELECT 'external', 'decide', 'running', uuidv7(), id FROM orchestrator_turns`)
	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	var done, dropped int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FILTER (WHERE state = 'done'),
		count(*) FILTER (WHERE state = 'dropped') FROM orchestrator_turns`).Scan(&done, &dropped); err != nil {
		t.Fatal(err)
	}
	if done != 1 || dropped != 1 {
		t.Errorf("done = %d, dropped = %d, want 1 and 1", done, dropped)
	}
	up(version)
}
