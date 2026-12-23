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

// Rows from before the upgrade have no place in the write order. New runs and
// comments are numbered from one sequence.
func TestWriteOrderMigration(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 99); err != nil {
		t.Fatalf("migrate to 99: %v", err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const comment = `INSERT INTO comments (task_id, kind, body) SELECT id, 'system', 'c' FROM tasks`
	// Each run is the next attempt of the one session, and already ended.
	const run = `INSERT INTO runs (session_id, attempt, state, ended_at)
		SELECT id, (SELECT count(*) + 1 FROM runs), 'succeeded', now() FROM sessions`
	exec(`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"plan"}]}')`)
	exec(`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows WHERE name = 'w'`)
	exec(`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 't', 'new', 'agent' FROM projects`)
	exec(`INSERT INTO runners (name, token_hash) VALUES ('r', sha256('r'::bytea))`)
	exec(`INSERT INTO sessions (task_id, step_key, step_name, agent_type, model, runner_id) SELECT tasks.id, 'plan', 'Plan', 'claude', 'm', runners.id FROM tasks, runners`)
	exec(run)
	exec(comment)

	up := func() {
		t.Helper()
		if _, err := provider.UpTo(t.Context(), 100); err != nil {
			t.Fatalf("migrate to 100: %v", err)
		}
	}
	up()
	var old int
	if err := conn.QueryRowContext(t.Context(),
		`SELECT count(*) FROM (SELECT write_order FROM runs UNION ALL SELECT write_order FROM comments) o WHERE write_order = 0`).Scan(&old); err != nil || old != 2 {
		t.Fatalf("old rows with 0 = %d, %v", old, err)
	}

	var last int64
	for _, q := range []string{comment, run, comment} {
		var n int64
		if err := conn.QueryRowContext(t.Context(), q+` RETURNING write_order`).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if n <= last {
			t.Errorf("%s: write_order %d after %d", q, n, last)
		}
		last = n
	}

	if _, err := provider.DownTo(t.Context(), 99); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	up()
}
