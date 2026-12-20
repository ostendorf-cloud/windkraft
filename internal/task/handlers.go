// SPDX-License-Identifier: Elastic-2.0

package task

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// Handlers implements the task operations of the contract.
type Handlers struct {
	svc *engine.Service
}

// NewHandlers returns the handlers on the engine service.
func NewHandlers(svc *engine.Service) *Handlers { return &Handlers{svc: svc} }

// userID returns the signed-in user of the request.
func userID(ctx context.Context) *uuid.UUID {
	u, ok := auth.UserFrom(ctx)
	if !ok || u.ID == uuid.Nil {
		return nil
	}
	id := u.ID
	return &id
}

// ListTasks returns a page of tasks, newest first.
func (h *Handlers) ListTasks(ctx context.Context, req gen.ListTasksRequestObject) (gen.ListTasksResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	p := sqlcgen.ListTasksParams{
		ProjectID: req.Params.ProjectId, States: []string{}, PageSize: page.Fetch(size),
		HasCursor: cursor.ID != uuid.Nil, AfterID: cursor.ID,
	}
	if req.Params.State != nil {
		for _, s := range *req.Params.State {
			p.States = append(p.States, string(s))
		}
	}
	if req.Params.StepKey != nil {
		p.StepKey = req.Params.StepKey
	}
	if req.Params.Priority != nil {
		pr := string(*req.Params.Priority)
		p.Priority = &pr
	}
	rows, err := sqlcgen.New(h.svc.Pool()).ListTasks(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	rows, next := page.Cut(rows, size, func(t sqlcgen.Task) page.Cursor { return page.Cursor{ID: t.ID} })
	items := make([]gen.TaskSummary, 0, len(rows))
	for _, r := range rows {
		items = append(items, summary(r))
	}
	return gen.ListTasks200JSONResponse{Items: items, NextCursor: next}, nil
}

// CreateTask creates a task of the signed-in person.
func (h *Handlers) CreateTask(ctx context.Context, req gen.CreateTaskRequestObject) (gen.CreateTaskResponseObject, error) {
	body := req.Body
	var out gen.Task
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		// FOR SHARE: the project cannot be archived while the task is created.
		locked, err := q.GetProjectForShareTask(ctx, body.ProjectId)
		if db.IsNoRows(err) {
			return problem.Invalid(problem.Field("project_id", gen.UnknownProject))
		}
		if err != nil {
			return fmt.Errorf("lock project: %w", err)
		}
		project, err := q.GetProject(ctx, locked.ID)
		if err != nil {
			return fmt.Errorf("load project: %w", err)
		}
		if locked.Archived {
			return problem.Invalid(problem.Field("project_id", gen.ArchivedProject))
		}
		if body.EntryStepKey != nil {
			if err := checkEntryStep(ctx, q, project, *body.EntryStepKey); err != nil {
				return err
			}
		}
		requested := engine.StateNew
		if body.State != nil {
			requested = string(*body.State)
		}
		priority := string(gen.Normal)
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
		row, err := q.InsertTask(ctx, sqlcgen.InsertTaskParams{
			ProjectID: body.ProjectId, Title: body.Title, Description: description, Priority: priority,
			State: engine.InitialState(engine.CreatorUser, requested, nil), EntryStepKey: body.EntryStepKey,
			CreatedBy: engine.CreatorUser, CreatedByUserID: userID(ctx), AskLevel: askLevel,
		})
		if err != nil {
			return fmt.Errorf("insert task: %w", err)
		}
		tx.TaskCreated(row)
		out, err = load(ctx, q, row.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.CreateTask201JSONResponse(out), nil
}

// checkEntryStep checks that the entry step names a queue step of the workflow.
func checkEntryStep(ctx context.Context, q *sqlcgen.Queries, project sqlcgen.Project, key string) error {
	wf, err := q.GetWorkflow(ctx, project.WorkflowID)
	if err != nil {
		return fmt.Errorf("load workflow: %w", err)
	}
	steps, err := workflow.Load(wf.Document)
	if err != nil {
		return fmt.Errorf("load workflow: %w", err)
	}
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
	out, err := load(ctx, sqlcgen.New(h.svc.Pool()), req.TaskId)
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get task: %w", err)
	}
	return gen.GetTask200JSONResponse(out), nil
}

// UpdateTask changes title, description or priority.
func (h *Handlers) UpdateTask(ctx context.Context, req gen.UpdateTaskRequestObject) (gen.UpdateTaskResponseObject, error) {
	var out gen.Task
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		row, err := q.GetTaskForUpdate(ctx, req.TaskId)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock task: %w", err)
		}
		if row.State == engine.StateDone || row.State == engine.StateCanceled {
			return problem.InvalidState("A finished task cannot change")
		}
		p := sqlcgen.UpdateTaskFieldsParams{ID: row.ID, Title: row.Title, Description: row.Description, Priority: row.Priority, AskLevel: row.AskLevel}
		if b := req.Body; b != nil {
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
		}
		if err := q.UpdateTaskFields(ctx, p); err != nil {
			return fmt.Errorf("update task: %w", err)
		}
		tx.TaskChanged(row)
		out, err = load(ctx, q, row.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.UpdateTask200JSONResponse(out), nil
}

// act runs the command a prepare function builds for a locked task and
// returns the task after it.
func (h *Handlers) act(ctx context.Context, id uuid.UUID, prepare func(tx *engine.Tx, row sqlcgen.Task, snap engine.Task, steps []gen.Step) (engine.Command, error)) (gen.Task, error) {
	var out gen.Task
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		row, snap, steps, err := tx.Snapshot(ctx, id, true)
		if err != nil {
			return err
		}
		cmd, err := prepare(tx, row, snap, steps)
		if err != nil {
			return err
		}
		cmd.UserID = userID(ctx)
		if _, err := tx.TransitionFrom(ctx, row, snap, steps, cmd); err != nil {
			return err
		}
		out, err = load(ctx, tx.Queries(), id)
		return err
	})
	return out, err
}

