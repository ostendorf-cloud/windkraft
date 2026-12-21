// SPDX-License-Identifier: Elastic-2.0

package task

import (
	"context"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/initiative"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// aimKeyIndex is the unique index that keeps two open tasks of a project from
// sharing an aim key.
const aimKeyIndex = "tasks_open_aim_key_idx"

// planStates are the states of an initiative that accept a plan.
var planStates = []initiative.State{initiative.Approved, initiative.Building, initiative.WaitingForOwner}

// PlanFunc returns the function that creates the tasks of an initiative plan in
// one transaction. A plan that runs at the same time as another one for the
// same aim key loses on the unique index and runs again once, so it finds the
// task the other created.
func (h *Handlers) PlanFunc() initiative.PlanFunc {
	return func(ctx context.Context, id uuid.UUID, plan gen.InitiativePlan) (gen.InitiativePlanResult, error) {
		out, err := h.plan(ctx, id, plan)
		if db.IsUniqueViolation(err, aimKeyIndex) {
			out, err = h.plan(ctx, id, plan)
		}
		return out, err
	}
}

func (h *Handlers) plan(ctx context.Context, id uuid.UUID, plan gen.InitiativePlan) (gen.InitiativePlanResult, error) {
	var out gen.InitiativePlanResult
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		row, err := initiative.Lock(ctx, q, id)
		if err != nil {
			return err
		}
		state := initiative.State(row.State)
		ok := false
		for _, s := range planStates {
			ok = ok || s == state
		}
		if !ok {
			return problem.InvalidState("The initiative is " + row.State + ", so it takes no plan")
		}
		planned, err := h.svc.CreatePlan(ctx, tx, id, plan)
		if err != nil {
			return err
		}
		if state == initiative.Approved {
			if err := initiative.SystemTransition(ctx, q, row, initiative.Building); err != nil {
				return err
			}
		}
		out = gen.InitiativePlanResult{Tasks: make([]gen.PlannedTaskResult, 0, len(planned))}
		for _, p := range planned {
			out.Tasks = append(out.Tasks, gen.PlannedTaskResult{Key: p.Key, Reused: p.Reused, Task: summary(p.Task)})
		}
		summaries := make([]*gen.TaskSummary, 0, len(out.Tasks))
		for i := range out.Tasks {
			summaries = append(summaries, &out.Tasks[i].Task)
		}
		if err := fillOpenConditions(ctx, q, summaries); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return gen.InitiativePlanResult{}, err
	}
	return out, nil
}
