// SPDX-License-Identifier: Elastic-2.0

package dbtest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

func TestWait(t *testing.T) {
	t.Parallel()
	t.Run("deadline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			err := Wait(t.Context(), time.Second, "two waits", func(context.Context) (bool, int, error) { return false, 1, nil })
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "two waits (last count 1)") {
				t.Fatalf("deadline: %v", err)
			}
		})
	})
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		err := Wait(ctx, time.Second, "lock", func(ctx context.Context) (bool, int, error) { cancel(); return false, 0, ctx.Err() })
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	})
	t.Run("observation error", func(t *testing.T) {
		failure := errors.New("connection closed")
		err := Wait(t.Context(), time.Second, "lock", func(context.Context) (bool, int, error) { return false, 0, failure })
		if !errors.Is(err, failure) {
			t.Fatalf("query: %v", err)
		}
	})
}

func TestWaitForBlocked(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, "CREATE TABLE projects(id int PRIMARY KEY); INSERT INTO projects VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"KEY SHARE", "SHARE"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if _, err := tx.Exec(ctx, "SELECT id FROM projects FOR NO KEY UPDATE"); err != nil {
				t.Fatal(err)
			}
			done, waitErr := WaitForBlocked(ctx, pool, tx.Conn().PgConn().PID(), "GetProjectForShareTask", func() error {
				_, err := pool.Exec(ctx, "-- name: GetProjectForShareTask :one\nSELECT id FROM projects FOR "+mode)
				return err
			})
			if err := tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("worker did not exit")
			}
			if mode == "KEY SHARE" {
				if waitErr == nil || !strings.Contains(waitErr.Error(), "worker finished before") {
					t.Fatalf("key share: %v", waitErr)
				}
			} else if waitErr != nil {
				t.Fatal(waitErr)
			}
		})
	}
}
