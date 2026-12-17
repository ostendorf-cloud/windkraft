// SPDX-License-Identifier: Elastic-2.0

package task

import (
	"context"
	"fmt"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
)

// GetScheduler returns whether the scheduler is paused, the slots and the
// runs per agent type, the usage limit pauses and the tasks that wait.
func (h *Handlers) GetScheduler(ctx context.Context, _ gen.GetSchedulerRequestObject) (gen.GetSchedulerResponseObject, error) {
	s, err := h.svc.SchedulerState(ctx)
	if err != nil {
		return nil, err
	}
	return gen.GetScheduler200JSONResponse(s), nil
}

// UpdateScheduler pauses or resumes the scheduler.
func (h *Handlers) UpdateScheduler(ctx context.Context, req gen.UpdateSchedulerRequestObject) (gen.UpdateSchedulerResponseObject, error) {
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		if err := tx.Queries().SetSchedulerPaused(ctx, req.Body.Paused); err != nil {
			return fmt.Errorf("store the pause: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindScheduler})
		tx.After(func(context.Context) { h.svc.Wake() })
		return nil
	})
	if err != nil {
		return nil, err
	}
	s, err := h.svc.SchedulerState(ctx)
	if err != nil {
		return nil, err
	}
	return gen.UpdateScheduler200JSONResponse(s), nil
}
