// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

const (
	// maxCheckLimits is the most waiting checks the server takes of one heartbeat.
	maxCheckLimits = 1000
	// maxLimitAhead is how far ahead a check can wait for the API limit of GitHub.
	maxLimitAhead = 24 * time.Hour
	// maxLimitWaited is the most waiting that extends the deadline of a check.
	maxLimitWaited = 6 * time.Hour
)

// takeCheckLimits stores which checks of the runner wait for the API limit of
// GitHub, and clears the other ones. A failure is logged: the waits are not
// critical for the connection, and the next heartbeat names them again.
func (c *conn) takeCheckLimits(list []wire.CheckLimit) {
	if len(list) == 0 && !c.checkLimited {
		return
	}
	h := c.h
	latest := h.clock.Now().Add(maxLimitAhead)
	keep := []uuid.UUID{}
	failed := false
	for _, l := range list[:min(len(list), maxCheckLimits)] {
		if l.CheckID == uuid.Nil || l.Until.IsZero() || l.Until.After(latest) {
			continue
		}
		keep = append(keep, l.CheckID)
		waited := min(max(l.WaitedSeconds, 0), int(maxLimitWaited/time.Second))
		row, err := h.q.SetCheckLimit(c.hctx, sqlcgen.SetCheckLimitParams{ID: l.CheckID, RunnerID: c.runnerID, Until: l.Until, WaitedSeconds: int32(waited)}) //nolint:gosec // at most six hours
		switch {
		case db.IsNoRows(err): // Not a pending check of this runner.
		case err != nil:
			failed = true
			h.log.WarnContext(c.hctx, "could not store the wait of a check", "check_id", l.CheckID, "error", err)
		case row.Changed:
			h.publish(events.KindTask, row.TaskID, &row.TaskID)
		}
	}
	tasks, err := h.q.ClearCheckLimits(c.hctx, sqlcgen.ClearCheckLimitsParams{RunnerID: c.runnerID, Keep: keep})
	if err != nil {
		h.log.WarnContext(c.hctx, "could not end the waits of checks", "runner_id", c.runnerID, "error", err)
		failed = true
	}
	for _, task := range tasks {
		h.publish(events.KindTask, task, &task)
	}
	c.checkLimited = failed || len(keep) > 0
}
