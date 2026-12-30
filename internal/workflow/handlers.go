// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"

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

// contract is parsed once per process. It is the copy of this package: the
// request validation of the server changes its own.
var contract = sync.OnceValues(gen.GetSpec)

// Handlers implements the workflow operations of the contract.
type Handlers struct {
	pool   *pgxpool.Pool
	logger *slog.Logger
	bus    events.Bus
	// onReplaced runs after a replace committed. The task domain moves tasks
	// on a removed step to needs attention. It may be nil.
	onReplaced func(ctx context.Context, workflowID uuid.UUID) error
	schema     *openapi3.SchemaRef
	// release is the version of this server: the version of a built-in workflow.
	release string
}

// NewHandlers returns the handlers on a pool.
func NewHandlers(pool *pgxpool.Pool, logger *slog.Logger, bus events.Bus, onReplaced func(context.Context, uuid.UUID) error, release string) (*Handlers, error) {
	spec, err := contract()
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
	return &Handlers{pool: pool, logger: logger, bus: bus, onReplaced: onReplaced, schema: schema, release: release}, nil
}

func (h *Handlers) toAPI(w sqlcgen.GetWorkflowRow) (gen.Workflow, error) {
	v, err := versionOf(sqlcgen.GetRevisionRow{
		WorkflowID: w.ID, Name: w.Name, Builtin: w.Builtin, RunSettings: w.RunSettings,
		RevisionID: w.RevisionID, Revision: w.Revision, Document: w.Document,
	})
	if err != nil {
		return gen.Workflow{}, err
	}
	out := gen.Workflow{
		Id: w.ID, Name: w.Name, Version: int(w.Version), Revision: int(w.Revision), Origin: originOf(w), Rules: v.Rules, Steps: v.Steps,
		CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt,
	}
	if w.Builtin != nil {
		out.BuiltIn, out.Release = true, &h.release
	}
	return out, nil
}

func (h *Handlers) read(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (gen.Workflow, error) {
	row, err := q.GetWorkflow(ctx, id)
	if db.IsNoRows(err) {
		return gen.Workflow{}, problem.ErrNotFound
	}
	if err != nil {
		return gen.Workflow{}, fmt.Errorf("get workflow: %w", err)
	}
	return h.toAPI(row)
}

// ownName keeps the name of a workflow of a person apart from the names of the
// built-in ones, so a name stays unique: an import of an export of a built-in
// workflow gets the name with "(own)".
func ownName(ctx context.Context, q *sqlcgen.Queries, name string) (string, error) {
	releases, err := Builtins()
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(releases, func(b Builtin) bool { return b.Name == name }) {
		return name, nil
	}
	taken, err := q.ListWorkflowNames(ctx)
	if err != nil {
		return "", fmt.Errorf("list the names of the workflows: %w", err)
	}
	return unusedName(name, "own", taken), nil
}

// errBuiltIn refuses a change of a built-in workflow.
var errBuiltIn = &problem.Error{Code: gen.BuiltInWorkflow, Title: "A built-in workflow is read only: only what runs a step and its time limit can change"}

// lockAccounts holds off a rename of an account while a workflow is saved, so
// that the steps are checked against the names that hold afterwards.
func lockAccounts(ctx context.Context, q *sqlcgen.Queries) error {
	if err := q.LockProviderAccounts(ctx); err != nil {
		return fmt.Errorf("lock provider accounts: %w", err)
	}
	return nil
}

// check validates the steps against the accounts that exist.
func check(ctx context.Context, q *sqlcgen.Queries, steps []gen.Step) error {
	defaults, err := q.GetSettingsForShare(ctx)
	if err != nil {
		return fmt.Errorf("read token defaults: %w", err)
	}
	for i, step := range steps {
		if step.Agent != nil {
			if err := ResolveTokens(step.Key, step.Agent, defaults, nil).validate(fmt.Sprintf("steps[%d].agent.", i)); err != nil {
				return err
			}
		}
	}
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
	rows, next := page.Cut(rows, size, func(w sqlcgen.ListWorkflowsRow) page.Cursor { return page.Cursor{Name: w.Name, ID: w.ID} })
	items := make([]gen.Workflow, 0, len(rows))
	for _, r := range rows {
		w, err := h.toAPI(sqlcgen.GetWorkflowRow(r))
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
	var out gen.Workflow
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		if err := lockAccounts(ctx, q); err != nil {
			return err
		}
		var rules string
		if body.Rules != nil {
			rules = *body.Rules
		} else {
			var err error
			if rules, err = ReleaseRules(); err != nil {
				return err
			}
		}
		id, err := h.insert(ctx, q, body.Name, rules, body.Steps, nil)
		if err != nil {
			return err
		}
		out, err = h.read(ctx, q, id)
		return err
	})
	if err != nil {
		return gen.Workflow{}, err
	}
	return out, nil
}

