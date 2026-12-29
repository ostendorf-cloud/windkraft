// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

type comparison struct {
	owner    *conn
	snapshot string
	request  gen.RunnerPreReview
	reply    chan gen.RunnerPreReviewFinished
	deadline time.Time
}

// PreReview runs under the engine's task lock. Poll only the same connection
// and step entry. A handover or reconnect needs a new check, even on a runner
// that was selected for the same task earlier.
func (h *Hub) PreReview(id uuid.UUID, snapshot string, req gen.RunnerPreReview) (gen.RunnerPreReviewFinished, bool) {
	c := h.conn(id)
	unavailable := gen.RunnerPreReviewFinished{Status: "indeterminate"}
	now := h.clock.Now()
	if value, ok := h.comparisons.Load(req.TaskId); ok {
		p := value.(*comparison)
		same := p.owner == c && p.snapshot == snapshot
		if same && now.Before(p.deadline) {
			select {
			case answer := <-p.reply:
				h.comparisons.CompareAndDelete(req.TaskId, p)
				return answer, true
			default:
				return unavailable, false
			}
		}
		if h.comparisons.CompareAndDelete(req.TaskId, p) {
			_ = p.owner.sendJSON(wire.CheckCancel{Type: wire.TypeCheckCancel, CheckID: p.request.CheckId})
		}
		if same {
			return unavailable, true
		}
	}
	if c == nil || !c.ready.Load() {
		return unavailable, false
	}
	if !c.preReview {
		return unavailable, true
	}
	timeout := time.Duration(req.TimeoutSeconds) * time.Second
	p := &comparison{c, snapshot, req, make(chan gen.RunnerPreReviewFinished, 1), now.Add(timeout)}
	h.comparisons.Store(req.TaskId, p)
	if err := c.sendJSON(req); err != nil {
		h.comparisons.CompareAndDelete(req.TaskId, p)
		return unavailable, true
	}
	// A canceled task may never be polled again. Its runner has its own timeout.
	h.clock.AfterFunc(2*timeout, func() { h.comparisons.CompareAndDelete(req.TaskId, p) })
	return unavailable, false
}

func (c *conn) acceptComparison(f *gen.RunnerPreReviewFinished) {
	c.h.comparisons.Range(func(_, value any) bool {
		p := value.(*comparison)
		if p.owner != c || p.request.CheckId != f.CheckId || p.request.Lease != f.Lease {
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
