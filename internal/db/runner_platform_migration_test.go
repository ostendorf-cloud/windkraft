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

// TestRunnerPlatformMigration migrates over a runner, back and forth again.
func TestRunnerPlatformMigration(t *testing.T) {
	t.Parallel()
	const version = 20261226223724
	conn, err := sql.Open("pgx", dbtest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	// Everything before this migration.
	var before int64
	for _, s := range provider.ListSources() {
		if s.Version < version && s.Version > before {
			before = s.Version
		}
	}
	if _, err := provider.UpTo(t.Context(), before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%q: %v", q, err)
		}
	}
	// stays checks that the row and its values are the ones from before.
	stays := func() {
		t.Helper()
		var name string
		var priority int
		if err := conn.QueryRowContext(t.Context(), `SELECT name, priority FROM runners_public`).Scan(&name, &priority); err != nil || name != "kept" || priority != 7 {
			t.Errorf("the runner = %q, %d, %v, want kept, 7", name, priority, err)
		}
	}
	exec(`INSERT INTO runners (name, enabled, token_hash, priority) VALUES ('kept', true, sha256('kept'::bytea), 7)`)

	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	stays()
	for _, value := range []string{"wsl", "kubernetes", "linux"} {
		exec(`UPDATE runners SET platform = '` + value + `'`)
		var got string
		if err := conn.QueryRowContext(t.Context(), `SELECT platform FROM runners_public`).Scan(&got); err != nil || got != value {
			t.Errorf("platform of the view = %q, %v, want %q", got, err, value)
		}
	}
	if _, err := conn.ExecContext(t.Context(), `UPDATE runners SET platform = 'darwin'`); err == nil {
		t.Error("the check accepts darwin")
	}

	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	stays()
	if _, err := conn.ExecContext(t.Context(), `SELECT platform FROM runners`); err == nil {
		t.Error("the column is still there after down")
	}

	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
	stays()
}
