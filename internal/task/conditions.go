// SPDX-License-Identifier: Elastic-2.0

package task

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// conditionOf converts a stored condition to the API form.
func conditionOf(r sqlcgen.ListConditionsOfTasksRow) gen.Condition {
	c := gen.Condition{
		Id: r.ID, Kind: gen.ConditionKind(r.Kind), State: gen.ConditionStateOpen, Target: r.Target, Expect: r.Expect,
		JsonField: r.JsonField, DeadlineAt: r.DeadlineAt, SatisfiedAt: r.SatisfiedAt, LastCheckedAt: r.LastCheckedAt,
		LastDetail: r.LastDetail,
	}
	switch {
	case r.SatisfiedAt != nil:
		c.State = gen.ConditionStateSatisfied
	case r.FailedAt != nil:
		c.State = gen.ConditionStateFailed
	}
	if r.DependsOnTaskID != nil && r.DependsOnNumber != nil {
		ref := gen.TaskRef{Id: *r.DependsOnTaskID, Number: int(*r.DependsOnNumber), ProjectId: *r.DependsOnProjectID}
		if r.DependsOnTitle != nil {
			ref.Title = *r.DependsOnTitle
		}
		if r.DependsOnState != nil {
			ref.State = gen.TaskState(*r.DependsOnState)
		}
		c.DependsOn = &ref
	}
	return c
}

// loadConditions returns the conditions of one task, oldest first.
func loadConditions(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) ([]gen.Condition, error) {
	rows, err := q.ListConditionsOfTasks(ctx, []uuid.UUID{id})
	if err != nil {
		return nil, fmt.Errorf("list conditions: %w", err)
	}
	out := make([]gen.Condition, 0, len(rows))
	for _, r := range rows {
		out = append(out, conditionOf(r))
	}
	return out, nil
}

// fillOpenConditions sets open_conditions on a page of summaries with one query.
func fillOpenConditions(ctx context.Context, q *sqlcgen.Queries, tasks []*gen.TaskSummary) error {
	if len(tasks) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, 0, len(tasks))
	for _, t := range tasks {
		ids = append(ids, t.Id)
	}
	rows, err := q.CountOpenConditionsOfTasks(ctx, ids)
	if err != nil {
		return fmt.Errorf("count open conditions: %w", err)
	}
	open := make(map[uuid.UUID]int, len(rows))
	for _, r := range rows {
		open[r.TaskID] = int(r.Open)
	}
	for _, t := range tasks {
		t.OpenConditions = open[t.Id]
	}
	return nil
}

// DeleteTaskCondition removes one condition of a task.
func (h *Handlers) DeleteTaskCondition(ctx context.Context, req gen.DeleteTaskConditionRequestObject) (gen.DeleteTaskConditionResponseObject, error) {
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		row, err := q.GetTaskForUpdate(ctx, req.TaskId)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock task: %w", err)
		}
		n, err := q.DeleteTaskCondition(ctx, sqlcgen.DeleteTaskConditionParams{TaskID: row.ID, ID: req.ConditionId})
		if err != nil {
			return fmt.Errorf("delete condition: %w", err)
		}
		if n == 0 {
			return problem.ErrNotFound
		}
		pid, tid := row.ProjectID, row.ID
		tx.Publish(events.Event{Kind: events.KindTask, ID: tid, TaskID: &tid, ProjectID: &pid})
		tx.After(func(context.Context) { tx.Service().Wake() })
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.DeleteTaskCondition204Response{}, nil
}

func pointers(items []gen.TaskSummary) []*gen.TaskSummary {
	out := make([]*gen.TaskSummary, 0, len(items))
	for i := range items {
		out = append(out, &items[i])
	}
	return out
}
