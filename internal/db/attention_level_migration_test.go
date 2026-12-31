// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestAttentionLevelMigration gives what waits already the level it was pushed
// with, up and down.
func TestAttentionLevelMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	const before, version = 20261224005655, 20261224021819
	upTo(t, provider, before)
	execAll(t, conn, `
		INSERT INTO workflows (name) VALUES ('flow');
		INSERT INTO projects (name, repository_url, workflow_id)
		SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow';
		INSERT INTO tasks (project_id, title, state, step_key, step_status, attention_reason, created_by)
		SELECT id, v.title, v.state, 'plan', v.status, v.reason, 'agent' FROM projects,
		(VALUES ('a', 'needs_attention', NULL, 'run_failed'), ('b', 'active', 'waiting_for_person', NULL),
			('c', 'active', 'waiting', NULL), ('d', 'done', NULL, NULL)) v(title, state, status, reason);`)
	upTo(t, provider, version)
	var got string
	if err := conn.QueryRowContext(t.Context(), `SELECT string_agg(COALESCE(attention_level, '-'), ',' ORDER BY title) FROM tasks`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "important,important,-,-"; got != want {
		t.Errorf("levels = %q, want %q", got, want)
	}
	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	execAll(t, conn, `UPDATE tasks SET title = title`)
}
