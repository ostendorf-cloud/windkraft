// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// maxImportBytes is the size of a YAML import, as the contract says.
const maxImportBytes = 262144

// Handlers implements the workflow operations of the contract.
type Handlers struct {
	pool   *pgxpool.Pool
	logger *slog.Logger
	bus    events.Bus
	// onReplaced runs after a replace committed. The task domain moves tasks
	// on a removed step to needs attention. It may be nil.
	onReplaced func(ctx context.Context, workflowID uuid.UUID) error
	schema     *openapi3.SchemaRef
}

// NewHandlers returns the handlers on a pool.
func NewHandlers(pool *pgxpool.Pool, logger *slog.Logger, bus events.Bus, onReplaced func(context.Context, uuid.UUID) error) (*Handlers, error) {
	spec, err := gen.GetSpec()
	if err != nil {
		return nil, fmt.Errorf("load the contract: %w", err)
	}
	schema := spec.Components.Schemas["WorkflowWrite"]
	if schema == nil {
		return nil, fmt.Errorf("the contract has no schema WorkflowWrite")
	}
	if bus == nil {
		bus = events.Discard{}
	}
	return &Handlers{pool: pool, logger: logger, bus: bus, onReplaced: onReplaced, schema: schema}, nil
}

func toAPI(w sqlcgen.Workflow) (gen.Workflow, error) {
	steps, err := Load(w.Document)
	if err != nil {
		return gen.Workflow{}, fmt.Errorf("load workflow %s: %w", w.ID, err)
	}
	return gen.Workflow{
		Id: w.ID, Name: w.Name, Version: int(w.Version), Steps: steps,
		CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt,
	}, nil
}

// check validates the steps against the accounts that exist.
func check(ctx context.Context, q *sqlcgen.Queries, steps []gen.Step) error {
	names := AccountNames(steps)
	accounts := make(map[string]string, len(names))
	if len(names) > 0 {
		rows, err := q.ListAccountFamilies(ctx, names)
		if err != nil {
			return fmt.Errorf("look up provider accounts: %w", err)
		}
		for _, r := range rows {
			accounts[r.Name] = r.Family
		}
	}
	if fields := Validate(steps, accounts); len(fields) > 0 {
		return problem.Invalid(fields...)
	}
	return nil
}

// ListWorkflows returns a page of workflows ordered by name.
func (h *Handlers) ListWorkflows(ctx context.Context, req gen.ListWorkflowsRequestObject) (gen.ListWorkflowsResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	name, id := cursor.After()
	rows, err := sqlcgen.New(h.pool).ListWorkflows(ctx, sqlcgen.ListWorkflowsParams{AfterName: name, AfterID: id, PageSize: page.Fetch(size)})
	if err != nil {
		return nil, fmt.Errorf("list workflows: %w", err)
	}
	rows, next := page.Cut(rows, size, func(w sqlcgen.Workflow) page.Cursor { return page.Cursor{Name: w.Name, ID: w.ID} })
	items := make([]gen.Workflow, 0, len(rows))
	for _, r := range rows {
		w, err := toAPI(r)
		if err != nil {
			// One unreadable document must not hide the others.
			h.logger.ErrorContext(ctx, "skip an unreadable workflow", "workflow_id", r.ID, "error", err)
			continue
		}
		items = append(items, w)
	}
	return gen.ListWorkflows200JSONResponse{Items: items, NextCursor: next}, nil
}

// CreateWorkflow validates and stores a workflow.
func (h *Handlers) CreateWorkflow(ctx context.Context, req gen.CreateWorkflowRequestObject) (gen.CreateWorkflowResponseObject, error) {
	w, err := h.create(ctx, *req.Body)
	if err != nil {
		return nil, err
	}
	h.bus.Publish(events.Event{Kind: events.KindWorkflow, ID: w.Id})
	return gen.CreateWorkflow201JSONResponse(w), nil
}

