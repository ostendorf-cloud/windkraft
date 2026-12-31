// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestBacklogByOrchestratorMigration gives the flag only to a task that the
// orchestrator filed into the backlog and that never left it.
func TestBacklogByOrchestratorMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	upTo(t, provider, 20261224234618)
	execAll(t, conn, `
		INSERT INTO workflows (name) VALUES ('flow');
		INSERT INTO projects (name, repository_url, workflow_id)
		SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow';
		INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at)
		VALUES (gen_random_uuid(), 1, 'tester', 'https://example.com/a.png', now(), now());
		INSERT INTO tasks (project_id, title, state, created_by, created_by_user_id, created_at)
		SELECT p.id, v.title, v.state, v.by, CASE WHEN v.by = 'user' THEN (SELECT id FROM users) END,
		       now() - interval '1 hour' FROM projects p, (VALUES
			('filed', 'backlog', 'orchestrator'),
			('came back', 'backlog', 'orchestrator'),
			('started', 'new', 'orchestrator'),
			('of a person', 'backlog', 'user')) AS v (title, state, by);
		INSERT INTO task_stays (task_id, state, audience, started_at)
		SELECT id, state, '', created_at FROM tasks WHERE title <> 'came back';
		INSERT INTO task_stays (task_id, state, audience, started_at, ended_at)
		SELECT id, 'backlog', '', created_at, created_at + interval '1 minute' FROM tasks WHERE title = 'came back';
		INSERT INTO task_stays (task_id, state, audience, started_at)
		SELECT id, 'backlog', '', created_at + interval '2 minutes' FROM tasks WHERE title = 'came back';`)

	upTo(t, provider, 20261225020124)
	var got string
	if err := conn.QueryRowContext(t.Context(),
		`SELECT COALESCE(string_agg(title, ',' ORDER BY title), '') FROM tasks WHERE backlog_by_orchestrator`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "filed" {
		t.Errorf("flagged = %q, want the filed one alone", got)
	}
	if _, err := provider.DownTo(t.Context(), 20261224234618); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
}
