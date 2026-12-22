// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

var errRunnerOutdated = errors.New("the runner is too old for a further account: update it")

// SyncAccounts tells a connected runner which further accounts it has, when that changed. Call
// it after the accounts of a runner changed. A runner that is not connected, or cannot use
// further accounts, gets nothing.
func (h *Hub) SyncAccounts(ctx context.Context, runnerID uuid.UUID) {
	if c := h.conn(runnerID); c != nil {
		c.syncAccounts(ctx)
	}
}

// syncAccounts sends the accounts frame when the list differs from the one sent before. The
// lock keeps an older list from following a newer one.
func (c *conn) syncAccounts(ctx context.Context) {
	if !c.accounts {
		return
	}
	c.accountsMu.Lock()
	defer c.accountsMu.Unlock()
	rows, err := c.h.q.ListFurtherAccounts(ctx, c.runnerID)
	if err != nil {
		c.h.log.WarnContext(ctx, "could not read the accounts of a runner", "runner_id", c.runnerID, "error", err)
		return
	}
	list := make([]wire.AccountRef, 0, len(rows))
	for _, r := range rows {
		list = append(list, wire.AccountRef{AgentType: gen.AgentType(r.AgentType), Login: r.Login})
	}
	if c.sentAccounts != nil && slices.Equal(c.sentAccounts, list) {
		return
	}
	if c.sendJSON(wire.Accounts{Type: wire.TypeAccounts, Accounts: list}) == nil {
		c.sentAccounts = list
	}
}

// markAccountsOutdated names on the further accounts of a runner that cannot use them why their state is unknown.
func (c *conn) markAccountsOutdated(ctx context.Context) {
	if c.accounts {
		return
	}
	now := c.h.clock.Now()
	n, err := c.h.q.MarkCapacitiesOutdated(ctx, sqlcgen.MarkCapacitiesOutdatedParams{RunnerID: c.runnerID, CheckedAt: &now})
	if err != nil {
		c.h.log.WarnContext(ctx, "could not mark the accounts of an outdated runner", "runner_id", c.runnerID, "error", err)
		return
	}
	if n > 0 {
		c.h.publish(events.KindRunner, c.runnerID, nil)
	}
}
