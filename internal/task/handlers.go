// SPDX-License-Identifier: Elastic-2.0

package task

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/question"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// Proposals reads the open proposals of the orchestrator, for the inbox. The
// package of the orchestrator builds on this one, so it comes from outside.
type Proposals interface {
	Proposals(ctx context.Context, q *sqlcgen.Queries, ids []uuid.UUID) (map[uuid.UUID]gen.OrchestratorLogEntry, error)
}

// Handlers implements the task operations of the contract.
type Handlers struct {
	svc       *engine.Service
	proposals Proposals
	// wakeTagCheck is nil without a GitHub App.
	wakeTagCheck func()
}

// SetProposals sets where the inbox reads proposals. Without it the inbox lists
// tasks only. Call it before the first request.
func (h *Handlers) SetProposals(p Proposals) { h.proposals = p }

// NewHandlers returns the handlers on the engine service.
func NewHandlers(svc *engine.Service) *Handlers { return &Handlers{svc: svc} }

// actorOf returns the signed-in person of the request.
func actorOf(ctx context.Context) engine.Actor { return engine.Person(userID(ctx)) }

// userID returns the signed-in user of the request.
func userID(ctx context.Context) *uuid.UUID {
	u, ok := auth.UserFrom(ctx)
	if !ok || u.ID == uuid.Nil {
		return nil
	}
	id := u.ID
	return &id
}

