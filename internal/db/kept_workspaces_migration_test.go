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

// The migration goes down and up again with rows in the tables it refers to and
// in its own one.
func TestKeptWorkspacesMigrationUpAndDown(t *testing.T) {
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
	const version = 20261225081640
	exec := func(query string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), query); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate to %d: %v", version, err)
	}
	exec(`
		WITH w AS (INSERT INTO workflows (name, document) VALUES ('w', '{"steps":[{"key":"a"}]}') RETURNING id),
		     p AS (INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/example/r', id FROM w RETURNING id),
		     t AS (INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 't', 'new', 'agent' FROM p RETURNING id),
		     r AS (INSERT INTO runners (name, token_hash) VALUES ('r', sha256('r'::bytea)) RETURNING id)
		INSERT INTO kept_workspaces (task_id, runner_id) SELECT t.id, r.id FROM t, r`)
	if _, err := provider.DownTo(t.Context(), version-1); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
	exec(`INSERT INTO kept_workspaces (task_id, runner_id) SELECT t.id, r.id FROM tasks t, runners r`)
}
