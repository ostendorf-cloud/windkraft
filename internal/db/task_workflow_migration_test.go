// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestTaskWorkflowMigrationUpAndDown keeps a held task in the view of the held
// tasks across the migration and back.
func TestTaskWorkflowMigrationUpAndDown(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	upTo(t, provider, 88)
	execAll(t, conn,
		`INSERT INTO workflows (name, document) VALUES ('flow', '{"name":"flow","steps":[{"key":"ready","type":"queue"}]}')`,
		`INSERT INTO workflow_revisions (workflow_id, number, document)
		 SELECT id, 1, '{"shape":1,"steps":[{"key":"ready","type":"queue"}]}' FROM workflows`,
		`UPDATE workflows w SET revision_id = r.id FROM workflow_revisions r WHERE r.workflow_id = w.id`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'shop', 'https://github.com/example/shop', id FROM workflows`,
		`INSERT INTO tasks (project_id, title, state, step_key, step_status, created_by)
		 SELECT id, t.title, 'active', 'ready', 'waiting', 'agent' FROM projects, (VALUES ('first'), ('held')) t(title)`,
		`INSERT INTO task_dependencies (task_id, blocked_by_id, created_by)
		 SELECT h.id, f.id, 'agent' FROM tasks h, tasks f WHERE h.title = 'held' AND f.title = 'first'`,
	)
	held := func(when string) {
		t.Helper()
		var n int
		if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM held_tasks`).Scan(&n); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if n != 1 {
			t.Errorf("%s: %d held tasks, want 1", when, n)
		}
	}
	held("before")
	upTo(t, provider, 89)
	held("after up")
	var own sql.NullString
	if err := conn.QueryRowContext(t.Context(), `SELECT workflow_id FROM tasks WHERE title = 'held'`).Scan(&own); err != nil {
		t.Fatal(err)
	}
	if own.Valid {
		t.Errorf("an old task names the workflow %s", own.String)
	}
	if _, err := provider.DownTo(t.Context(), 88); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	held("after down")
}
