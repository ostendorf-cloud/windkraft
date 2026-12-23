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

// TestRunnerPauseMigration migrates over a waiting task and back.
func TestRunnerPauseMigration(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 102); err != nil {
		t.Fatalf("migrate to 102: %v", err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%q: %v", q, err)
		}
	}
	exec(`INSERT INTO workflows (name) VALUES ('w')`)
	exec(`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows`)
	exec(`INSERT INTO runners (name, enabled, token_hash) VALUES ('r', false, sha256('r'::bytea))`)
	exec(`INSERT INTO tasks (project_id, title, state, step_key, step_status, step_entered_at, created_by, runner_id)
		SELECT p.id, 't', 'active', 'build', 'waiting', now() - interval '1 hour', 'agent', r.id FROM projects p, runners r`)

	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	// An upgrade changes no waiting time.
	var ok bool
	if err := conn.QueryRowContext(t.Context(),
		`SELECT v.paused AND v.waiting_since = t.step_entered_at AND r.resumed_at IS NULL
		 FROM waiting_tasks v JOIN tasks t ON t.id = v.task_id JOIN runners r ON r.id = t.runner_id`).Scan(&ok); err != nil || !ok {
		t.Errorf("the waiting task after the upgrade: %v, %v", ok, err)
	}
	if _, err := provider.DownTo(t.Context(), 102); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if _, err := conn.ExecContext(t.Context(), `SELECT resumed_at FROM runners`); err == nil {
		t.Error("resumed_at is still there after down")
	}
}
