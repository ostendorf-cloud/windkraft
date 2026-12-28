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

// TestLimitPauseWindowMigration migrates over a pause, back and forth again.
func TestLimitPauseWindowMigration(t *testing.T) {
	t.Parallel()
	const version = 20261228134300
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
	exec(`INSERT INTO limit_pauses (account, agent_type, paused_until) VALUES ('kept', 'claude', '2030-01-01 UTC')`)
	check := func(up bool) {
		t.Helper()
		var ok bool
		query := `SELECT account='kept' AND agent_type='claude' AND paused_until='2030-01-01 UTC'`
		if up {
			query += " AND hit_at IS NULL AND limit_window IS NULL"
		}
		if err := conn.QueryRowContext(t.Context(), query+" FROM limit_pauses").Scan(&ok); err != nil || !ok {
			t.Fatalf("legacy pause changed: %v", err)
		}
	}
	schema := func() string {
		t.Helper()
		var result string
		if err := conn.QueryRowContext(t.Context(), "SELECT string_agg(line, chr(10) ORDER BY line) FROM ("+schemaQuery+") AS schema_lines").Scan(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	original := schema()
	var upgraded string
	for i := range 2 {
		if _, err := provider.UpTo(t.Context(), version); err != nil {
			t.Fatal(err)
		}
		check(true)
		if i == 0 {
			upgraded = schema()
		} else if schema() != upgraded {
			t.Fatal("second upgrade gave a different schema")
		}
		if _, err := conn.ExecContext(t.Context(), `UPDATE limit_pauses SET limit_window='model:'`); err == nil {
			t.Fatal("accepted empty model key")
		}
		exec(`UPDATE limit_pauses SET hit_at=now(), limit_window='model:a/b'`)
		if i == 0 {
			if _, err := provider.DownTo(t.Context(), before); err != nil {
				t.Fatal(err)
			}
			check(false)
			if schema() != original {
				t.Fatal("down did not restore the schema")
			}
			if _, err := conn.ExecContext(t.Context(), `SELECT hit_at FROM limit_pauses`); err == nil {
				t.Fatal("hit_at survived down")
			}
		}
	}
}