func simple(kind engine.CommandKind) func(*engine.Tx, sqlcgen.Task, engine.Task, []gen.Step) (engine.Command, error) {
	return func(*engine.Tx, sqlcgen.Task, engine.Task, []gen.Step) (engine.Command, error) {
		return engine.Command{Kind: kind}, nil
	}
}

// DeferTask moves a task to the backlog.
func (h *Handlers) DeferTask(ctx context.Context, req gen.DeferTaskRequestObject) (gen.DeferTaskResponseObject, error) {
	t, err := h.act(ctx, req.TaskId, simple(engine.CmdDefer))
	if err != nil {
		return nil, err
	}
	return gen.DeferTask200JSONResponse(t), nil
}

// ActivateTask takes a task out of the backlog.
func (h *Handlers) ActivateTask(ctx context.Context, req gen.ActivateTaskRequestObject) (gen.ActivateTaskResponseObject, error) {
	t, err := h.act(ctx, req.TaskId, simple(engine.CmdActivate))
	if err != nil {
		return nil, err
	}
	return gen.ActivateTask200JSONResponse(t), nil
}

// RetryTask runs the current step again.
func (h *Handlers) RetryTask(ctx context.Context, req gen.RetryTaskRequestObject) (gen.RetryTaskResponseObject, error) {
	t, err := h.act(ctx, req.TaskId, simple(engine.CmdRetry))
	if err != nil {
		return nil, err
	}
	return gen.RetryTask200JSONResponse(t), nil
}

// CancelTask ends a task as canceled.
func (h *Handlers) CancelTask(ctx context.Context, req gen.CancelTaskRequestObject) (gen.CancelTaskResponseObject, error) {
	t, err := h.act(ctx, req.TaskId, simple(engine.CmdCancel))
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
	t, err := h.act(ctx, req.TaskId, func(*engine.Tx, sqlcgen.Task, engine.Task, []gen.Step) (engine.Command, error) {
		return engine.Command{Kind: engine.CmdMove, StepKey: req.Body.StepKey}, nil
	})
	if err != nil {
		return nil, err
	}
	return gen.MoveTask200JSONResponse(t), nil
}

