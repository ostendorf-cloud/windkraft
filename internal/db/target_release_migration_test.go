// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestTargetReleaseMigrationUpAndDown migrates a database with tasks to the
// target release and back.
func TestTargetReleaseMigrationUpAndDown(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	upTo(t, provider, 69)
	execAll(t, conn,
		`INSERT INTO workflows (name, document) VALUES ('flow', '{"name":"flow","steps":[{"key":"a"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'shop', 'https://github.com/example/shop', id FROM workflows`,
		`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 't', 'done', 'agent' FROM projects`,
	)
	upTo(t, provider, 70)
	var target, released sql.NullString
	if err := conn.QueryRowContext(t.Context(), `SELECT target_release, released_in FROM tasks`).Scan(&target, &released); err != nil {
		t.Fatal(err)
	}
	if target.Valid || released.Valid {
		t.Errorf("an old task has a release: %v %v", target, released)
	}
	for _, q := range []string{
		`UPDATE tasks SET target_release = 'v1.0.0'`,
		`UPDATE tasks SET released_in = 'next'`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err == nil {
			t.Errorf("%q passed the check", q)
		}
	}
	if _, err := provider.DownTo(t.Context(), 69); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	var tasks int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM tasks`).Scan(&tasks); err != nil {
		t.Fatal(err)
	}
	if tasks != 1 {
		t.Errorf("tasks after down = %d", tasks)
	}
}
