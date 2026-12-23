// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"fmt"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// LockTick waits for a running tick of the scheduler and holds off the next
// ones until the transaction of q ends. A tick that finds the lock taken skips.
// Take it before any other lock: a running tick may wait for those.
func LockTick(ctx context.Context, q *sqlcgen.Queries) error {
	if err := q.LockSchedulerTick(ctx, tickLockKey); err != nil {
		return fmt.Errorf("lock the tick: %w", err)
	}
	return nil
}
