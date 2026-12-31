// SPDX-License-Identifier: Elastic-2.0

package dbtest

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Wait polls immediately and then every 10 ms until observe reports a match.
func Wait(ctx context.Context, limit time.Duration, expected string, observe func(context.Context) (bool, int, error)) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	var last int
	for ctx.Err() == nil {
		matched, n, err := observe(ctx)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			return fmt.Errorf("wait for %s (last count %d): %w", expected, last, err)
		}
		last = n
		if matched && ctx.Err() == nil {
			return nil
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
	return fmt.Errorf("wait for %s (last count %d): %w", expected, last, context.Cause(ctx))
}

type observer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// WaitForLocks counts the queue behind holder, including indirect waits.
func WaitForLocks(t *testing.T, conn observer, holder pgx.Tx, limit time.Duration, want int, exact bool) {
	t.Helper()
	threshold := "at least"
	if exact {
		threshold = "exactly"
	}
	pid := holder.Conn().PgConn().PID()
	expected := fmt.Sprintf("%s %d lock waits behind PID %d", threshold, want, pid)
	err := Wait(t.Context(), limit, expected, func(ctx context.Context) (bool, int, error) {
		var n int
		err := conn.QueryRow(ctx, `WITH RECURSIVE waiters AS (
            SELECT pid, pg_blocking_pids(pid) AS blockers FROM pg_stat_activity
            WHERE datname = current_database() AND wait_event_type = 'Lock'
        ), queue(pid) AS (
            SELECT pid FROM waiters WHERE $1::int = ANY(blockers)
            UNION
            SELECT w.pid FROM waiters w JOIN queue q ON q.pid = ANY(w.blockers)
        )
        SELECT count(*) FROM queue`, pid).Scan(&n)
		return n == want || (!exact && n > want), n, err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// WaitForWaiter waits until another transaction needs a row locked by tx.
// pg_locks shows live waits even when the waiting connection opened after
// the transaction took its first snapshot of backend activity.
func WaitForWaiter(t *testing.T, tx pgx.Tx) {
	t.Helper()
	err := Wait(t.Context(), 5*time.Second, "a transaction blocked on the row", func(ctx context.Context) (bool, int, error) {
		var n int
		err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE transactionid = pg_current_xact_id()::xid AND NOT granted`).Scan(&n)
		return n > 0, n, err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// WaitForBlocked starts work and waits for its named sqlc query to block on holder.
// Release the lock even on error, then read the worker result.
func WaitForBlocked(ctx context.Context, conn observer, holder uint32, query string, work func() error) (<-chan error, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	done := make(chan error, 1)
	go func() {
		err := work()
		cancel(errors.New("worker finished before the lock wait"))
		done <- err
	}()
	expected := fmt.Sprintf("%s blocked by PID %d", query, holder)
	err := Wait(ctx, 10*time.Second, expected, func(ctx context.Context) (bool, int, error) {
		var n int
		err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
        WHERE datname = current_database() AND wait_event_type = 'Lock'
        AND starts_with(query, '-- name: ' || $1::text || ' :')
        AND $2::int = ANY(pg_blocking_pids(pid))`, query, holder).Scan(&n)
		return n > 0, n, err
	})
	return done, err
}
