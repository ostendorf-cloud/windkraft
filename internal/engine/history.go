// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
)

// The reasons a waiting task got no run, besides the reasons of an account. The
// first one that applies is recorded.
const (
	waitPaused        Reason = "scheduler_paused"
	waitDependency    Reason = "dependency"
	waitNoSlot        Reason = "no_slot"
	waitRunnerRefused Reason = "runner_refused"
	waitNoRunner      Reason = "no_runner"
	// A runner could take the run, but its host cannot prepare one now.
	waitRunnerNotReady Reason = "runner_not_ready"
)

// RecordStay writes the change of a task into its history: it ends the open
// stay when the state, the step, the step status or the audience of the task
// changed, and opens the next one. A task that is done or canceled has none. It
// belongs in the transaction that wrote the task.
func (t *Tx) RecordStay(ctx context.Context, taskID uuid.UUID) error {
	if err := t.q.CloseChangedStay(ctx, taskID); err != nil {
		return fmt.Errorf("end the stay of the task: %w", err)
	}
	if err := t.q.OpenStay(ctx, taskID); err != nil {
		return fmt.Errorf("open the stay of the task: %w", err)
	}
	return nil
}

// wait is why a waiting task got no run at a step.
type wait struct {
	stepKey string
	reason  Reason
}

// waitReason says why none of the runners can take a run of the placement now,
// for a task the scheduler found no option for.
func (t *tick) waitReason(p *placement, runners []*runnerState) Reason {
	runners = slices.Clone(runners)
	slices.SortFunc(runners, func(a, b *runnerState) int { return slices.Compare(a.id[:], b.id[:]) })
	refused, notReady := false, false
	var ofAccount Reason
	for _, ref := range p.refs {
		for _, r := range runners {
			if !r.connected || !r.takesWork || !r.types[ref.agentType] {
				continue
			}
			for _, c := range r.capacities {
				// An account of its own login needs a runner that can use one.
				if c.agentType != ref.agentType || c.account == "" || !ref.takes(c.account) || (c.login != "" && !r.further) {
					continue
				}
				reason := t.reasonFor(p, c, ref.model)
				switch {
				case reason != "":
					// The refs stand in the order of the choices, so the first choice decides.
					if ofAccount == "" {
						ofAccount = reason
					}
				case r.notReady:
					notReady = true
				case (r.refusedUntil != nil && r.refusedUntil.After(t.now)) || r.refusedProjects[p.project]:
					refused = true
				default:
					// An account could take the run, so only a slot is missing.
					return waitNoSlot
				}
			}
		}
	}
	switch {
	case refused:
		return waitRunnerRefused
	case notReady:
		return waitRunnerNotReady
	case ofAccount != "":
		return ofAccount
	}
	return waitNoRunner
}

// recordPause names the pause of the scheduler as the reason of every waiting task.
func (s *Service) recordPause(ctx context.Context) error {
	paused := string(waitPaused)
	return s.recordReasons(ctx, sqlcgen.LockWaitingTasksParams{NotReason: &paused},
		func(string, uuid.UUID) Reason { return waitPaused })
}

// endPause takes the pause out of the stays the tick did not reach: the pause
// is over, and why they wait now is not known.
func (s *Service) endPause(ctx context.Context) error {
	n, err := sqlcgen.New(s.pool).ClearStayReason(ctx, string(waitPaused))
	if err != nil {
		return fmt.Errorf("end the pause in the history: %w", err)
	}
	s.reasonsChanged(n)
	return nil
}

// reasonsChanged tells open pages that the reason of a waiting task changed.
func (s *Service) reasonsChanged(n int64) {
	if n > 0 {
		s.bus.Publish(events.Event{Kind: events.KindTask})
	}
}

// recordWaits writes the reasons the tick collected.
func (s *Service) recordWaits(ctx context.Context, waits map[uuid.UUID]wait) error {
	if len(waits) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, 0, len(waits))
	for id := range waits {
		ids = append(ids, id)
	}
	return s.recordReasons(ctx, sqlcgen.LockWaitingTasksParams{Ids: ids}, func(stepKey string, id uuid.UUID) Reason {
		// A task that moved on since the tick read it gets no reason of the step before.
		if w := waits[id]; w.stepKey == stepKey {
			return w.reason
		}
		return ""
	})
}

// recordReasons writes the reason of each waiting task that which selects, in
// one short transaction. It writes only what changed.
func (s *Service) recordReasons(ctx context.Context, which sqlcgen.LockWaitingTasksParams, reasonOf func(stepKey string, id uuid.UUID) Reason) error {
	var changed int64
	err := db.InTx(ctx, s.pool, func(q *sqlcgen.Queries) error {
		changed = 0
		tasks, err := q.LockWaitingTasks(ctx, which)
		if err != nil {
			return fmt.Errorf("lock the waiting tasks: %w", err)
		}
		var p sqlcgen.ChangeStayReasonsParams
		for _, task := range tasks {
			if reason := reasonOf(task.StepKey, task.ID); reason != "" {
				p.TaskIds = append(p.TaskIds, task.ID)
				p.Reasons = append(p.Reasons, string(reason))
			}
		}
		if len(p.TaskIds) == 0 {
			return nil
		}
		closed, err := q.ChangeStayReasons(ctx, p)
		if err != nil {
			return fmt.Errorf("change the reasons: %w", err)
		}
		filled, err := q.FillStayReasons(ctx, sqlcgen.FillStayReasonsParams(p))
		if err != nil {
			return fmt.Errorf("name the reasons: %w", err)
		}
		changed = closed + filled
		return nil
	})
	if err != nil {
		return fmt.Errorf("record why tasks wait: %w", err)
	}
	s.reasonsChanged(changed)
	return nil
}
