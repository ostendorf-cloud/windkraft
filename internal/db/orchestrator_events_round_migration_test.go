// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestOrchestratorEventsRoundMigration checks that an ended round can wake a
// turn and that the migration goes down with such an event.
func TestOrchestratorEventsRoundMigration(t *testing.T) {
	t.Parallel()
	const before, version = 20261224044738, 20261224065746
	ctx := t.Context()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	upTo(t, provider, version)
	const insert = `INSERT INTO orchestrator_events (kind, dedupe, due_at) VALUES ('round_ended', 'r', now())`
	execAll(t, conn, insert)
	if _, err := provider.DownTo(ctx, before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	var n int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM orchestrator_events`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d events after down, %v", n, err)
	}
	if _, err := conn.ExecContext(ctx, insert); err == nil {
		t.Error("the old check took round_ended")
	}
	upTo(t, provider, version)
}
