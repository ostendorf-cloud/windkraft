// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// TestInTxGivesTheConnectionAndTheLocksBackAfterAPanic panics while a
// transaction holds a row lock, as a programming error in a handler does. The
// second connection of the pool then shows whether the lock is gone.
func TestInTxGivesTheConnectionAndTheLocksBackAfterAPanic(t *testing.T) {
	t.Parallel()
	config, err := pgxpool.ParseConfig(dbtest.NewMigrated(t))
	if err != nil {
		t.Fatal(err)
	}
	config.MaxConns = 2
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Close waits for every connection, so it would hang on a lost one.
		if pool.Stat().AcquiredConns() == 0 {
			pool.Close()
		}
	})

	func() {
		defer func() {
			if got := recover(); got != "boom" {
				t.Fatalf("recovered %v, want the panic of the function", got)
			}
		}()
		_ = db.InTx(t.Context(), pool, func(q *sqlcgen.Queries) error {
			if _, err := q.LockRunnerLogin(t.Context()); err != nil {
				t.Fatalf("take the lock: %v", err)
			}
			panic("boom")
		})
	}()

	if n := pool.Stat().AcquiredConns(); n != 0 {
		t.Errorf("%d connections are still in use after the panic, want 0", n)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := db.InTx(ctx, pool, func(q *sqlcgen.Queries) error {
		_, err := q.LockRunnerLogin(ctx)
		return err
	}); err != nil {
		t.Errorf("take the lock again after the panic: %v", err)
	}
}
