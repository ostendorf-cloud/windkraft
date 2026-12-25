// SPDX-License-Identifier: Elastic-2.0

// Package project serves the projects: one repository and one workflow each.
package project

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

const defaultBranch = "main"

// Handlers implements the project operations of the contract.
type Handlers struct {
	pool *pgxpool.Pool
	// onSwitched runs after a project changed its workflow. The task domain
	// moves tasks on a missing step to needs attention. It may be nil.
	onSwitched func(ctx context.Context, projectID uuid.UUID) error
	logger     *slog.Logger
	bus        events.Bus
	// lift and branchChanged are the engine. Both may be nil.
	lift          func(ctx context.Context, projectID, userID uuid.UUID) error
	branchChanged func(projectID uuid.UUID)
}

// SetDefaultBranch sets the functions of the engine: lift lifts a merge hold,
// changed looks at the default branch of a project again.
func (h *Handlers) SetDefaultBranch(lift func(ctx context.Context, projectID, userID uuid.UUID) error, changed func(uuid.UUID)) {
	h.lift, h.branchChanged = lift, changed
}

// NewHandlers returns the handlers on a pool.
func NewHandlers(pool *pgxpool.Pool, logger *slog.Logger, bus events.Bus, onSwitched func(context.Context, uuid.UUID) error) *Handlers {
	if bus == nil {
		bus = events.Discard{}
	}
	return &Handlers{pool: pool, logger: logger, bus: bus, onSwitched: onSwitched}
}

// pushRuleOf reads the stored rule for an answer of the API. A rule that cannot
// be read shows as no rule. No run starts for it: the scheduler fails to read
// it too.
func pushRuleOf(raw []byte) gen.PushRule {
	var rule gen.PushRule
	if err := json.Unmarshal(raw, &rule); err != nil {
		rule = gen.PushRule{}
	}
	if rule.BlockedPaths == nil {
		rule.BlockedPaths = []string{}
	}
	return rule
}

// checkPushRule validates the rule of a request and returns the rule to store.
// A part the request leaves out is off.
func checkPushRule(w *gen.PushRuleWrite) (gen.PushRule, error) {
	rule := gen.PushRule{BlockedPaths: []string{}}
	if w == nil {
		return rule, nil
	}
	if w.RequireSignoff != nil {
		rule.RequireSignoff = *w.RequireSignoff
	}
	if w.RequireSignature != nil {
		rule.RequireSignature = *w.RequireSignature
	}
	if w.BlockedPaths != nil {
		rule.BlockedPaths = slices.Clone(*w.BlockedPaths)
	}
	const field = "push_rule.blocked_paths"
	if len(rule.BlockedPaths) > wire.MaxBlockedPaths {
		return rule, problem.Invalid(problem.Field(field, gen.TooLong))
	}
	for _, pattern := range rule.BlockedPaths {
		switch {
		case strings.TrimSpace(pattern) == "":
			return rule, problem.Invalid(problem.Field(field, gen.TooShort))
		case len(pattern) > wire.MaxBlockedPathLength:
			return rule, problem.Invalid(problem.Field(field, gen.TooLong))
		case strings.ContainsAny(pattern, "\r\n"), !wire.ValidBlockedPattern(pattern):
			return rule, problem.Invalid(problem.Field(field, gen.InvalidFormat))
		}
	}
	return rule, nil
}

