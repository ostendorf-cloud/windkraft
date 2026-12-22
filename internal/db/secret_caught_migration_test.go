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

// TestSecretCaughtMigrationKeepsNotifications migrates over stored notifications and back.
func TestSecretCaughtMigrationKeepsNotifications(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 77); err != nil {
		t.Fatalf("migrate to 77: %v", err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%q: %v", q, err)
		}
	}
	refused := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q); err == nil {
			t.Errorf("accepted: %q", q)
		}
	}
	exec(`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{}]}')`)
	exec(`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows`)
	exec(`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 't', 'new', 'agent' FROM projects`)
	exec(`INSERT INTO notifications (kind, reason, task_id, project_id, task_number, title) SELECT 'needs_person', 'human_step', id, project_id, number, title FROM tasks`)
	exec(`INSERT INTO notifications (kind, task_id, project_id, task_number, title) SELECT 'done', id, project_id, number, title FROM tasks`)

	// A message about a runner has no task either.
	exec(`INSERT INTO runners (name, enabled, token_hash) VALUES ('r', true, sha256('r'::bytea))`)
	exec(`INSERT INTO notifications (kind, reason, runner_id, title) SELECT 'runner_not_ready', 'login', id, name FROM runners`)

	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	exec(`INSERT INTO notifications (kind, reason, title, secret) VALUES ('needs_person', 'secret_caught', '', '{"source":"pattern"}')`)
	refused(`INSERT INTO notifications (kind, reason, title) VALUES ('needs_person', 'human_step', '')`)
	refused(`INSERT INTO notifications (kind, title) VALUES ('done', '')`)
	refused(`INSERT INTO notifications (kind, reason, title) VALUES ('needs_person', 'secret_caught', '')`)
	refused(`INSERT INTO notifications (kind, reason, title, secret, task_number) VALUES ('needs_person', 'secret_caught', '', '{}', 1)`)
	refused(`INSERT INTO notifications (kind, reason, title, secret, runner_id) SELECT 'needs_person', 'secret_caught', '', '{}', id FROM runners`)
	exec(`INSERT INTO notifications (kind, reason, runner_id, title) SELECT 'runner_not_ready', 'disk', id, name FROM runners`)

	if _, err := provider.DownTo(t.Context(), 77); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	var n int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM notifications`).Scan(&n); err != nil || n != 4 {
		t.Errorf("notifications after down = %d, %v", n, err)
	}
	// The way down restores the rules of before.
	exec(`INSERT INTO notifications (kind, reason, runner_id, title) SELECT 'runner_not_ready', 'network', id, name FROM runners`)
	refused(`INSERT INTO notifications (kind, reason, title) VALUES ('needs_person', 'secret_caught', '')`)
}
