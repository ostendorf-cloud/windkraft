// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// connectedSet returns the IDs of the runners with a live connection.
func (s *Service) connectedSet() map[uuid.UUID]bool {
	out := map[uuid.UUID]bool{}
	if s.hub == nil {
		return out
	}
	for _, r := range s.hub.Connected() {
		out[r.ID] = true
	}
	return out
}

// SchedulerState reads the state the scheduler endpoint shows: whether it is
// paused, the slots of the connected runners that take work and the runs per
// agent type, the usage limit pauses, the accounts stopped by their budget and the tasks that run or wait for a slot.
func (s *Service) SchedulerState(ctx context.Context) (gen.Scheduler, error) {
	q := sqlcgen.New(s.pool)
	settings, err := q.GetSettings(ctx)
	if err != nil {
		return gen.Scheduler{}, fmt.Errorf("read settings: %w", err)
	}
	slots, err := q.ListRunnerSlots(ctx)
	if err != nil {
		return gen.Scheduler{}, fmt.Errorf("list slots: %w", err)
	}
	live, err := q.CountLiveRunsByAgentType(ctx)
	if err != nil {
		return gen.Scheduler{}, fmt.Errorf("count live runs: %w", err)
	}
	pauses, err := q.ListActiveLimitPauses(ctx, s.now())
	if err != nil {
		return gen.Scheduler{}, fmt.Errorf("list pauses: %w", err)
	}
	waiting, err := q.CountWaitingTasks(ctx)
	if err != nil {
		return gen.Scheduler{}, fmt.Errorf("count waiting tasks: %w", err)
	}

	runningTasks, err := q.CountRunningTasks(ctx)
	if err != nil {
		return gen.Scheduler{}, fmt.Errorf("count running tasks: %w", err)
	}

	connected := s.connectedSet()
	perType := map[string]int{}
	for _, r := range slots {
		if r.TakesWork && connected[r.ID] {
			perType[r.AgentType] += int(r.Slots)
		}
	}
	running := map[string]int{}
	for _, l := range live {
		running[l.AgentType] = int(l.Running)
	}
	types := []gen.AgentTypeState{}
	for _, t := range []string{string(gen.Claude), string(gen.Codex), string(gen.Opencode), string(gen.Antigravity)} {
		types = append(types, gen.AgentTypeState{AgentType: gen.AgentType(t), Slots: perType[t], Running: running[t]})
	}
	budgets, err := usagestore.New(s.pool).Budgets(ctx, s.now())
	if err != nil {
		return gen.Scheduler{}, fmt.Errorf("read budgets: %w", err)
	}
	out := gen.Scheduler{
		Paused: settings.SchedulerPaused, AgentTypes: types, LimitPauses: []gen.LimitPause{},
		BudgetStops: []gen.BudgetStop{}, Waiting: int(waiting), RunningTasks: int(runningTasks),
	}
	for _, b := range budgets {
		if stop, stopped := b.Stop(s.now()); stopped {
			out.BudgetStops = append(out.BudgetStops, gen.BudgetStop{
				Account: stop.Account, Period: gen.BudgetStopPeriod(stop.Period),
				SpentUsd: float64(stop.SpentMicros) / 1e6, BudgetUsd: float64(stop.BudgetMicros) / 1e6, Until: stop.Until,
			})
		}
	}
	for _, p := range pauses {
		out.LimitPauses = append(out.LimitPauses, gen.LimitPause{Account: p.Account, AgentType: gen.AgentType(p.AgentType), PausedUntil: p.PausedUntil})
	}
	return out, nil
}

// WorkflowReplaced moves every active task whose step the workflow lacks to
// needs attention with the reason step_missing. The workflow handler calls it
// after a replace has committed. The scheduler repeats it every tick, so a
// crash in between loses nothing.
func (s *Service) WorkflowReplaced(ctx context.Context, workflowID uuid.UUID) error {
	ids, err := sqlcgen.New(s.pool).ListTasksOfWorkflow(ctx, workflowID)
	if err != nil {
		return fmt.Errorf("list tasks of the workflow: %w", err)
	}
	return s.checkSteps(ctx, ids)
}

// ProjectSwitched does the same for the tasks of a project that switched
// to another workflow.
func (s *Service) ProjectSwitched(ctx context.Context, projectID uuid.UUID) error {
	ids, err := sqlcgen.New(s.pool).ListActiveTasksOfProject(ctx, projectID)
	if err != nil {
		return fmt.Errorf("list tasks of the project: %w", err)
	}
	return s.checkSteps(ctx, ids)
}

func (s *Service) checkSteps(ctx context.Context, ids []uuid.UUID) error {
	var errs []error
	for _, id := range ids {
		if _, err := s.Apply(ctx, id, Command{Kind: CmdWorkflowChanged}); err != nil {
			var pe *problem.Error
			if errors.As(err, &pe) && pe.Code == gen.InvalidState {
				continue // The task moved on in the meantime.
			}
			errs = append(errs, fmt.Errorf("check the step of task %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}