// ListTasks returns a page of tasks, newest first. With `q` it returns the
// matches, in the order of the search.
func (h *Handlers) ListTasks(ctx context.Context, req gen.ListTasksRequestObject) (gen.ListTasksResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	s, err := parseSearch(req.Params.Q)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	p := sqlcgen.ListTasksParams{
		ProjectID: req.Params.ProjectId, States: []string{}, StepStatuses: []string{}, PageSize: page.Fetch(size),
		HasCursor: cursor.ID != uuid.Nil, AfterID: cursor.ID,
	}
	if req.Params.State != nil {
		for _, s := range *req.Params.State {
			p.States = append(p.States, string(s))
		}
	}
	if req.Params.StepStatus != nil {
		for _, s := range *req.Params.StepStatus {
			p.StepStatuses = append(p.StepStatuses, string(s))
		}
	}
	if req.Params.StepKey != nil {
		p.StepKey = req.Params.StepKey
	}
	p.Release = req.Params.Release
	if req.Params.Priority != nil {
		pr := string(*req.Params.Priority)
		p.Priority = &pr
	}
	q := sqlcgen.New(h.svc.Pool())
	if s != nil {
		return h.searchTasks(ctx, s, p, cursor, size)
	}
	rows, err := q.ListTasks(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	rows, next := page.Cut(rows, size, func(t sqlcgen.Task) page.Cursor { return page.Cursor{ID: t.ID} })
	return taskList(ctx, q, rows, next)
}

func taskList(ctx context.Context, q *sqlcgen.Queries, rows []sqlcgen.Task, next *string,
) (gen.ListTasks200JSONResponse, error) {
	items := make([]gen.TaskSummary, 0, len(rows))
	for _, r := range rows {
		items = append(items, summary(r))
	}
	if err := attachLinks(ctx, q, refs(items)...); err != nil {
		return gen.ListTasks200JSONResponse{}, err
	}
	return gen.ListTasks200JSONResponse{Items: items, NextCursor: next}, nil
}

// searchTasks returns a page of the matches under the filters of f. The first
// page also says how many matches the filters leave out.
func (h *Handlers) searchTasks(ctx context.Context, s *search, f sqlcgen.ListTasksParams, cursor page.Cursor, size int) (gen.ListTasksResponseObject, error) {
	rank, err := searchRank(cursor)
	if err != nil {
		return nil, err
	}
	q := sqlcgen.New(h.svc.Pool())
	found, err := q.SearchTasks(ctx, sqlcgen.SearchTasksParams{
		ProjectID: f.ProjectID, States: f.States, StepStatuses: f.StepStatuses, StepKey: f.StepKey, Priority: f.Priority,
		Release:   f.Release,
		HasCursor: f.HasCursor, AfterRank: rank, AfterID: f.AfterID, PageSize: f.PageSize,
		Number: s.number, Words: s.words, Longest: s.longest, Rest: s.rest,
	})
	if err != nil {
		return nil, fmt.Errorf("search tasks: %w", err)
	}
	found, next := page.Cut(found, size, func(r sqlcgen.SearchTasksRow) page.Cursor {
		return page.Cursor{ID: r.Task.ID, Name: strconv.Itoa(int(r.MatchRank))}
	})
	rows := make([]sqlcgen.Task, 0, len(found))
	for _, r := range found {
		rows = append(rows, r.Task)
	}
	out, err := taskList(ctx, q, rows, next)
	if err != nil {
		return nil, err
	}
	if cursor.ID != uuid.Nil {
		return out, nil
	}
	hidden := 0
	// Without a filter nothing is hidden, and nothing needs counting.
	if f.ProjectID != nil || len(f.States) > 0 || len(f.StepStatuses) > 0 || f.StepKey != nil || f.Priority != nil || f.Release != nil {
		n, err := q.CountHiddenMatches(ctx, sqlcgen.CountHiddenMatchesParams{
			ProjectID: f.ProjectID, States: f.States, StepStatuses: f.StepStatuses, StepKey: f.StepKey, Priority: f.Priority,
			Release: f.Release,
			Number:  s.number, Longest: s.longest, Rest: s.rest,
		})
		if err != nil {
			return nil, fmt.Errorf("count hidden matches: %w", err)
		}
		hidden = int(n)
	}
	out.HiddenMatches = &hidden
	return out, nil
}

// searchRank reads the group of the last match of a page from its cursor.
func searchRank(c page.Cursor) (int32, error) {
	if c.ID == uuid.Nil {
		return 0, nil
	}
	switch c.Name {
	case "0":
		return 0, nil
	case "1":
		return 1, nil
	case "2":
		return 2, nil
	}
	return 0, problem.Invalid(problem.Field("cursor", gen.InvalidFormat))
}

// CreateTask creates a task of the signed-in person.
func (h *Handlers) CreateTask(ctx context.Context, req gen.CreateTaskRequestObject) (gen.CreateTaskResponseObject, error) {
	var out gen.Task
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		var err error
		actor := actorOf(ctx)
		out, err = CreateAndLoad(ctx, tx, actor, *req.Body)
		if err == nil && actor.UserID != nil && !actor.Orchestrator && req.Body.ParentTaskId == nil && req.Body.Description != nil {
			return engine.CapturePublication(ctx, tx.Queries(), out.Id, *req.Body.Description)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.CreateTask201JSONResponse(out), nil
}

// CreateAndLoad is Create with the task in its full form and the hint about a
// likely duplicate.
func CreateAndLoad(ctx context.Context, tx *engine.Tx, actor engine.Actor, body gen.TaskCreate) (gen.Task, error) {
	row, err := Create(ctx, tx, actor, body)
	if err != nil {
		return gen.Task{}, err
	}
	out, err := load(ctx, tx.Service(), tx.Queries(), row.ID)
	if err != nil {
		return gen.Task{}, err
	}
	// A hint only: the task is created either way.
	out.LikelyDuplicate, err = engine.LikelyDuplicate(ctx, tx.Queries(), row.Title, row.ProjectID, row.ID)
	return out, err
}

// ListSimilarTasks returns the open tasks with a title similar to the one asked.
func (h *Handlers) ListSimilarTasks(ctx context.Context, req gen.ListSimilarTasksRequestObject) (gen.ListSimilarTasksResponseObject, error) {
	q := sqlcgen.New(h.svc.Pool())
	if id := req.Params.ProjectId; id != nil {
		if _, err := q.GetProject(ctx, *id); db.IsNoRows(err) {
			return nil, problem.Invalid(problem.Field("project_id", gen.UnknownProject))
		} else if err != nil {
			return nil, fmt.Errorf("load project: %w", err)
		}
	}
	items, err := engine.SimilarTasks(ctx, q, req.Params.Title, req.Params.ProjectId, req.Params.Closed != nil && *req.Params.Closed)
	if err != nil {
		return nil, err
	}
	return gen.ListSimilarTasks200JSONResponse{Items: items}, nil
}

// checkBranch checks the branch name a person gave: its form, the default
// branch of the project and the other tasks of the project. A person's name gets
// no suffix, so a clash is an error.
func checkBranch(ctx context.Context, q *sqlcgen.Queries, project sqlcgen.Project, taskID uuid.UUID, name string) error {
	if !wire.NamedTaskBranch(name) {
		return problem.Invalid(problem.FieldWithDetail("branch", gen.InvalidFormat, "The branch has the form <type>/<slug>."))
	}
	if name == project.DefaultBranch {
		return problem.Invalid(problem.FieldWithDetail("branch", gen.InvalidFormat, "The branch is the default branch of the project."))
	}
	taken, err := q.TaskBranchTaken(ctx, sqlcgen.TaskBranchTakenParams{ProjectID: project.ID, Branch: name, ExceptID: taskID})
	if err != nil {
		return fmt.Errorf("look up the branch name: %w", err)
	}
	if taken {
		return problem.Conflict("Another task of the project has this branch")
	}
	return nil
}

// Create inserts a task of a person or of the orchestrator in the transaction
// and announces it. It starts at once unless the body asks for another state.
// The project must exist and must not be archived.
func Create(ctx context.Context, tx *engine.Tx, actor engine.Actor, body gen.TaskCreate) (sqlcgen.Task, error) {
	q := tx.Queries()
	// FOR SHARE: the project cannot be archived while the task is created.
	locked, err := q.GetProjectForShareTask(ctx, body.ProjectId)
	if db.IsNoRows(err) {
		return sqlcgen.Task{}, problem.Invalid(problem.Field("project_id", gen.UnknownProject))
	}
	if err != nil {
		return sqlcgen.Task{}, fmt.Errorf("lock project: %w", err)
	}
	project, err := q.GetProject(ctx, locked.ID)
	if err != nil {
		return sqlcgen.Task{}, fmt.Errorf("load project: %w", err)
	}
	if locked.Archived {
		return sqlcgen.Task{}, problem.Invalid(problem.Field("project_id", gen.ArchivedProject))
	}
	workflowID := project.WorkflowID
	if body.WorkflowId != nil {
		// FOR SHARE: the workflow cannot be deleted while the task is created.
		if _, err := q.GetWorkflowForShare(ctx, *body.WorkflowId); db.IsNoRows(err) {
			return sqlcgen.Task{}, problem.Invalid(problem.Field("workflow_id", gen.UnknownWorkflow))
		} else if err != nil {
			return sqlcgen.Task{}, fmt.Errorf("lock the workflow: %w", err)
		}
		workflowID = *body.WorkflowId
	}
	if body.EntryStepKey != nil {
		if err := checkEntryStep(ctx, q, workflowID, *body.EntryStepKey); err != nil {
			return sqlcgen.Task{}, err
		}
	}
	requested := engine.StateNew
	if body.State != nil {
		requested = string(*body.State)
	}
	priority := string(gen.PriorityNormal)
	if body.Priority != nil {
		priority = string(*body.Priority)
	}
	description := ""
	if body.Description != nil {
		description = *body.Description
	}
	// Without a level the query takes the default of the project.
	var askLevel *string
	if body.AskLevel != nil {
		l := string(*body.AskLevel)
		askLevel = &l
	}
	if body.Branch != nil {
		if err := checkBranch(ctx, q, project, uuid.Nil, *body.Branch); err != nil {
			return sqlcgen.Task{}, err
		}
	}
	if body.ParentTaskId != nil {
		if _, err := q.GetTask(ctx, *body.ParentTaskId); db.IsNoRows(err) {
			return sqlcgen.Task{}, problem.Invalid(problem.Field("parent_task_id", gen.UnknownTask))
		} else if err != nil {
			return sqlcgen.Task{}, fmt.Errorf("load the parent task: %w", err)
		}
	}
	state := engine.InitialState(actor.Creator(), requested, nil)
	row, err := q.InsertTask(ctx, sqlcgen.InsertTaskParams{
		ProjectID: body.ProjectId, Title: body.Title, Description: description, Priority: priority,
		State: state, EntryStepKey: body.EntryStepKey,
		CreatedBy: actor.Creator(), CreatedByUserID: actor.UserID, AskLevel: askLevel, Branch: body.Branch,
		TargetRelease: body.TargetRelease, WorkflowID: body.WorkflowId, ParentTaskID: body.ParentTaskId,
		BacklogByOrchestrator: actor.Orchestrator && state == engine.StateBacklog,
	})
	if db.IsUniqueViolation(err, "tasks_project_id_branch_key") {
		return sqlcgen.Task{}, problem.Conflict("Another task of the project has this branch")
	}
	if err != nil {
		return sqlcgen.Task{}, fmt.Errorf("insert task: %w", err)
	}
	if err := tx.RecordStay(ctx, row.ID); err != nil {
		return sqlcgen.Task{}, err
	}
	tx.TaskCreated(row)
	if body.BlockedBy != nil {
		if err := setDependencies(ctx, tx, actor, row, *body.BlockedBy); err != nil {
			return sqlcgen.Task{}, err
		}
	}
	return row, nil
}

// checkEntryStep checks that the entry step names a queue step of the workflow.
func checkEntryStep(ctx context.Context, q *sqlcgen.Queries, workflowID uuid.UUID, key string) error {
	version, err := workflow.Newest(ctx, q, workflowID)
	if err != nil {
		return err
	}
	steps := version.Steps
	i := slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == key })
	switch {
	case i < 0:
		return problem.Invalid(problem.Field("entry_step_key", gen.UnknownStep))
	case steps[i].Type != gen.StepTypeQueue:
		return problem.Invalid(problem.Field("entry_step_key", gen.NotAQueueStep))
	}
	return nil
}

