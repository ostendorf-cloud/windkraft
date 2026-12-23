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

// TestPriorityGroupsMigrationUpAndDown puts the projects that exist into no
// group, so that every one counts as in group 1, and goes back and up again.
func TestPriorityGroupsMigrationUpAndDown(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 94); err != nil {
		t.Fatalf("migrate to 94: %v", err)
	}
	for _, q := range []string{
		`INSERT INTO workflows (name, document) VALUES ('flow', '{"name":"flow","steps":[{"key":"ready","type":"queue"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id)
		 SELECT p.name, 'https://github.com/example/' || p.name, w.id FROM workflows w, (VALUES ('shop'), ('lib')) p(name)`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("seed %q: %v", q, err)
		}
	}
	numbers := func(when string) {
		t.Helper()
		var n int
		if err := conn.QueryRowContext(t.Context(),
			`SELECT count(*) FROM project_group_numbers WHERE group_number = 1 AND group_name IS NULL AND NOT has_groups`).Scan(&n); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if n != 2 {
			t.Errorf("%s: %d projects in group 1, want 2", when, n)
		}
	}
	if _, err := provider.UpTo(t.Context(), 95); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	numbers("after up")
	if _, err := provider.DownTo(t.Context(), 94); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if _, err := provider.UpTo(t.Context(), 95); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
	numbers("after down and up")
}
