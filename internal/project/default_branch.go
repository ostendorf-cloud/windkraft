// SPDX-License-Identifier: Elastic-2.0

package project

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// fillDefaultBranch adds the last look at the default branch to the projects.
func fillDefaultBranch(ctx context.Context, q *sqlcgen.Queries, projects []gen.Project) error {
	ids := make([]uuid.UUID, len(projects))
	for i, p := range projects {
		ids[i] = p.Id
	}
	rows, err := q.ListDefaultBranchChecks(ctx, ids)
	if err != nil {
		return fmt.Errorf("list the default branches: %w", err)
	}
	for _, r := range rows {
		c := gen.DefaultBranchChecks{
			State: gen.DefaultBranchState(r.State), HeadSha: r.HeadSha, CheckedAt: r.CheckedAt, RedChecks: []gen.RedCheck{},
		}
		if r.Error != "" {
			c.Error = &r.Error
		}
		if err := json.Unmarshal(r.RedChecks, &c.RedChecks); err != nil {
			return fmt.Errorf("read the red checks: %w", err)
		}
		if r.HeldSince != nil {
			c.MergeHold = &gen.MergeHold{Since: *r.HeldSince, LiftedAt: r.LiftedAt, RepairTaskId: r.RepairTaskID, RepairTaskNumber: r.RepairTaskNumber}
		}
		for i := range projects {
			if projects[i].Id == r.ProjectID {
				projects[i].DefaultBranchChecks = &c
			}
		}
	}
	return nil
}

// LiftMergeHold lets the merges of a project go on although its default branch is red.
func (h *Handlers) LiftMergeHold(ctx context.Context, req gen.LiftMergeHoldRequestObject) (gen.LiftMergeHoldResponseObject, error) {
	user, ok := auth.UserFrom(ctx)
	if !ok || h.lift == nil {
		return nil, problem.ErrNotFound
	}
	if err := h.lift(ctx, req.ProjectId, user.ID); err != nil {
		return nil, err
	}
	out, err := h.GetProject(ctx, gen.GetProjectRequestObject(req))
	if err != nil {
		return nil, err
	}
	project, ok := out.(gen.GetProject200JSONResponse)
	if !ok {
		return nil, problem.ErrNotFound
	}
	return gen.LiftMergeHold200JSONResponse(project), nil
}