// GetTask returns one task with its pending request.
func (h *Handlers) GetTask(ctx context.Context, req gen.GetTaskRequestObject) (gen.GetTaskResponseObject, error) {
	// One snapshot for all reads: the request ID stands for the text of the task, so an edit
	// in between must not pair the old text with the new ID.
	var out gen.Task
	snapshot := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	err := pgx.BeginTxFunc(ctx, h.svc.Pool(), snapshot, func(tx pgx.Tx) error {
		var err error
		out, err = load(ctx, h.svc, sqlcgen.New(tx), req.TaskId)
		return err
	})
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get task: %w", err)
	}
	return gen.GetTask200JSONResponse(out), nil
}

// UpdateTask changes title, description, priority and dependencies.
func (h *Handlers) UpdateTask(ctx context.Context, req gen.UpdateTaskRequestObject) (gen.UpdateTaskResponseObject, error) {
	var out gen.Task
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		var body gen.TaskUpdate
		if req.Body != nil {
			body = *req.Body
		}
		var err error
		out, err = Update(ctx, tx, actorOf(ctx), req.TaskId, body)
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.UpdateTask200JSONResponse(out), nil
}

// Update changes the fields the body names and returns the task after it.
func Update(ctx context.Context, tx *engine.Tx, actor engine.Actor, id uuid.UUID, b gen.TaskUpdate) (gen.Task, error) {
	q := tx.Queries()
	row, err := q.GetTaskForUpdate(ctx, id)
	if db.IsNoRows(err) {
		return gen.Task{}, problem.ErrNotFound
	}
	if err != nil {
		return gen.Task{}, fmt.Errorf("lock task: %w", err)
	}
	if row.State == engine.StateDone || row.State == engine.StateCanceled {
		return gen.Task{}, problem.InvalidState("A finished task cannot change")
	}
	p := sqlcgen.UpdateTaskFieldsParams{
		ID: row.ID, Title: row.Title, Description: row.Description, Priority: row.Priority, AskLevel: row.AskLevel,
		LimitCostMicros: row.LimitCostMicros, LimitRuns: row.LimitRuns, LimitRunSeconds: row.LimitRunSeconds, LimitTokens: row.LimitTokens,
	}
	if b.Description != nil && *b.Description != row.Description {
		// One approval covers one text. Read under the lock of the task.
		walks, err := q.GetTaskWorkflow(ctx, row.ID)
		if err != nil {
			return gen.Task{}, fmt.Errorf("load the workflow of the task: %w", err)
		}
		if walks.DescriptionLocked {
			return gen.Task{}, problem.InvalidState("Reject the concept first: its description cannot change while it waits for approval")
		}
	}
	if b.Title != nil {
		p.Title = *b.Title
	}
	if b.Description != nil {
		p.Description = *b.Description
	}
	if b.Priority != nil {
		p.Priority = string(*b.Priority)
	}
	if b.AskLevel != nil {
		p.AskLevel = string(*b.AskLevel)
	}
	if b.Branch != nil && *b.Branch != row.Branch {
		if err := rename(ctx, q, row, *b.Branch); err != nil {
			return gen.Task{}, err
		}
	}
	if b.Limits != nil {
		if fields := usagestore.ValidateLimits("limits", *b.Limits); len(fields) > 0 {
			return gen.Task{}, problem.Invalid(fields...)
		}
		l := usagestore.LimitsFromAPI(*b.Limits)
		if len(b.Limits.Tokens) > 0 {
			p.LimitTokens = l.Tokens
		}
		p.LimitCostMicros, p.LimitRuns, p.LimitRunSeconds = l.CostMicros, l.Runs, l.RunSeconds
	}
	if err := q.UpdateTaskFields(ctx, p); err != nil {
		return gen.Task{}, fmt.Errorf("update task: %w", err)
	}
	// An approval counts for the text the person saw: an answer for the old one is a conflict.
	if p.Title != row.Title || p.Description != row.Description {
		if err := q.RenewApprovalRequest(ctx, row.ID); err != nil {
			return gen.Task{}, fmt.Errorf("renew the approval request: %w", err)
		}
	}
	if b.BlockedBy != nil {
		if err := setDependencies(ctx, tx, actor, row, *b.BlockedBy); err != nil {
			return gen.Task{}, err
		}
	}
	tx.TaskChanged(row)
	return load(ctx, tx.Service(), q, row.ID)
}

