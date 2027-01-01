// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestConflictReturnsMigrationUpAndDown gives an existing counter row no
// conflict return and no open round, and takes the columns away again.
func TestConflictReturnsMigrationUpAndDown(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	upTo(t, provider, 98)
	execAll(t, conn,
		`INSERT INTO workflows (name, document) VALUES ('flow', '{"name":"flow","steps":[{"key":"ci","type":"check"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'shop', 'https://github.com/example/shop', id FROM workflows`,
		`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 'old', 'new', 'agent' FROM projects`,
		`INSERT INTO task_step_counters (task_id, step_key, visits) SELECT id, 'ci', 2 FROM tasks`,
	)
	upTo(t, provider, 99)
	var returns, visits int
	var round bool
	if err := conn.QueryRowContext(t.Context(), `SELECT visits, conflict_returns, conflict_round FROM task_step_counters`).Scan(&visits, &returns, &round); err != nil {
		t.Fatal(err)
	}
	if visits != 2 || returns != 0 || round {
		t.Errorf("old row = %d visits, %d returns, round %v, want 2, 0, false", visits, returns, round)
	}
	if _, err := provider.DownTo(t.Context(), 98); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	var columns int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'task_step_counters' AND column_name IN ('conflict_returns', 'conflict_round')`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 0 {
		t.Errorf("%d columns stay after down", columns)
	}
}
