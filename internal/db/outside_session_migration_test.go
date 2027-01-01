// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// Turns from before the upgrade are built in. Going back drops the open turn of
// a session outside, so that no run starts for it.
func TestOutsideSessionMigrationUpAndDown(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	const before, version = 20261224044738, 20261224065650
	upTo(t, provider, before)
	execAll(t, conn, `INSERT INTO orchestrator_turns (stage, state) VALUES ('decide', 'done')`)
	upTo(t, provider, version)
	execAll(t, conn, `INSERT INTO orchestrator_turns (source, stage, state, wait_id, interrupted_from)
		SELECT 'external', 'decide', 'running', uuidv7(), id FROM orchestrator_turns`)
	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	var done, dropped int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FILTER (WHERE state = 'done'),
		count(*) FILTER (WHERE state = 'dropped') FROM orchestrator_turns`).Scan(&done, &dropped); err != nil {
		t.Fatal(err)
	}
	if done != 1 || dropped != 1 {
		t.Errorf("done = %d, dropped = %d, want 1 and 1", done, dropped)
	}
	upTo(t, provider, version)
}