// rename gives the branch of a task another name.
func rename(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Task, name string) error {
	if row.PushConfirmedRun != nil || row.PushConfirmedCommit != nil || row.PullRequestUrl != nil {
		return problem.Conflict("The branch has a pending push or a pull request and keeps its name")
	}
	if row.BranchPushed {
		return problem.Conflict("The branch is on the remote already and keeps its name")
	}
	if row.CurrentRunID != nil {
		return problem.Conflict("A run uses the branch now. Change the name when the run has ended")
	}
	project, err := q.GetProject(ctx, row.ProjectID)
	if err != nil {
		return fmt.Errorf("load project: %w", err)
	}
	if err := checkBranch(ctx, q, project, row.ID, name); err != nil {
		return err
	}
	if n, err := q.SetTaskBranchIdle(ctx, sqlcgen.SetTaskBranchIdleParams{ID: row.ID, Branch: name}); err != nil {
		if db.IsUniqueViolation(err, "tasks_project_id_branch_key") {
			return problem.Conflict("Another task of the project has this branch")
		}
		return fmt.Errorf("set the branch: %w", err)
	} else if n == 0 {
		return problem.Conflict("The branch is on the remote already or a run uses it")
	}
	return nil
}

// Prepare builds the command of an action for a locked task.
type Prepare func(tx *engine.Tx, row sqlcgen.Task, snap engine.Task, steps []gen.Step) (engine.Command, error)

