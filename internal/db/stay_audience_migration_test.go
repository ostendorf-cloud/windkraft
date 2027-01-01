// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestStayAudienceMigration gives the open stays of person steps the audience
// of their task and leaves the closed ones empty, up and down.
func TestStayAudienceMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	upTo(t, provider, 82)
	execAll(t, conn, `
		INSERT INTO workflows (name) VALUES ('flow');
		INSERT INTO projects (name, repository_url, workflow_id)
		SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow';
		INSERT INTO tasks (project_id, title, state, step_key, step_status, attention_audience, created_by)
		SELECT id, 't', 'active', 'plan_approval', 'waiting_for_person', 'owner', 'agent' FROM projects;
		INSERT INTO task_stays (task_id, state, step_key, step_status, started_at, ended_at)
		SELECT id, 'active', 'plan_approval', 'waiting_for_person', now() - interval '2 hours', now() - interval '1 hour' FROM tasks;
		INSERT INTO task_stays (task_id, state, step_key, step_status, started_at)
		SELECT id, 'active', 'plan_approval', 'waiting_for_person', now() - interval '1 hour' FROM tasks;`)
	audiences := func() string {
		t.Helper()
		var got string
		if err := conn.QueryRowContext(t.Context(),
			`SELECT string_agg(audience, ',' ORDER BY started_at) FROM task_stays`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	upTo(t, provider, 83)
	if got := audiences(); got != ",owner" {
		t.Errorf("audiences = %q, want %q", got, ",owner")
	}
	if _, err := provider.DownTo(t.Context(), 82); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if got := audiences(); got != "," {
		t.Errorf("audiences after down = %q", got)
	}
}