func toAPI(p sqlcgen.Project, runnerIDs []uuid.UUID) gen.Project {
	if runnerIDs == nil {
		runnerIDs = []uuid.UUID{}
	}
	return gen.Project{
		Id: p.ID, Name: p.Name, RepositoryUrl: p.RepositoryUrl, DefaultBranch: p.DefaultBranch,
		WorkflowId: p.WorkflowID, RunnerIds: runnerIDs, Archived: p.Archived, Private: p.Private, DefaultAskLevel: gen.AskLevel(p.DefaultAskLevel),
		PriorityGroupId: p.PriorityGroupID, PushRule: pushRuleOf(p.PushRule), CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

// runnerIDs loads the allowed runners of projects, grouped by project.
func runnerIDs(ctx context.Context, q *sqlcgen.Queries, ids []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error) {
	rows, err := q.ListProjectRunners(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list project runners: %w", err)
	}
	out := make(map[uuid.UUID][]uuid.UUID)
	for _, r := range rows {
		out[r.ProjectID] = append(out[r.ProjectID], r.RunnerID)
	}
	return out, nil
}

// checkRunners validates a list of runner IDs: no repeats, all of them exist.
func checkRunners(ctx context.Context, q *sqlcgen.Queries, ids []uuid.UUID) error {
	var fields []gen.FieldError
	seen := map[uuid.UUID]bool{}
	for i, id := range ids {
		if seen[id] {
			fields = append(fields, problem.Field(fmt.Sprintf("runner_ids[%d]", i), gen.NotUnique))
		}
		seen[id] = true
	}
	// Held, so no runner of the list is deleted before the list is written.
	existing, err := q.ShareRunnerIDs(ctx, ids)
	if err != nil {
		return fmt.Errorf("look up runners: %w", err)
	}
	for i, id := range ids {
		if !slices.Contains(existing, id) {
			fields = append(fields, problem.Field(fmt.Sprintf("runner_ids[%d]", i), gen.UnknownRunner))
		}
	}
	if len(fields) > 0 {
		return problem.Invalid(fields...)
	}
	return nil
}

func writeRunners(ctx context.Context, q *sqlcgen.Queries, project uuid.UUID, ids []uuid.UUID) error {
	if err := q.DeleteProjectRunners(ctx, project); err != nil {
		return fmt.Errorf("delete project runners: %w", err)
	}
	if err := q.InsertProjectRunners(ctx, sqlcgen.InsertProjectRunnersParams{ProjectID: project, RunnerIds: ids}); err != nil {
		return fmt.Errorf("insert project runners: %w", err)
	}
	return nil
}

// checkWorkflow returns a validation error when the workflow does not exist
// and an error when its document does not load.
func checkWorkflow(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) error {
	// FOR SHARE: the workflow cannot go away while the project switches to it.
	_, err := q.GetWorkflowForShare(ctx, id)
	if db.IsNoRows(err) {
		return problem.Invalid(problem.Field("workflow_id", gen.UnknownWorkflow))
	}
	if err != nil {
		return fmt.Errorf("get workflow: %w", err)
	}
	if _, err := workflow.Newest(ctx, q, id); err != nil {
		return err
	}
	return nil
}

// ListProjects returns a page of projects ordered by name.
func (h *Handlers) ListProjects(ctx context.Context, req gen.ListProjectsRequestObject) (gen.ListProjectsResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	name, id := cursor.After()
	q := sqlcgen.New(h.pool)
	rows, err := q.ListProjects(ctx, sqlcgen.ListProjectsParams{
		AfterName: name, AfterID: id, IncludeArchived: req.Params.Archived != nil && *req.Params.Archived,
		PageSize: page.Fetch(size),
	})
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	rows, next := page.Cut(rows, size, func(p sqlcgen.Project) page.Cursor { return page.Cursor{Name: p.Name, ID: p.ID} })
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	runners, err := runnerIDs(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	items := make([]gen.Project, 0, len(rows))
	for _, r := range rows {
		items = append(items, toAPI(r, runners[r.ID]))
	}
	if err := fillDefaultBranch(ctx, q, items); err != nil {
		return nil, err
	}
	return gen.ListProjects200JSONResponse{Items: items, NextCursor: next}, nil
}

// CreateProject creates a project.
func (h *Handlers) CreateProject(ctx context.Context, req gen.CreateProjectRequestObject) (gen.CreateProjectResponseObject, error) {
	body := req.Body
	branch := defaultBranch
	if body.DefaultBranch != nil {
		branch = *body.DefaultBranch
	}
	askLevel := string(gen.Everything)
	if body.DefaultAskLevel != nil {
		askLevel = string(*body.DefaultAskLevel)
	}
	var ids []uuid.UUID
	if body.RunnerIds != nil {
		ids = *body.RunnerIds
	}
	rule, err := checkPushRule(body.PushRule)
	if err != nil {
		return nil, err
	}
	rawRule, err := json.Marshal(rule)
	if err != nil {
		return nil, fmt.Errorf("encode push rule: %w", err)
	}
	var out gen.Project
	err = db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		if err := checkWorkflow(ctx, q, body.WorkflowId); err != nil {
			return err
		}
		if err := checkRunners(ctx, q, ids); err != nil {
			return err
		}
		row, err := q.CreateProject(ctx, sqlcgen.CreateProjectParams{
			Name: body.Name, RepositoryUrl: body.RepositoryUrl, DefaultBranch: branch, WorkflowID: body.WorkflowId, DefaultAskLevel: askLevel,
			Private:  body.Private != nil && *body.Private,
			PushRule: rawRule,
		})
		if err != nil {
			return fmt.Errorf("create project: %w", err)
		}
		if err := writeRunners(ctx, q, row.ID, ids); err != nil {
			return err
		}
		out = toAPI(row, ids)
		return nil
	})
	if err != nil {
		return nil, err
	}
	h.bus.Publish(events.Event{Kind: events.KindProject, ID: out.Id, ProjectID: &out.Id})
	return gen.CreateProject201JSONResponse(out), nil
}

// GetProject returns one project.
func (h *Handlers) GetProject(ctx context.Context, req gen.GetProjectRequestObject) (gen.GetProjectResponseObject, error) {
	q := sqlcgen.New(h.pool)
	row, err := q.GetProject(ctx, req.ProjectId)
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get project: %w", err)
	}
	runners, err := runnerIDs(ctx, q, []uuid.UUID{row.ID})
	if err != nil {
		return nil, err
	}
	out := []gen.Project{toAPI(row, runners[row.ID])}
	if err := fillDefaultBranch(ctx, q, out); err != nil {
		return nil, err
	}
	return gen.GetProject200JSONResponse(out[0]), nil
}