// Act runs the command a prepare function builds for a locked task and
// returns the task after it.
func Act(ctx context.Context, tx *engine.Tx, actor engine.Actor, id uuid.UUID, prepare Prepare) (gen.Task, error) {
	row, snap, steps, err := tx.Snapshot(ctx, id, true)
	if err != nil {
		return gen.Task{}, err
	}
	cmd, err := prepare(tx, row, snap, steps)
	if err != nil {
		return gen.Task{}, err
	}
	cmd.UserID, cmd.Orchestrator = actor.UserID, actor.Orchestrator
	if _, err := tx.TransitionFrom(ctx, row, snap, steps, cmd); err != nil {
		return gen.Task{}, err
	}
	return load(ctx, tx.Service(), tx.Queries(), id)
}

// act is Act in a transaction of its own, for the signed-in person.
func (h *Handlers) act(ctx context.Context, id uuid.UUID, prepare Prepare) (gen.Task, error) {
	var out gen.Task
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		var err error
		out, err = Act(ctx, tx, actorOf(ctx), id, prepare)
		return err
	})
	return out, err
}

// PrepareCancel ends a task as canceled. The reason is optional.
func PrepareCancel(reason *gen.CancelReason) (Prepare, error) {
	cmd := engine.Command{Kind: engine.CmdCancel}
	if reason != nil {
		if !reason.Valid() {
			return nil, problem.Invalid(problem.Field("reason", gen.InvalidFormat))
		}
		cmd.CancelReason = string(*reason)
	}
	return func(*engine.Tx, sqlcgen.Task, engine.Task, []gen.Step) (engine.Command, error) {
		return cmd, nil
	}, nil
}

// PreparePassOn passes an item of the orchestrator to a person.
func PreparePassOn(ctx context.Context, body *gen.TaskPassOn) (Prepare, error) {
	if body == nil {
		return nil, problem.Invalid(problem.Field("reason", gen.Required))
	}
	var level engine.Level
	if body.Level != nil {
		if !body.Level.Valid() {
			return nil, problem.Invalid(problem.Field("level", gen.InvalidFormat))
		}
		level = engine.Level(*body.Level)
	}
	return func(tx *engine.Tx, _ sqlcgen.Task, snap engine.Task, _ []gen.Step) (engine.Command, error) {
		return engine.Command{Kind: engine.CmdPassOn, Reason: body.Reason, Level: level}, tx.CheckLevel(ctx, snap, engine.CmdPassOn, level)
	}, nil
}

