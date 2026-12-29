// SPDX-License-Identifier: Elastic-2.0

package dbtest

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// WaitForWaiter waits until another transaction needs a row locked by tx.
// pg_locks shows live waits even when the waiting connection opened after
// the transaction took its first snapshot of backend activity.
func WaitForWaiter(t *testing.T, tx pgx.Tx) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		var waiting bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT FROM pg_locks WHERE transactionid = pg_current_xact_id()::xid AND NOT granted
		)`).Scan(&waiting)
		if err != nil {
			t.Fatalf("wait for a transaction blocked on the row: %v", err)
		}
		if waiting {
			return
		}
		<-tick.C
	}
}
