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

// TestDefaultBranchMigrationUpAndDown migrates over stored rows and back.
func TestDefaultBranchMigrationUpAndDown(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 101); err != nil {
		t.Fatalf("migrate to 101: %v", err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%q: %v", q, err)
		}
	}
	exec(`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{}]}')`)
	exec(`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows`)
	exec(`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 'mine', 'new', 'agent' FROM projects`)
	// The constraint on the creator must keep the values of earlier migrations.
	exec(`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 'steered', 'done', 'orchestrator' FROM projects`)

	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	exec(`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 'repair', 'new', 'system' FROM projects`)
	exec(`INSERT INTO notifications (kind, reason, task_id, project_id, task_number, title) SELECT 'needs_person', 'default_branch_red', id, project_id, number, title FROM tasks WHERE created_by = 'system'`)
	exec(`INSERT INTO default_branch_checks (project_id, state, held_since, repair_task_id) SELECT project_id, 'red', now(), id FROM tasks WHERE title = 'repair'`)
	var held string
	if err := conn.QueryRowContext(t.Context(), `SELECT string_agg(t.title, ',' ORDER BY t.title) FROM merge_held_tasks h JOIN tasks t ON t.id = h.task_id`).Scan(&held); err != nil || held != "mine,steered" {
		t.Errorf("held = %q, %v, want the tasks that are not the repair task", held, err)
	}

	if _, err := provider.DownTo(t.Context(), 101); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	var tasks, notifications int
	if err := conn.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM tasks), (SELECT count(*) FROM notifications)`).Scan(&tasks, &notifications); err != nil || tasks != 2 || notifications != 0 {
		t.Errorf("after down: %d tasks, %d notifications, %v", tasks, notifications, err)
	}
}