// PrepareSetLevel says how urgent the item of a task is.
func PrepareSetLevel(ctx context.Context, body gen.TaskLevelSet) (Prepare, error) {
	if !body.Level.Valid() {
		return nil, problem.Invalid(problem.Field("level", gen.InvalidFormat))
	}
	level := engine.Level(body.Level)
	return func(tx *engine.Tx, _ sqlcgen.Task, snap engine.Task, _ []gen.Step) (engine.Command, error) {
		return engine.Command{Kind: engine.CmdSetLevel, Level: level}, tx.CheckLevel(ctx, snap, engine.CmdSetLevel, level)
	}, nil
}

// SetTaskLevel is closed to persons: the gate of the orchestrator answers its
// requests before they get here.
func (h *Handlers) SetTaskLevel(context.Context, gen.SetTaskLevelRequestObject) (gen.SetTaskLevelResponseObject, error) {
	return nil, errLevelOfPerson()
}

// errLevelOfPerson refuses a level from a person: only the orchestrator says how
// urgent an item is (decisions/0009).
func errLevelOfPerson() error {
	e := *problem.ErrForbidden
	e.Title = "Only the orchestrator says how urgent an item is"
	return &e
}

// PrepareStartAnyway waives the open dependencies. person names who does it.
func PrepareStartAnyway(person string) Prepare {
	return func(*engine.Tx, sqlcgen.Task, engine.Task, []gen.Step) (engine.Command, error) {
		return engine.Command{Kind: engine.CmdStartAnyway, Person: person}, nil
	}
}

// PrepareRetry runs the current step again.
func PrepareRetry(ctx context.Context) Prepare {
	return func(tx *engine.Tx, row sqlcgen.Task, _ engine.Task, _ []gen.Step) (engine.Command, error) {
		u, _ := auth.UserFrom(ctx)
		return engine.Command{Kind: engine.CmdRetry, Person: u.Login}, tx.CheckRetryLimit(ctx, row)
	}
}

// PrepareMove puts a task on another step.
func PrepareMove(ctx context.Context, body gen.TaskMove) Prepare {
	return func(_ *engine.Tx, row sqlcgen.Task, snap engine.Task, steps []gen.Step) (engine.Command, error) {
		m := engine.Move{CreatedBy: snap.CreatedBy, Questions: snap.QuestionCount, From: row.StepKey, To: body.StepKey}
		// A move in another state is answered by the transition.
		if row.State == engine.StateNeedsAttention && m.PassesPersonOnly(steps) {
			if _, err := auth.SessionUser(ctx); err != nil {
				return engine.Command{}, err
			}
		}
		u, _ := auth.UserFrom(ctx)
		return engine.Command{Kind: engine.CmdMove, StepKey: body.StepKey, Person: u.Login}, nil
	}
}

// PrepareRebind moves a task to another runner, or to one the scheduler chooses.
func PrepareRebind(ctx context.Context, runner *uuid.UUID) Prepare {
	return func(tx *engine.Tx, row sqlcgen.Task, _ engine.Task, _ []gen.Step) (engine.Command, error) {
		if runner != nil {
			if err := checkRunnerAllowed(ctx, tx.Queries(), row.ProjectID, *runner); err != nil {
				return engine.Command{}, err
			}
		}
		return engine.Command{Kind: engine.CmdRebind, RunnerID: runner}, nil
	}
}

// PrepareRespond answers the human step a task waits on.
func PrepareRespond(ctx context.Context, resp gen.HumanResponse) Prepare {
	return func(tx *engine.Tx, row sqlcgen.Task, snap engine.Task, steps []gen.Step) (engine.Command, error) {
		// Before every other check: a token learns nothing but the refusal.
		if row.State == engine.StateActive && slices.ContainsFunc(steps, func(s gen.Step) bool {
			return row.StepKey != nil && s.Key == *row.StepKey && workflow.PersonOnly(s)
		}) {
			if _, err := auth.SessionUser(ctx); err != nil {
				return engine.Command{}, err
			}
		}
		r := &engine.Response{RequestID: resp.RequestId, Outcome: resp.Outcome}
		if resp.Comment != nil {
			r.Comment = *resp.Comment
		}
		if resp.Answers != nil {
			r.Answers = *resp.Answers
		}
		if resp.CancelReason != nil {
			if !resp.CancelReason.Valid() {
				return engine.Command{}, problem.Invalid(problem.Field("cancel_reason", gen.InvalidFormat))
			}
			r.CancelReason = string(*resp.CancelReason)
		}
		// A wrong state or request ID is answered by the transition. The checks
		// below need the matching request.
		if row.State == engine.StateActive && snap.OpenRequestID != nil && *snap.OpenRequestID == resp.RequestId {
			if err := validateResponse(ctx, tx.Queries(), resp.RequestId, r, resp.DecideAllOpen != nil && *resp.DecideAllOpen); err != nil {
				return engine.Command{}, err
			}
		}
		return engine.Command{Kind: engine.CmdRespond, Response: r}, nil
	}
}