func (h *Handlers) create(ctx context.Context, body gen.WorkflowWrite) (gen.Workflow, error) {
	steps := Normalize(body.Steps)
	var out sqlcgen.Workflow
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		if err := check(ctx, q, steps); err != nil {
			return err
		}
		raw, err := Marshal(steps)
		if err != nil {
			return err
		}
		out, err = q.CreateWorkflow(ctx, sqlcgen.CreateWorkflowParams{Name: body.Name, Document: raw})
		if err != nil {
			return fmt.Errorf("create workflow: %w", err)
		}
		return nil
	})
	if err != nil {
		return gen.Workflow{}, err
	}
	return toAPI(out)
}

// GetWorkflow returns one workflow with its steps.
func (h *Handlers) GetWorkflow(ctx context.Context, req gen.GetWorkflowRequestObject) (gen.GetWorkflowResponseObject, error) {
	row, err := sqlcgen.New(h.pool).GetWorkflow(ctx, req.WorkflowId)
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get workflow: %w", err)
	}
	w, err := toAPI(row)
	if err != nil {
		return nil, err
	}
	return gen.GetWorkflow200JSONResponse(w), nil
}

// ReplaceWorkflow replaces name and steps when the version matches.
func (h *Handlers) ReplaceWorkflow(ctx context.Context, req gen.ReplaceWorkflowRequestObject) (gen.ReplaceWorkflowResponseObject, error) {
	steps := Normalize(req.Body.Steps)
	var out sqlcgen.Workflow
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		current, err := q.GetWorkflowForUpdate(ctx, req.WorkflowId)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock workflow: %w", err)
		}
		if int(current.Version) != req.Body.Version {
			return problem.Conflict("The workflow changed since you read it")
		}
		if err := check(ctx, q, steps); err != nil {
			return err
		}
		raw, err := Marshal(steps)
		if err != nil {
			return err
		}
		out, err = q.UpdateWorkflow(ctx, sqlcgen.UpdateWorkflowParams{ID: req.WorkflowId, Name: req.Body.Name, Document: raw})
		if err != nil {
			return fmt.Errorf("update workflow: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// A task that stands on a step whose key is gone needs attention with the
	// reason step_missing. The scheduler repeats this check on every tick.
	if h.onReplaced != nil {
		if err := h.onReplaced(ctx, req.WorkflowId); err != nil {
			h.logger.ErrorContext(ctx, "check the steps of the tasks", "workflow_id", req.WorkflowId, "error", err)
		}
	}
	w, err := toAPI(out)
	if err != nil {
		return nil, err
	}
	h.bus.Publish(events.Event{Kind: events.KindWorkflow, ID: w.Id})
	return gen.ReplaceWorkflow200JSONResponse(w), nil
}

// ExportWorkflow returns the workflow as YAML in the shape of WorkflowWrite.
func (h *Handlers) ExportWorkflow(ctx context.Context, req gen.ExportWorkflowRequestObject) (gen.ExportWorkflowResponseObject, error) {
	row, err := sqlcgen.New(h.pool).GetWorkflow(ctx, req.WorkflowId)
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get workflow: %w", err)
	}
	w, err := toAPI(row)
	if err != nil {
		return nil, err
	}
	data, err := ExportYAML(w.Name, w.Steps)
	if err != nil {
		return nil, fmt.Errorf("export workflow: %w", err)
	}
	return gen.ExportWorkflow200ApplicationyamlResponse{Body: bytes.NewReader(data), ContentLength: int64(len(data))}, nil
}

// ImportWorkflow creates a workflow from YAML.
func (h *Handlers) ImportWorkflow(ctx context.Context, req gen.ImportWorkflowRequestObject) (gen.ImportWorkflowResponseObject, error) {
	data, err := io.ReadAll(io.LimitReader(req.Body, maxImportBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read import: %w", err)
	}
	if len(data) > maxImportBytes {
		return nil, problem.Invalid(problem.Field("body", gen.TooLong))
	}
	body, err := ParseYAML(data, h.schema)
	if err != nil {
		return nil, err
	}
	w, err := h.create(ctx, body)
	if err != nil {
		return nil, err
	}
	h.bus.Publish(events.Event{Kind: events.KindWorkflow, ID: w.Id})
	return gen.ImportWorkflow201JSONResponse(w), nil
}
