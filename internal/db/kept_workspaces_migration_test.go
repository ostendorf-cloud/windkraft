// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// The migration goes down and up again with rows in the tables it refers to and
// in its own one.
func TestKeptWorkspacesMigrationUpAndDown(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	const version = 20261225143213
	upTo(t, provider, version)
	execAll(t, conn, `
		WITH w AS (INSERT INTO workflows (name, document) VALUES ('w', '{"steps":[{"key":"a"}]}') RETURNING id),
		     p AS (INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/example/r', id FROM w RETURNING id),
		     t AS (INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 't', 'new', 'agent' FROM p RETURNING id),
		     r AS (INSERT INTO runners (name, token_hash) VALUES ('r', sha256('r'::bytea)) RETURNING id)
		INSERT INTO kept_workspaces (task_id, runner_id) SELECT t.id, r.id FROM t, r`)
	if _, err := provider.DownTo(t.Context(), version-1); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	upTo(t, provider, version)
	execAll(t, conn, `INSERT INTO kept_workspaces (task_id, runner_id) SELECT t.id, r.id FROM tasks t, runners r`)
}
