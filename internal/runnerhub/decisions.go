// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"errors"

	"github.com/ostendorf-cloud/windkraft/internal/decisions"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// onRepositoryIndex stores the decision records and the concept a runner
// reports. A report this server does not take is logged and dropped: the next
// run makes it again, so it never ends the connection.
func (c *conn) onRepositoryIndex(f *wire.RepositoryIndex) bool {
	h := c.h
	o, err := c.ownedRun(f.RunID)
	if err != nil {
		h.log.WarnContext(c.hctx, "could not look up the run of a repository_index frame", "run_id", f.RunID, "error", err)
		return true
	}
	if o == nil {
		h.log.WarnContext(c.hctx, "repository_index frame for a run of no one", "runner_id", c.runnerID)
		return true
	}
	projects, err := decisions.Apply(c.hctx, h.pool, f)
	switch {
	case errors.Is(err, decisions.ErrNotOfRun):
		h.log.WarnContext(c.hctx, "dropped a repository_index frame", "runner_id", c.runnerID, "run_id", f.RunID, "error", err)
	case err != nil:
		h.log.WarnContext(c.hctx, "could not store the decision records", "run_id", f.RunID, "error", err)
	}
	for _, id := range projects {
		h.bus.Publish(events.Event{Kind: events.KindProject, ID: id, ProjectID: &id})
	}
	return true
}
