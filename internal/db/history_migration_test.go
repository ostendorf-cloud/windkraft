// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestHistoryMigrationOpensAStayForEveryOpenTask migrates to the version before
// the history, seeds tasks in several states and checks the stays it opened.
func TestHistoryMigrationOpensAStayForEveryOpenTask(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	upTo(t, provider, 71)
	execAll(t, conn, `
		INSERT INTO workflows (name, document) VALUES ('flow', '{"name": "flow", "steps": [{"key": "a", "name": "A", "type": "queue"}]}');
		INSERT INTO projects (name, repository_url, workflow_id)
		SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow';
		INSERT INTO tasks (project_id, title, state, step_key, step_status, created_by)
		SELECT p.id, t.state, t.state, t.step_key, t.step_status, 'agent'
		FROM projects p, (VALUES ('new', NULL, NULL), ('active', 'build', 'running'), ('done', NULL, NULL), ('canceled', NULL, NULL))
		     AS t(state, step_key, step_status);`)
	upTo(t, provider, 72)
	var got string
	if err := conn.QueryRowContext(t.Context(), `
		SELECT string_agg(state || '/' || COALESCE(step_status, ''), ',' ORDER BY state) FROM task_stays WHERE ended_at IS NULL`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "active/running,new/"; got != want {
		t.Errorf("open stays = %q, want %q", got, want)
	}
}
