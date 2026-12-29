// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

type comparison struct {
	snapshot string
	request  gen.RunnerPreReview
	reply    chan gen.RunnerPreReviewFinished
	deadline time.Time
}

// PreReview polls only the selected connection. Reconnecting drops its pending
// requests, so a reply from an old connection cannot release a new start.
func (h *Hub) PreReview(id uuid.UUID, snapshot string, req gen.RunnerPreReview) (gen.RunnerPreReviewFinished, bool) {
	c := h.conn(id)
	var unavailable gen.RunnerPreReviewFinished
	unavailable.Status = "indeterminate"
	if c == nil {
		return unavailable, false
	}
	if !c.preReview {
		return unavailable, true
	}
	now := h.clock.Now()
	p := &comparison{snapshot, req, make(chan gen.RunnerPreReviewFinished, 1), now.Add(time.Duration(req.TimeoutSeconds) * time.Second)}
	actual, loaded := c.comparisons.LoadOrStore(req.TaskId, p)
	if !loaded {
		if err := c.sendJSON(req); err != nil {
			c.comparisons.CompareAndDelete(req.TaskId, p)
			return unavailable, true
		}
		h.clock.AfterFunc(2*p.deadline.Sub(now), func() { c.comparisons.CompareAndDelete(req.TaskId, p) })
		return unavailable, false
	}
	old := actual.(*comparison)
	if old.snapshot != snapshot || !now.Before(old.deadline) {
		c.comparisons.CompareAndDelete(req.TaskId, old)
		_ = c.sendJSON(wire.CheckCancel{Type: wire.TypeCheckCancel, CheckID: old.request.CheckId})
		return unavailable, old.snapshot == snapshot
	}
	select {
	case answer := <-old.reply:
		c.comparisons.CompareAndDelete(req.TaskId, old)
		return answer, true
	default:
		return unavailable, false
	}
}

func (c *conn) acceptComparison(f *gen.RunnerPreReviewFinished) {
	c.comparisons.Range(func(_, value any) bool {
		p := value.(*comparison)
		if p.request.CheckId != f.CheckId || p.request.Lease != f.Lease {
			return true
		}
		select {
		case p.reply <- *f:
			c.h.reports.Wake()
		default:
		}
		return false
	})
}