func simple(kind engine.CommandKind) Prepare {
	return func(*engine.Tx, sqlcgen.Task, engine.Task, []gen.Step) (engine.Command, error) {
		return engine.Command{Kind: kind}, nil
	}
}

// PrepareDefer moves a task to the backlog.
func PrepareDefer() Prepare { return simple(engine.CmdDefer) }

// PrepareActivate takes a task out of the backlog.
func PrepareActivate() Prepare { return simple(engine.CmdActivate) }

// DeferTask moves a task to the backlog.
func (h *Handlers) DeferTask(ctx context.Context, req gen.DeferTaskRequestObject) (gen.DeferTaskResponseObject, error) {
	t, err := h.act(ctx, req.TaskId, PrepareDefer())
	if err != nil {
		return nil, err
	}
	return gen.DeferTask200JSONResponse(t), nil
}

// ActivateTask takes a task out of the backlog.
func (h *Handlers) ActivateTask(ctx context.Context, req gen.ActivateTaskRequestObject) (gen.ActivateTaskResponseObject, error) {
	t, err := h.act(ctx, req.TaskId, PrepareActivate())
	if err != nil {
		return nil, err
	}
	return gen.ActivateTask200JSONResponse(t), nil
}

// PassOnTask leaves the current wait open for a person.
func (h *Handlers) PassOnTask(ctx context.Context, req gen.PassOnTaskRequestObject) (gen.PassOnTaskResponseObject, error) {
	if req.Body != nil && req.Body.Level != nil {
		return nil, errLevelOfPerson()
	}
	prepare, err := PreparePassOn(ctx, req.Body)
	if err != nil {
		return nil, err
	}
	t, err := h.act(ctx, req.TaskId, prepare)
	if err != nil {
		return nil, err
	}
	return gen.PassOnTask200JSONResponse(t), nil
}

// StartTaskAnyway waives the open dependencies of a task.
func (h *Handlers) StartTaskAnyway(ctx context.Context, req gen.StartTaskAnywayRequestObject) (gen.StartTaskAnywayResponseObject, error) {
	u, _ := auth.UserFrom(ctx)
	t, err := h.act(ctx, req.TaskId, PrepareStartAnyway(u.Login))
	if err != nil {
		return nil, err
	}
	return gen.StartTaskAnyway200JSONResponse(t), nil
}

// RetryTask runs the current step again.
func (h *Handlers) RetryTask(ctx context.Context, req gen.RetryTaskRequestObject) (gen.RetryTaskResponseObject, error) {
	t, err := h.act(ctx, req.TaskId, PrepareRetry(ctx))
	if err != nil {
		return nil, err
	}
	return gen.RetryTask200JSONResponse(t), nil
}

// ReopenTask starts a canceled task again.
func (h *Handlers) ReopenTask(ctx context.Context, req gen.ReopenTaskRequestObject) (gen.ReopenTaskResponseObject, error) {
	u, _ := auth.UserFrom(ctx)
	var out gen.Task
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		if err := tx.Reopen(ctx, req.TaskId, u.Login, userID(ctx)); err != nil {
			return err
		}
		var err error
		out, err = load(ctx, tx.Service(), tx.Queries(), req.TaskId)
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.ReopenTask200JSONResponse(out), nil
}

// CancelTask ends a task as canceled.
func (h *Handlers) CancelTask(ctx context.Context, req gen.CancelTaskRequestObject) (gen.CancelTaskResponseObject, error) {
	var reason *gen.CancelReason
	if req.Body != nil {
		reason = req.Body.Reason
	}
	prepare, err := PrepareCancel(reason)
	if err != nil {
		return nil, err
	}
	t, err := h.act(ctx, req.TaskId, prepare)
	if err != nil {
		return nil, err
	}
	return gen.CancelTask200JSONResponse(t), nil
}

