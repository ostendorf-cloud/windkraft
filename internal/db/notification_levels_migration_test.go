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

// TestNotificationLevelsMigration migrates over a pending delivery, and back
// with the states only the new version writes.
func TestNotificationLevelsMigration(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 89); err != nil {
		t.Fatalf("migrate to 89: %v", err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%q: %v", q, err)
		}
	}
	count := func(q string) int {
		t.Helper()
		var n int
		if err := conn.QueryRowContext(t.Context(), q).Scan(&n); err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		return n
	}
	exec(`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at)
		VALUES (uuidv7(), 1, 'u', 'https://example.com/a.png', now(), now())`)
	exec(`INSERT INTO notifications (kind, reason, title, secret) VALUES ('needs_person', 'secret_caught', '', '{}')`)
	exec(`INSERT INTO workflows (name) VALUES ('w')`)
	exec(`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows`)
	exec(`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 't', 'new', 'agent' FROM projects`)
	exec(`INSERT INTO notifications (kind, reason, task_id, project_id, task_number, title)
		SELECT 'needs_person', 'human_step', id, project_id, number, title FROM tasks`)
	exec(`INSERT INTO runners (name, enabled, token_hash) VALUES ('r', true, sha256('r'::bytea))`)
	exec(`INSERT INTO notifications (kind, reason, runner_id, title) SELECT 'runner_not_ready', 'login', id, name FROM runners`)
	exec(`INSERT INTO notification_deliveries (notification_id, user_id, channel)
		SELECT n.id, u.id, 'push' FROM notifications n CROSS JOIN users u`)

	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	// What was pending goes out as before.
	if n := count(`SELECT count(*) FROM notification_deliveries WHERE status = 'pending' AND released_at = created_at`); n != 3 {
		t.Errorf("released pending deliveries = %d, want 3", n)
	}
	if n := count(`SELECT count(*) FROM notifications WHERE reason = 'secret_caught' AND level = 'urgent'`); n != 1 {
		t.Errorf("urgent secrets = %d", n)
	}
	if n := count(`SELECT count(*) FROM notifications WHERE reason = 'human_step' AND level = 'important'`); n != 1 {
		t.Errorf("important questions = %d", n)
	}
	if n := count(`SELECT count(*) FROM notifications WHERE kind = 'runner_not_ready' AND level IS NULL`); n != 1 {
		t.Errorf("runner messages without a level = %d", n)
	}
	exec(`UPDATE notification_deliveries SET status = 'skipped' WHERE id = (SELECT id FROM notification_deliveries ORDER BY id LIMIT 1)`)
	exec(`UPDATE notification_deliveries SET status = 'merged', merged_into = (SELECT id FROM notification_deliveries WHERE status = 'skipped')
		WHERE status = 'pending'`)

	if _, err := provider.DownTo(t.Context(), 89); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if n := count(`SELECT count(*) FROM notification_deliveries WHERE status = 'failed'`); n != 3 {
		t.Errorf("failed after down = %d, want 3", n)
	}
}
