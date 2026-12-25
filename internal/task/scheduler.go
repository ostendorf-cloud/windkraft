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
		changed, err := tx.Queries().SetSchedulerPaused(ctx, req.Body.Paused)
		if err != nil {
			return fmt.Errorf("store the pause: %w", err)
		}
		if changed > 0 && !req.Body.Paused {
			if err := tx.Queries().RestartUnsentChecks(ctx); err != nil {
				return fmt.Errorf("restart the time of the unsent checks: %w", err)
			}
		}
		if !req.Body.Paused {
			// Resuming clears the pauses that ended, and only those: a person
			// cannot lift a usage limit that still holds.
			if err := tx.Queries().DeleteExpiredLimitPauses(ctx, h.svc.Now()); err != nil {
				return fmt.Errorf("clear expired pauses: %w", err)
			}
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
