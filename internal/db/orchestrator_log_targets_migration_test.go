// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestOrchestratorLogTargetsMigration keeps the entries of before as they are:
// they name no project and no runner, up, down and up again.
func TestOrchestratorLogTargetsMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	const before, version = 20261225143213, 20261225170845
	upTo(t, provider, before)
	execAll(t, conn, `INSERT INTO orchestrator_log (source, key, operation, request, dedupe, reason, state)
		VALUES ('external', 'tasks', 'createTask', '{"title":"x"}', '', 'why', 'done')`)
	for range 2 {
		upTo(t, provider, version)
		var kept bool
		if err := conn.QueryRowContext(t.Context(), `SELECT bool_and(operation = 'createTask' AND request = '{"title":"x"}'
			AND reason = 'why' AND project_id IS NULL AND runner_id IS NULL) FROM orchestrator_log`).Scan(&kept); err != nil {
			t.Fatal(err)
		}
		if !kept {
			t.Error("the entry did not keep its values")
		}
		if _, err := provider.DownTo(t.Context(), before); err != nil {
			t.Fatalf("migrate down: %v", err)
		}
	}
}