// insert checks and stores a workflow of a person.
func (h *Handlers) insert(ctx context.Context, q *sqlcgen.Queries, name, rules string, steps []gen.Step, origin *uuid.UUID) (uuid.UUID, error) {
	steps = Normalize(steps)
	if err := check(ctx, q, steps); err != nil {
		return uuid.Nil, err
	}
	raw, _, own, err := textDocument(rules, steps, nil)
	if err != nil {
		return uuid.Nil, err
	}
	name, err = ownName(ctx, q, name)
	if err != nil {
		return uuid.Nil, err
	}
	return insertWorkflow(ctx, q, newWorkflow{name: name, document: raw, settings: own, origin: origin})
}

// GetWorkflow returns one workflow with its steps.
func (h *Handlers) GetWorkflow(ctx context.Context, req gen.GetWorkflowRequestObject) (gen.GetWorkflowResponseObject, error) {
	w, err := h.read(ctx, sqlcgen.New(h.pool), req.WorkflowId)
	if err != nil {
		return nil, err
	}
	return gen.GetWorkflow200JSONResponse(w), nil
}

// ReplaceWorkflow replaces name, rules and steps when the version matches. A
// changed text makes a new revision, a change of only run settings makes none.
func (h *Handlers) ReplaceWorkflow(ctx context.Context, req gen.ReplaceWorkflowRequestObject) (gen.ReplaceWorkflowResponseObject, error) {
	var out gen.Workflow
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		var err error
		out, err = h.ReplaceIn(ctx, q, req.WorkflowId, *req.Body)
		return err
	})
	if err != nil {
		return nil, err
	}
	h.Replaced(ctx, req.WorkflowId)
	return gen.ReplaceWorkflow200JSONResponse(out), nil
}

func (h *Handlers) replace(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, body gen.WorkflowReplace) error {
	if err := lockAccounts(ctx, q); err != nil {
		return err
	}
	current, err := q.LockWorkflow(ctx, id)
	if db.IsNoRows(err) {
		return problem.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock workflow: %w", err)
	}
	if int(current.Version) != body.Version {
		return problem.Conflict("The workflow changed since you read it")
	}
	v, err := Newest(ctx, q, id)
	if err != nil {
		return err
	}
	rules := v.Rules
	if body.Rules != nil {
		rules = *body.Rules
	}
	steps := Normalize(body.Steps)
	preserveLimits(steps, v.settings)
	var limits map[string]int
	if current.Builtin != nil {
		limits = agentTimeouts(v.text)
	}
	same, raw, text, own, err := v.sameText(rules, steps, limits)
	if err != nil {
		return err
	}
	name := body.Name
	if current.Builtin != nil {
		if !same || name != v.Name {
			return errBuiltIn
		}
	} else if name, err = ownName(ctx, q, name); err != nil {
		return err
	}
	if err := check(ctx, q, steps); err != nil {
		return err
	}
	var revision *uuid.UUID
	if !same {
		added, err := addRevision(ctx, q, id, raw, nil)
		if err != nil {
			return err
		}
		revision = &added
	}
	return updateWorkflow(ctx, q, id, name, v.settings.replace(text, own), revision)
}

// ReplaceIn replaces a workflow inside the transaction of the caller and
// returns it. The caller then calls Replaced after the commit.
func (h *Handlers) ReplaceIn(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, body gen.WorkflowReplace) (gen.Workflow, error) {
	if err := h.replace(ctx, q, id, body); err != nil {
		return gen.Workflow{}, err
	}
	return h.read(ctx, q, id)
}

// Read returns one workflow.
func (h *Handlers) Read(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (gen.Workflow, error) {
	return h.read(ctx, q, id)
}

// Replaced runs what follows a committed replace: the tasks on a removed step
// are checked and the change is published.
func (h *Handlers) Replaced(ctx context.Context, id uuid.UUID) {
	// A task that stands on a step whose key is gone needs attention with the
	// reason step_missing. The scheduler repeats this check on every tick.
	if h.onReplaced != nil {
		if err := h.onReplaced(ctx, id); err != nil {
			h.logger.ErrorContext(ctx, "check the steps of the tasks", "workflow_id", id, "error", err)
		}
	}
	h.bus.Publish(events.Event{Kind: events.KindWorkflow, ID: id})
}

// ExportWorkflow returns the workflow as YAML in the shape of WorkflowWrite.
func (h *Handlers) ExportWorkflow(ctx context.Context, req gen.ExportWorkflowRequestObject) (gen.ExportWorkflowResponseObject, error) {
	w, err := h.read(ctx, sqlcgen.New(h.pool), req.WorkflowId)
	if err != nil {
		return nil, err
	}
	data, err := ExportYAML(w.Name, w.Rules, w.Steps)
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