// UpdateProject changes the given fields. Archiving and a new repository need
// that no task is open, a new workflow applies to every task.
func (h *Handlers) UpdateProject(ctx context.Context, req gen.UpdateProjectRequestObject) (gen.UpdateProjectResponseObject, error) {
	var change Change
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		var err error
		change, err = h.UpdateIn(ctx, q, req.ProjectId, *req.Body)
		return err
	})
	if err != nil {
		return nil, err
	}
	h.Updated(ctx, change)
	return gen.UpdateProject200JSONResponse(change.Project), nil
}

// Change is a project after an update, with what has to follow the commit.
type Change struct {
	Project         gen.Project
	switched, moved bool
}

// UpdateIn changes the given fields inside the transaction of q. The caller
// runs Updated after the commit.
func (h *Handlers) UpdateIn(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, body gen.ProjectUpdate) (Change, error) {
	var change Change
	var rawRule []byte
	if body.PushRule != nil {
		rule, err := checkPushRule(body.PushRule)
		if err != nil {
			return change, err
		}
		if rawRule, err = json.Marshal(rule); err != nil {
			return change, fmt.Errorf("encode push rule: %w", err)
		}
	}
	err := func() error {
		current, err := q.GetProjectForUpdate(ctx, id)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock project: %w", err)
		}
		params := sqlcgen.UpdateProjectParams{
			ID: current.ID, Name: current.Name, RepositoryUrl: current.RepositoryUrl,
			DefaultBranch: current.DefaultBranch, WorkflowID: current.WorkflowID, Archived: current.Archived,
			DefaultAskLevel: current.DefaultAskLevel, Private: current.Private, PushRule: current.PushRule,
		}
		if body.Private != nil {
			params.Private = *body.Private
		}
		if rawRule != nil {
			params.PushRule = rawRule
		}
		if body.DefaultAskLevel != nil {
			params.DefaultAskLevel = string(*body.DefaultAskLevel)
		}
		if body.Name != nil {
			params.Name = *body.Name
		}
		if body.DefaultBranch != nil {
			params.DefaultBranch = *body.DefaultBranch
		}
		if body.Archived != nil {
			params.Archived = *body.Archived
		}
		if body.RepositoryUrl != nil {
			params.RepositoryUrl = *body.RepositoryUrl
		}

		open, err := q.CountOpenTasksOfProject(ctx, current.ID)
		if err != nil {
			return fmt.Errorf("count open tasks: %w", err)
		}
		if params.RepositoryUrl != current.RepositoryUrl && open > 0 {
			return problem.InvalidState("The repository cannot change while a task of the project is open")
		}
		if params.Archived && !current.Archived {
			if open > 0 {
				return problem.InvalidState("The project cannot be archived while a task of it is open")
			}
			// FOR SHARE: the settings cannot name the project while it is archived.
			settings, err := q.GetSettingsForShare(ctx)
			if err != nil {
				return fmt.Errorf("read settings: %w", err)
			}
			if namesProject(settings, current.ID) {
				return problem.InvalidState("The project cannot be archived while the settings name it")
			}
		}

		if body.WorkflowId != nil && *body.WorkflowId != current.WorkflowID {
			if err := checkWorkflow(ctx, q, *body.WorkflowId); err != nil {
				return err
			}
			params.WorkflowID = *body.WorkflowId
			change.switched = true
		}
		if body.RunnerIds != nil {
			if err := checkRunners(ctx, q, *body.RunnerIds); err != nil {
				return err
			}
		}

		row, err := q.UpdateProject(ctx, params)
		if err != nil {
			return fmt.Errorf("update project: %w", err)
		}
		if body.RunnerIds != nil {
			if err := writeRunners(ctx, q, row.ID, *body.RunnerIds); err != nil {
				return err
			}
		}
		runners, err := runnerIDs(ctx, q, []uuid.UUID{row.ID})
		if err != nil {
			return err
		}
		// What was seen of another branch, or of an archived project, holds nothing.
		change.moved = row.RepositoryUrl != current.RepositoryUrl || row.DefaultBranch != current.DefaultBranch || row.Archived != current.Archived
		if change.moved {
			if _, err := q.DeleteDefaultBranchCheck(ctx, row.ID); err != nil {
				return fmt.Errorf("forget the default branch: %w", err)
			}
		}
		// Merge commits and tags of another repository say nothing about this one.
		if row.RepositoryUrl != current.RepositoryUrl {
			if err := q.DeleteTaskTagChecks(ctx, row.ID); err != nil {
				return fmt.Errorf("forget the tag checks of the tasks: %w", err)
			}
			if err := q.ResetTagChecks(ctx, row.ID); err != nil {
				return fmt.Errorf("forget the tag checks of the releases: %w", err)
			}
		}
		updated := []gen.Project{toAPI(row, runners[row.ID])}
		if err := fillDefaultBranch(ctx, q, updated); err != nil {
			return err
		}
		change.Project = updated[0]
		return nil
	}()
	return change, err
}

// Updated does what follows a committed update: it checks the tasks after a
// switch of the workflow, looks at the default branch again and publishes.
func (h *Handlers) Updated(ctx context.Context, c Change) {
	id := c.Project.Id
	if c.switched && h.onSwitched != nil {
		if err := h.onSwitched(ctx, id); err != nil {
			h.logger.ErrorContext(ctx, "check the steps of the tasks", "project_id", id, "error", err)
		}
	}
	if c.moved && h.branchChanged != nil {
		h.branchChanged(id)
	}
	h.GroupChanged(id)
}

// namesProject reports whether the settings name the project: for suggestions
// or for the decision records that bind every project.
func namesProject(s sqlcgen.Setting, id uuid.UUID) bool {
	for _, p := range []*uuid.UUID{s.SuggestionProjectTool, s.SuggestionProjectPrompt, s.SuggestionProjectSkill, s.DecisionsProjectID} {
		if p != nil && *p == id {
			return true
		}
	}
	return false
}
