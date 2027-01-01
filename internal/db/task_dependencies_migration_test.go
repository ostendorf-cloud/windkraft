// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// A task that needs attention because of a canceled dependency keeps needing it
// when the migration goes down.
func TestTaskDependenciesMigrationUpAndDown(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	upTo(t, provider, 77)
	execAll(t, conn, `
		WITH w AS (INSERT INTO workflows (name, document) VALUES ('w', '{"steps":[{"key":"a"}]}') RETURNING id),
		     p AS (INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/example/r', id FROM w RETURNING id)
		INSERT INTO tasks (project_id, title, state, attention_reason, created_by)
		SELECT id, 't', 'needs_attention', 'dependency_canceled', 'agent' FROM p`)
	if _, err := provider.DownTo(t.Context(), 76); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	var reason string
	if err := conn.QueryRowContext(t.Context(), `SELECT attention_reason FROM tasks`).Scan(&reason); err != nil || reason != "stopped" {
		t.Errorf("reason = %q, %v", reason, err)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}