// AcknowledgeTask marks a finished task as seen in the inbox.
func (h *Handlers) AcknowledgeTask(ctx context.Context, req gen.AcknowledgeTaskRequestObject) (gen.AcknowledgeTaskResponseObject, error) {
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		row, err := q.GetTask(ctx, req.TaskId)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("get task: %w", err)
		}
		if row.State != engine.StateDone {
			return problem.InvalidState("The task is not done")
		}
		if _, err := q.AcknowledgeDoneTask(ctx, row.ID); err != nil {
			return fmt.Errorf("acknowledge task: %w", err)
		}
		pid, tid := row.ProjectID, row.ID
		tx.Publish(events.Event{Kind: events.KindInbox, ID: tid, TaskID: &tid, ProjectID: &pid})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.AcknowledgeTask204Response{}, nil
}

// MoveTask puts a task on another step.
func (h *Handlers) MoveTask(ctx context.Context, req gen.MoveTaskRequestObject) (gen.MoveTaskResponseObject, error) {
	t, err := h.act(ctx, req.TaskId, PrepareMove(ctx, *req.Body))
	if err != nil {
		return nil, err
	}
	return gen.MoveTask200JSONResponse(t), nil
}

// RebindTask moves a task to another runner.
func (h *Handlers) RebindTask(ctx context.Context, req gen.RebindTaskRequestObject) (gen.RebindTaskResponseObject, error) {
	var runner *uuid.UUID
	if req.Body != nil {
		runner = req.Body.RunnerId
	}
	t, err := h.act(ctx, req.TaskId, PrepareRebind(ctx, runner))
	if err != nil {
		return nil, err
	}
	return gen.RebindTask200JSONResponse(t), nil
}

// checkRunnerAllowed checks that the runner exists and may work on the project.
func checkRunnerAllowed(ctx context.Context, q *sqlcgen.Queries, project, runner uuid.UUID) error {
	existing, err := q.ExistingRunnerIDs(ctx, []uuid.UUID{runner})
	if err != nil {
		return fmt.Errorf("look up runner: %w", err)
	}
	if len(existing) == 0 {
		return problem.Invalid(problem.Field("runner_id", gen.UnknownRunner))
	}
	allowed, err := q.ListProjectRunners(ctx, []uuid.UUID{project})
	if err != nil {
		return fmt.Errorf("list project runners: %w", err)
	}
	if len(allowed) > 0 && !slices.ContainsFunc(allowed, func(r sqlcgen.ListProjectRunnersRow) bool { return r.RunnerID == runner }) {
		return problem.Invalid(problem.Field("runner_id", gen.UnknownRunner))
	}
	return nil
}

// RespondToTask answers the human step a task waits on.
func (h *Handlers) RespondToTask(ctx context.Context, req gen.RespondToTaskRequestObject) (gen.RespondToTaskResponseObject, error) {
	t, err := h.act(ctx, req.TaskId, PrepareRespond(ctx, *req.Body))
	if err != nil {
		return nil, err
	}
	return gen.RespondToTask200JSONResponse(t), nil
}

// validateResponse checks the outcome, the comment of a reject and the answers.
func validateResponse(ctx context.Context, q *sqlcgen.Queries, requestID uuid.UUID, r *engine.Response, decideAll bool) error {
	open, err := q.GetOpenRequestByID(ctx, requestID)
	if err != nil {
		return fmt.Errorf("load request: %w", err)
	}
	var fields []gen.FieldError
	if !slices.Contains(open.Outcomes, r.Outcome) {
		fields = append(fields, problem.Field("outcome", gen.InvalidFormat))
	}
	if r.Outcome == "reject" && r.Comment == "" {
		fields = append(fields, problem.Field("comment", gen.Required))
	}
	if open.Kind == string(gen.Answers) {
		rows, err := q.ListRequestQuestions(ctx, requestID)
		if err != nil {
			return fmt.Errorf("load questions: %w", err)
		}
		stored := make([]question.Stored, 0, len(rows))
		for _, row := range rows {
			stored = append(stored, question.Stored{ID: row.QuestionID, Kind: row.Kind, Options: row.Options})
		}
		answers, fs, err := question.ValidateAnswers(stored, r.Answers, decideAll)
		if err != nil {
			return err
		}
		r.Answers = answers
		fields = append(fields, fs...)
	}
	if len(fields) > 0 {
		return problem.Invalid(fields...)
	}
	return nil
}