// RebindTask moves a task to another runner.
func (h *Handlers) RebindTask(ctx context.Context, req gen.RebindTaskRequestObject) (gen.RebindTaskResponseObject, error) {
	t, err := h.act(ctx, req.TaskId, func(tx *engine.Tx, row sqlcgen.Task, _ engine.Task, _ []gen.Step) (engine.Command, error) {
		var runner *uuid.UUID
		if req.Body != nil {
			runner = req.Body.RunnerId
		}
		if runner != nil {
			if err := checkRunnerAllowed(ctx, tx.Queries(), row.ProjectID, *runner); err != nil {
				return engine.Command{}, err
			}
		}
		return engine.Command{Kind: engine.CmdRebind, RunnerID: runner}, nil
	})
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
	t, err := h.act(ctx, req.TaskId, func(tx *engine.Tx, row sqlcgen.Task, snap engine.Task, _ []gen.Step) (engine.Command, error) {
		resp := req.Body
		r := &engine.Response{RequestID: resp.RequestId, Outcome: resp.Outcome}
		if resp.Comment != nil {
			r.Comment = *resp.Comment
		}
		if resp.Answers != nil {
			r.Answers = *resp.Answers
		}
		// A wrong state or request ID is answered by the transition. The checks
		// below need the matching request.
		if row.State == engine.StateActive && snap.OpenRequestID != nil && *snap.OpenRequestID == resp.RequestId {
			if err := validateResponse(ctx, tx.Queries(), resp.RequestId, r, resp.DecideAllOpen != nil && *resp.DecideAllOpen); err != nil {
				return engine.Command{}, err
			}
		}
		return engine.Command{Kind: engine.CmdRespond, Response: r}, nil
	})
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
		questions, err := q.ListRequestQuestions(ctx, requestID)
		if err != nil {
			return fmt.Errorf("load questions: %w", err)
		}
		known := map[string]sqlcgen.ListRequestQuestionsRow{}
		for _, qu := range questions {
			known[qu.QuestionID] = qu
		}
		if decideAll {
			// Each question without an answer is left to the agent. This comes
			// before the check that every question has an answer.
			given := map[string]bool{}
			for _, a := range r.Answers {
				given[a.QuestionId] = true
			}
			yes := true
			for _, qu := range questions {
				if !given[qu.QuestionID] {
					r.Answers = append(r.Answers, gen.Answer{QuestionId: qu.QuestionID, DecideYourself: &yes})
				}
			}
		}
		answered := map[string]bool{}
		for i, a := range r.Answers {
			qu, ok := known[a.QuestionId]
			switch {
			case !ok:
				fields = append(fields, problem.Field(fmt.Sprintf("answers[%d].question_id", i), gen.InvalidFormat))
			case answered[a.QuestionId]:
				fields = append(fields, problem.Field(fmt.Sprintf("answers[%d].question_id", i), gen.NotUnique))
			default:
				fs, err := validateAnswer(i, qu, a)
				if err != nil {
					return err
				}
				fields = append(fields, fs...)
			}
			answered[a.QuestionId] = true
		}
		for _, qu := range questions {
			if !answered[qu.QuestionID] {
				fields = append(fields, problem.Field("answers", gen.Required))
				break
			}
		}
	}
	if len(fields) > 0 {
		return problem.Invalid(fields...)
	}
	return nil
}

// validateAnswer checks one answer against the kind and the options of its
// question. It reports the fields at the index of the answer.
func validateAnswer(i int, qu sqlcgen.ListRequestQuestionsRow, a gen.Answer) ([]gen.FieldError, error) {
	answer, selected := "", []string{}
	if a.Answer != nil {
		answer = *a.Answer
	}
	if a.Selected != nil {
		selected = *a.Selected
	}
	answerField := fmt.Sprintf("answers[%d].answer", i)
	selectedField := fmt.Sprintf("answers[%d].selected", i)
	if a.DecideYourself != nil && *a.DecideYourself {
		// The person leaves the decision to the agent: nothing else may come
		// with it, whatever the kind of the question is.
		var fields []gen.FieldError
		if answer != "" {
			fields = append(fields, problem.Field(answerField, gen.InvalidFormat))
		}
		if len(selected) > 0 {
			fields = append(fields, problem.Field(selectedField, gen.InvalidFormat))
		}
		return fields, nil
	}
	if qu.Kind == string(gen.Text) {
		switch {
		case answer == "":
			return []gen.FieldError{problem.Field(answerField, gen.TooShort)}, nil
		case len(selected) > 0:
			return []gen.FieldError{problem.Field(selectedField, gen.InvalidFormat)}, nil
		}
		return nil, nil
	}
	var options []gen.QuestionOption
	if err := json.Unmarshal(qu.Options, &options); err != nil {
		return nil, fmt.Errorf("read options: %w", err)
	}
	labels := make(map[string]bool, len(options))
	for _, o := range options {
		labels[o.Label] = true
	}
	switch {
	case len(selected) == 0:
		return []gen.FieldError{problem.Field(selectedField, gen.Required)}, nil
	case qu.Kind == string(gen.Single) && len(selected) != 1,
		slices.ContainsFunc(selected, func(l string) bool { return !labels[l] }):
		return []gen.FieldError{problem.Field(selectedField, gen.InvalidFormat)}, nil
	case len(slices.Compact(slices.Sorted(slices.Values(selected)))) != len(selected):
		return []gen.FieldError{problem.Field(selectedField, gen.NotUnique)}, nil
	}
	return nil, nil
}
