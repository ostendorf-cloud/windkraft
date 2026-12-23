// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

func originOf(w sqlcgen.GetWorkflowRow) *gen.WorkflowOrigin {
	if w.OriginWorkflowID == nil || w.OriginRevision == nil || w.OriginName == nil {
		return nil
	}
	return &gen.WorkflowOrigin{WorkflowId: *w.OriginWorkflowID, Name: *w.OriginName, Revision: int(*w.OriginRevision)}
}

// CopyWorkflow creates a workflow of a person with the text and the run
// settings of another one.
func (h *Handlers) CopyWorkflow(ctx context.Context, req gen.CopyWorkflowRequestObject) (gen.CopyWorkflowResponseObject, error) {
	var out gen.Workflow
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		// Before the source is read: the copy stores the names its choices have now.
		if err := lockAccounts(ctx, q); err != nil {
			return err
		}
		source, err := q.GetWorkflow(ctx, req.WorkflowId)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("get workflow: %w", err)
		}
		w, err := h.toAPI(source)
		if err != nil {
			return err
		}
		origin := source.OriginRevisionID
		if source.Builtin != nil {
			origin = &source.RevisionID
		}
		var name string
		if req.Body != nil && req.Body.Name != nil {
			name = *req.Body.Name
		} else {
			taken, err := q.ListWorkflowNames(ctx)
			if err != nil {
				return fmt.Errorf("list the names of the workflows: %w", err)
			}
			name = unusedName(w.Name, "own", taken)
		}
		id, err := h.insert(ctx, q, name, w.Rules, w.Steps, origin)
		if err != nil {
			return err
		}
		out, err = h.read(ctx, q, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	h.bus.Publish(events.Event{Kind: events.KindWorkflow, ID: out.Id})
	return gen.CopyWorkflow201JSONResponse(out), nil
}

// DeleteWorkflow takes a workflow of a person that nothing uses out of the lists.
func (h *Handlers) DeleteWorkflow(ctx context.Context, req gen.DeleteWorkflowRequestObject) (gen.DeleteWorkflowResponseObject, error) {
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		// The lock keeps a project from switching to it and a run from pinning
		// a task to it until the delete is done.
		current, err := q.LockWorkflow(ctx, req.WorkflowId)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock workflow: %w", err)
		}
		if current.Builtin != nil {
			return errBuiltIn
		}
		if err := checkUnused(ctx, q, req.WorkflowId); err != nil {
			return err
		}
		if err := q.DeleteWorkflow(ctx, req.WorkflowId); err != nil {
			return fmt.Errorf("delete workflow: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	h.bus.Publish(events.Event{Kind: events.KindWorkflow, ID: req.WorkflowId})
	return gen.DeleteWorkflow204Response{}, nil
}

// checkUnused returns a conflict that lists what still uses a workflow.
func checkUnused(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) error {
	projects, err := q.ListProjectNamesOfWorkflow(ctx, id)
	if err != nil {
		return fmt.Errorf("list the projects of the workflow: %w", err)
	}
	tasks, err := q.ListOpenTaskNumbersOfWorkflow(ctx, id)
	if err != nil {
		return fmt.Errorf("list the tasks of the workflow: %w", err)
	}
	var uses []string
	for _, p := range projects {
		uses = append(uses, "the project "+p)
	}
	for _, n := range tasks {
		uses = append(uses, "the task #"+strconv.FormatInt(n, 10))
	}
	if len(uses) == 0 {
		return nil
	}
	return problem.Conflict(fmt.Sprintf("The workflow is used by %s. Choose another workflow for the projects and finish or cancel the tasks first", strings.Join(uses, ", ")))
}

// CompareWorkflow returns how a copy differs from the current text of the
// built-in workflow it came from.
func (h *Handlers) CompareWorkflow(ctx context.Context, req gen.CompareWorkflowRequestObject) (gen.CompareWorkflowResponseObject, error) {
	q := sqlcgen.New(h.pool)
	row, err := q.GetWorkflow(ctx, req.WorkflowId)
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get workflow: %w", err)
	}
	origin := originOf(row)
	if origin == nil {
		return nil, problem.ErrNotFound
	}
	mine, err := Newest(ctx, q, req.WorkflowId)
	if err != nil {
		return nil, err
	}
	current, err := Newest(ctx, q, origin.WorkflowId)
	if err != nil {
		return nil, err
	}
	sections, err := compare(current, mine)
	if err != nil {
		return nil, err
	}
	return gen.CompareWorkflow200JSONResponse{Origin: *origin, Sections: sections}, nil
}

// GetWorkflowRevision returns one revision, also of a deleted workflow.
func (h *Handlers) GetWorkflowRevision(ctx context.Context, req gen.GetWorkflowRevisionRequestObject) (gen.GetWorkflowRevisionResponseObject, error) {
	row, err := sqlcgen.New(h.pool).GetRevisionByNumber(ctx, sqlcgen.GetRevisionByNumberParams{
		WorkflowID: req.WorkflowId, Number: int32(req.Number), //nolint:gosec // The contract bounds the number.
	})
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get revision: %w", err)
	}
	v, err := versionOf(sqlcgen.GetRevisionRow(row))
	if err != nil {
		return nil, err
	}
	return gen.GetWorkflowRevision200JSONResponse{WorkflowId: v.WorkflowID, Number: v.Number, Name: v.Name, Rules: v.Rules, Steps: v.Steps}, nil
}
