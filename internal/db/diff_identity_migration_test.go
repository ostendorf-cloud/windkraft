// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

func TestDiffIdentityMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	upTo(t, provider, 66)
	execAll(t, conn,
		`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"review"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows WHERE name = 'w'`,
		`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 'old', 'new', 'agent' FROM projects`,
		`INSERT INTO task_step_counters (task_id, step_key, visits, failures) SELECT id, 'review', 2, 0 FROM tasks`,
	)
	// Up to the last migration that still has a Down below it.
	upTo(t, provider, 69)
	// A counter that existed holds no approval, so its step is reviewed again.
	var visits int
	var identity, outcome sql.NullString
	if err := conn.QueryRowContext(t.Context(), `SELECT visits, approval_identity, approval_outcome FROM task_step_counters`).
		Scan(&visits, &identity, &outcome); err != nil {
		t.Fatal(err)
	}
	if visits != 2 || identity.Valid || outcome.Valid {
		t.Errorf("visits %d, identity %v, outcome %v", visits, identity, outcome)
	}
	if _, err := provider.DownTo(t.Context(), 66); err != nil {
		t.Fatal(err)
	}
}
