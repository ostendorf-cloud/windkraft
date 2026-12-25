// SPDX-License-Identifier: Elastic-2.0

package project

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// maxPriorityGroups bounds the groups, so their list needs no paging.
const maxPriorityGroups = 50

// groupNameKey is the unique constraint of the name of a group.
const groupNameKey = "priority_groups_name_key"

func groupOf(g sqlcgen.GetPriorityGroupRow) gen.PriorityGroup {
	return gen.PriorityGroup{
		Id: g.ID, Name: g.Name, Position: int(g.Position), ProjectCount: int(g.ProjectCount),
		CreatedAt: g.CreatedAt, UpdatedAt: g.UpdatedAt,
	}
}

// changeGroups runs a change of the priority groups in one transaction, after
// every other change of them, and publishes one project event for it. The
// change may fill in the event, so it is read after the transaction.
func (h *Handlers) changeGroups(ctx context.Context, event *events.Event, change func(q *sqlcgen.Queries) error) error {
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		if err := q.LockPriorityGroups(ctx); err != nil {
			return fmt.Errorf("lock priority groups: %w", err)
		}
		return change(q)
	})
	if err != nil {
		return err
	}
	h.bus.Publish(*event)
	return nil
}

func getGroup(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (sqlcgen.GetPriorityGroupRow, error) {
	g, err := q.GetPriorityGroup(ctx, id)
	if db.IsNoRows(err) {
		return g, problem.ErrNotFound
	}
	if err != nil {
		return g, fmt.Errorf("get priority group: %w", err)
	}
	return g, nil
}

// ListPriorityGroups returns every group in its order.
func (h *Handlers) ListPriorityGroups(ctx context.Context, _ gen.ListPriorityGroupsRequestObject) (gen.ListPriorityGroupsResponseObject, error) {
	rows, err := sqlcgen.New(h.pool).ListPriorityGroups(ctx, maxPriorityGroups)
	if err != nil {
		return nil, fmt.Errorf("list priority groups: %w", err)
	}
	items := make([]gen.PriorityGroup, 0, len(rows))
	for _, r := range rows {
		items = append(items, groupOf(sqlcgen.GetPriorityGroupRow(r)))
	}
	return gen.ListPriorityGroups200JSONResponse{Items: items}, nil
}

// CreatePriorityGroup adds a group behind the last one.
func (h *Handlers) CreatePriorityGroup(ctx context.Context, req gen.CreatePriorityGroupRequestObject) (gen.CreatePriorityGroupResponseObject, error) {
	var out gen.PriorityGroup
	event := events.Event{Kind: events.KindProject}
	err := h.changeGroups(ctx, &event, func(q *sqlcgen.Queries) error {
		count, err := q.CountPriorityGroups(ctx)
		if err != nil {
			return fmt.Errorf("count priority groups: %w", err)
		}
		if count >= maxPriorityGroups {
			return problem.InvalidState(fmt.Sprintf("There are %d priority groups, more are not possible", maxPriorityGroups))
		}
		id, err := q.CreatePriorityGroup(ctx, sqlcgen.CreatePriorityGroupParams{Name: req.Body.Name, Position: count + 1})
		if db.IsUniqueViolation(err, groupNameKey) {
			return problem.Invalid(problem.Field("name", gen.NotUnique))
		}
		if err != nil {
			return fmt.Errorf("create priority group: %w", err)
		}
		g, err := getGroup(ctx, q, id)
		out, event.ID = groupOf(g), id
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.CreatePriorityGroup201JSONResponse(out), nil
}

// UpdatePriorityGroup renames a group, moves it, or both.
func (h *Handlers) UpdatePriorityGroup(ctx context.Context, req gen.UpdatePriorityGroupRequestObject) (gen.UpdatePriorityGroupResponseObject, error) {
	id := req.PriorityGroupId
	var out gen.PriorityGroup
	err := h.changeGroups(ctx, &events.Event{Kind: events.KindProject, ID: id}, func(q *sqlcgen.Queries) error {
		g, err := getGroup(ctx, q, id)
		if err != nil {
			return err
		}
		if to := req.Body.Position; to != nil {
			count, err := q.CountPriorityGroups(ctx)
			if err != nil {
				return fmt.Errorf("count priority groups: %w", err)
			}
			if *to < 1 || *to > int(count) {
				return problem.Invalid(problem.Field("position", gen.OutOfRange))
			}
			if err := q.MovePriorityGroup(ctx, sqlcgen.MovePriorityGroupParams{ID: id, FromPosition: g.Position, ToPosition: int32(*to)}); err != nil { //nolint:gosec // Between 1 and the count, checked above.
				return fmt.Errorf("move priority group: %w", err)
			}
		}
		if name := req.Body.Name; name != nil {
			err := q.RenamePriorityGroup(ctx, sqlcgen.RenamePriorityGroupParams{ID: id, Name: *name})
			if db.IsUniqueViolation(err, groupNameKey) {
				return problem.Invalid(problem.Field("name", gen.NotUnique))
			}
			if err != nil {
				return fmt.Errorf("rename priority group: %w", err)
			}
		}
		g, err = getGroup(ctx, q, id)
		out = groupOf(g)
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.UpdatePriorityGroup200JSONResponse(out), nil
}

// DeletePriorityGroup removes a group. Its projects are then without one, and
// the groups behind it move one number up.
func (h *Handlers) DeletePriorityGroup(ctx context.Context, req gen.DeletePriorityGroupRequestObject) (gen.DeletePriorityGroupResponseObject, error) {
	id := req.PriorityGroupId
	err := h.changeGroups(ctx, &events.Event{Kind: events.KindProject, ID: id}, func(q *sqlcgen.Queries) error {
		position, err := q.DeletePriorityGroup(ctx, id)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("delete priority group: %w", err)
		}
		if err := q.ClosePriorityGroupGap(ctx, position); err != nil {
			return fmt.Errorf("close the gap: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.DeletePriorityGroup204Response{}, nil
}

// SetProjectPriorityGroup puts a project into a group, or takes it out.
func (h *Handlers) SetProjectPriorityGroup(ctx context.Context, req gen.SetProjectPriorityGroupRequestObject) (gen.SetProjectPriorityGroupResponseObject, error) {
	var out gen.Project
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		var err error
		out, err = SetPriorityGroupIn(ctx, q, req.ProjectId, req.Body.PriorityGroupId)
		return err
	})
	if err != nil {
		return nil, err
	}
	h.GroupChanged(out.Id)
	return gen.SetProjectPriorityGroup200JSONResponse(out), nil
}

// GroupChanged publishes the change of a project after the commit.
func (h *Handlers) GroupChanged(id uuid.UUID) {
	h.bus.Publish(events.Event{Kind: events.KindProject, ID: id, ProjectID: &id})
}

// SetPriorityGroupIn puts a project into a group, or takes it out, inside the
// transaction of q. It takes the lock of the groups before the row of the
// project, as every change of the groups does.
func SetPriorityGroupIn(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, group *uuid.UUID) (gen.Project, error) {
	var out gen.Project
	if err := q.LockPriorityGroups(ctx); err != nil {
		return out, fmt.Errorf("lock priority groups: %w", err)
	}
	if _, err := q.GetProjectForUpdate(ctx, id); db.IsNoRows(err) {
		return out, problem.ErrNotFound
	} else if err != nil {
		return out, fmt.Errorf("lock project: %w", err)
	}
	if group != nil {
		if _, err := q.GetPriorityGroup(ctx, *group); db.IsNoRows(err) {
			return out, problem.Invalid(problem.Field("priority_group_id", gen.UnknownPriorityGroup))
		} else if err != nil {
			return out, fmt.Errorf("get priority group: %w", err)
		}
	}
	row, err := q.SetProjectPriorityGroup(ctx, sqlcgen.SetProjectPriorityGroupParams{ID: id, PriorityGroupID: group})
	if err != nil {
		return out, fmt.Errorf("set the priority group: %w", err)
	}
	runners, err := runnerIDs(ctx, q, []uuid.UUID{id})
	if err != nil {
		return out, err
	}
	updated := []gen.Project{toAPI(row, runners[id])}
	if err := fillDefaultBranch(ctx, q, updated); err != nil {
		return out, err
	}
	return updated[0], nil
}
