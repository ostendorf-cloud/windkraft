// SPDX-License-Identifier: Elastic-2.0

package task

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// Hold holds a waiting task or one in the backlog for the actor and returns the
// task and the ID of the hold.
func Hold(ctx context.Context, tx *engine.Tx, actor engine.Actor, id uuid.UUID, body gen.TaskHoldCreate) (gen.Task, uuid.UUID, error) {
	hold, err := tx.Hold(ctx, id, actor, body.Reason, body.UntilTaskId)
	if err != nil {
		return gen.Task{}, uuid.Nil, err
	}
	out, err := load(ctx, tx.Service(), tx.Queries(), id)
	return out, hold, err
}

// EndHold ends the hold of a task and returns the task.
func EndHold(ctx context.Context, tx *engine.Tx, id uuid.UUID, reason string) (gen.Task, error) {
	if err := tx.EndHold(ctx, id, reason); err != nil {
		return gen.Task{}, err
	}
	return load(ctx, tx.Service(), tx.Queries(), id)
}

// HoldTask holds a waiting task or one in the backlog.
func (h *Handlers) HoldTask(ctx context.Context, req gen.HoldTaskRequestObject) (gen.HoldTaskResponseObject, error) {
	if req.Body == nil {
		return nil, problem.Invalid(problem.Field("reason", gen.Required))
	}
	var out gen.Task
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		var err error
		out, _, err = Hold(ctx, tx, actorOf(ctx), req.TaskId, *req.Body)
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.HoldTask200JSONResponse(out), nil
}

// EndTaskHold ends the hold of a task.
func (h *Handlers) EndTaskHold(ctx context.Context, req gen.EndTaskHoldRequestObject) (gen.EndTaskHoldResponseObject, error) {
	var out gen.Task
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		var err error
		out, err = EndHold(ctx, tx, req.TaskId, engine.HoldEnded)
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.EndTaskHold200JSONResponse(out), nil
}

// holdsOf reads the open holds of tasks in one query, by task.
func holdsOf(ctx context.Context, q *sqlcgen.Queries, ids []uuid.UUID) (map[uuid.UUID]*gen.TaskHold, error) {
	rows, err := q.ListOpenHolds(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list the holds: %w", err)
	}
	out := make(map[uuid.UUID]*gen.TaskHold, len(rows))
	for _, r := range rows {
		hold := &gen.TaskHold{
			Reason: r.Reason, CreatedAt: r.CreatedAt, HeldBy: gen.TaskHoldAuthor{ByOrchestrator: r.ByOrchestrator},
		}
		if r.UserID != nil && r.GithubLogin != nil {
			u := gen.User{Id: *r.UserID, GithubLogin: *r.GithubLogin, Name: r.UserName}
			if r.AvatarUrl != nil {
				u.AvatarUrl = *r.AvatarUrl
			}
			hold.HeldBy.User = &u
		}
		if r.UntilID != nil {
			hold.UntilTask = &gen.TaskHoldUntil{
				Id: *r.UntilID, Number: int(*r.UntilNumber), ProjectId: *r.UntilProjectID,
				Title: *r.UntilTitle, State: gen.TaskState(*r.UntilState),
			}
		}
		out[r.TaskID] = hold
	}
	return out, nil
}
