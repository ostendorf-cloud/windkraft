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

// TestRunnerHoursMigration migrates over an enabled and a paused runner and back.
func TestRunnerHoursMigration(t *testing.T) {
	t.Parallel()
	const version = 20261225044122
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
	takes := func(name string, want bool) {
		t.Helper()
		var got bool
		if err := conn.QueryRowContext(t.Context(), `SELECT takes_work FROM runners_public WHERE name = $1`, name).Scan(&got); err != nil || got != want {
			t.Errorf("takes_work of %s = %v, %v, want %v", name, got, err, want)
		}
	}
	exec(`INSERT INTO runners (name, enabled, token_hash) VALUES ('on', true, sha256('on'::bytea)), ('off', false, sha256('off'::bytea))`)

	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	takes("on", true)
	takes("off", false)
	exec(`UPDATE runners SET outside_hours_until = now() + interval '1 hour'`)
	takes("on", false)
	takes("off", false)

	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	for _, query := range []string{
		`SELECT hours FROM runners`,
		`SELECT outside_hours_until FROM runners`,
		`SELECT takes_work FROM runners`,
	} {
		if _, err := conn.ExecContext(t.Context(), query); err == nil {
			t.Errorf("%q still works after down", query)
		}
	}
	exec(`SELECT * FROM runners_public`)
	exec(`SELECT * FROM waiting_tasks`)
}
