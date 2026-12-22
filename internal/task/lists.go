// SPDX-License-Identifier: Elastic-2.0

package task

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

func commentOf(id, taskID uuid.UUID, kind string, code *string, stepKey, stepName, outcome *string, runID *uuid.UUID, body string,
	created time.Time, userID *uuid.UUID, login *string, name *string, avatar *string,
) gen.Comment {
	c := gen.Comment{
		Id: id, TaskId: taskID, Kind: gen.CommentKind(kind), Code: code, StepKey: stepKey, StepName: stepName,
		Outcome: outcome, RunId: runID, Body: body, CreatedAt: created,
	}
	if userID != nil && login != nil {
		u := gen.User{Id: *userID, GithubLogin: *login, Name: name}
		if avatar != nil {
			u.AvatarUrl = *avatar
		}
		c.User = &u
	}
	return c
}

// ListComments returns the comments of a task, oldest first.
func (h *Handlers) ListComments(ctx context.Context, req gen.ListCommentsRequestObject) (gen.ListCommentsResponseObject, error) {
	q := sqlcgen.New(h.svc.Pool())
	if _, err := q.GetTask(ctx, req.TaskId); db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("get task: %w", err)
	}
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	rows, err := q.ListComments(ctx, sqlcgen.ListCommentsParams{
		TaskID: req.TaskId, HasCursor: cursor.ID != uuid.Nil, AfterID: cursor.ID, PageSize: page.Fetch(size),
	})
	if err != nil {
		return nil, fmt.Errorf("list comments: %w", err)
	}
	rows, next := page.Cut(rows, size, func(c sqlcgen.ListCommentsRow) page.Cursor { return page.Cursor{ID: c.ID} })
	items := make([]gen.Comment, 0, len(rows))
	for _, r := range rows {
		items = append(items, commentOf(r.ID, r.TaskID, r.Kind, r.Code, r.StepKey, r.StepName, r.Outcome, r.RunID, r.Body,
			r.CreatedAt, r.UserID, r.UserLogin, r.UserName, r.UserAvatarUrl))
	}
	return gen.ListComments200JSONResponse{Items: items, NextCursor: next}, nil
}

// CreateComment adds a comment of the signed-in user.
func (h *Handlers) CreateComment(ctx context.Context, req gen.CreateCommentRequestObject) (gen.CreateCommentResponseObject, error) {
	uid := userID(ctx)
	if uid == nil {
		return nil, problem.ErrInternal.WithCause(fmt.Errorf("no signed-in user on a protected route"))
	}
	var out gen.Comment
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		row, err := q.GetTask(ctx, req.TaskId)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("get task: %w", err)
		}
		c, err := q.InsertComment(ctx, sqlcgen.InsertCommentParams{TaskID: row.ID, Kind: "comment", UserID: uid, Body: req.Body.Body})
		if err != nil {
			return fmt.Errorf("insert comment: %w", err)
		}
		got, err := q.GetCommentWithUser(ctx, c.ID)
		if err != nil {
			return fmt.Errorf("read comment: %w", err)
		}
		out = commentOf(got.ID, got.TaskID, got.Kind, got.Code, got.StepKey, got.StepName, got.Outcome, got.RunID, got.Body,
			got.CreatedAt, got.UserID, got.UserLogin, got.UserName, got.UserAvatarUrl)
		pid, tid := row.ProjectID, row.ID
		tx.Publish(events.Event{Kind: events.KindComment, ID: c.ID, TaskID: &tid, ProjectID: &pid})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.CreateComment201JSONResponse(out), nil
}

// inboxCursor reads the position after the last item of an inbox page.
func inboxCursor(c page.Cursor) (int16, time.Time, uuid.UUID, error) {
	if c.ID == uuid.Nil {
		return -1, time.Unix(0, 0).UTC(), uuid.Nil, nil
	}
	rank, since, ok := strings.Cut(c.Name, "|")
	if !ok {
		return 0, time.Time{}, uuid.Nil, problem.Invalid(problem.Field("cursor", gen.InvalidFormat))
	}
	r, err := strconv.ParseInt(rank, 10, 16)
	if err != nil {
		return 0, time.Time{}, uuid.Nil, problem.Invalid(problem.Field("cursor", gen.InvalidFormat))
	}
	at, err := time.Parse(time.RFC3339Nano, since)
	if err != nil {
		return 0, time.Time{}, uuid.Nil, problem.Invalid(problem.Field("cursor", gen.InvalidFormat))
	}
	return int16(r), at, c.ID, nil
}

// ListInbox returns what waits for a person: highest priority first, then the
// longest waiting.
func (h *Handlers) ListInbox(ctx context.Context, req gen.ListInboxRequestObject) (gen.ListInboxResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	rank, since, id, err := inboxCursor(cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	q := sqlcgen.New(h.svc.Pool())
	audience := gen.ListInboxParamsAudienceAll
	if req.Params.Audience != nil {
		audience = *req.Params.Audience
	}
	rows, err := q.ListInbox(ctx, sqlcgen.ListInboxParams{Audience: string(audience), AfterRank: rank, AfterSince: since, AfterID: id, PageSize: page.Fetch(size)})
	if err != nil {
		return nil, fmt.Errorf("list inbox: %w", err)
	}
	total, err := q.CountInbox(ctx, string(audience))
	if err != nil {
		return nil, fmt.Errorf("count inbox: %w", err)
	}
	rows, next := page.Cut(rows, size, func(r sqlcgen.ListInboxRow) page.Cursor {
		rank := int16(2)
		if r.PriorityRank != nil {
			rank = *r.PriorityRank
		}
		return page.Cursor{ID: r.ID, Name: fmt.Sprintf("%d|%s", rank, r.WaitingSince.UTC().Format(time.RFC3339Nano))}
	})
	items := make([]gen.InboxItem, 0, len(rows))
	for _, r := range rows {
		item := gen.InboxItem{
			Audience:    gen.AttentionAudience(r.AttentionAudience),
			ProjectName: r.ProjectName, WaitingSince: r.WaitingSince,
			Task: gen.TaskSummary{
				AttentionAudience: audienceOf(r.State, r.StepStatus, r.AttentionAudience), EscalationReason: r.EscalationReason,
				Id: r.ID, Number: int(r.Number), ProjectId: r.ProjectID, Title: r.Title, Priority: gen.Priority(r.Priority),
				State: gen.TaskState(r.State), StepKey: r.StepKey, StepStatus: stepStatusOf(r.StepStatus),
				CurrentRunId: r.CurrentRunID, SuggestionTarget: suggestionOf(r.SuggestionTarget), RunnerId: r.RunnerID,
				CreatedBy: gen.TaskCreator(r.CreatedBy), InitiativeId: r.InitiativeID, UpdatedAt: r.UpdatedAt,
				TargetRelease: r.TargetRelease, ReleasedIn: r.ReleasedIn,
			},
		}
		if r.State == engine.StateNeedsAttention {
			item.Reason = gen.InboxReasonNeedsAttention
			if r.AttentionReason != nil {
				a := gen.AttentionReason(*r.AttentionReason)
				item.Task.AttentionReason = &a
			}
		} else {
			item.Reason = gen.InboxReasonHumanStep
			if r.HumanKind != nil {
				k := gen.HumanKind(*r.HumanKind)
				item.HumanKind = &k
			}
		}
		items = append(items, item)
	}
	tasks := make([]*gen.TaskSummary, 0, len(items))
	for i := range items {
		tasks = append(tasks, &items[i].Task)
	}
	if err := attachDependencies(ctx, q, tasks...); err != nil {
		return nil, err
	}
	return gen.ListInbox200JSONResponse{Items: items, NextCursor: next, Total: int(total)}, nil
}

// doneCursor reads the position after the last item of a page of finished tasks.
func doneCursor(c page.Cursor) (bool, time.Time, uuid.UUID, error) {
	if c.ID == uuid.Nil {
		return false, time.Unix(0, 0).UTC(), uuid.Nil, nil
	}
	at, err := time.Parse(time.RFC3339Nano, c.Name)
	if err != nil {
		return false, time.Time{}, uuid.Nil, problem.Invalid(problem.Field("cursor", gen.InvalidFormat))
	}
	return true, at, c.ID, nil
}

// ListInboxDone returns the finished tasks nobody marked as seen, the task
// finished last first.
func (h *Handlers) ListInboxDone(ctx context.Context, req gen.ListInboxDoneRequestObject) (gen.ListInboxDoneResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	has, at, id, err := doneCursor(cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	q := sqlcgen.New(h.svc.Pool())
	rows, err := q.ListInboxDone(ctx, sqlcgen.ListInboxDoneParams{HasCursor: has, BeforeAt: at, BeforeID: id, PageSize: page.Fetch(size)})
	if err != nil {
		return nil, fmt.Errorf("list finished tasks: %w", err)
	}
	total, err := q.CountInboxDone(ctx)
	if err != nil {
		return nil, fmt.Errorf("count finished tasks: %w", err)
	}
	rows, next := page.Cut(rows, size, func(r sqlcgen.ListInboxDoneRow) page.Cursor {
		return page.Cursor{ID: r.ID, Name: r.DoneAt.UTC().Format(time.RFC3339Nano)}
	})
	items := make([]gen.InboxDoneItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, gen.InboxDoneItem{
			ProjectName: r.ProjectName, DoneAt: r.DoneAt,
			Task: gen.TaskSummary{
				Id: r.ID, Number: int(r.Number), ProjectId: r.ProjectID, Title: r.Title, Priority: gen.Priority(r.Priority),
				State: gen.TaskState(r.State), StepKey: r.StepKey, StepStatus: stepStatusOf(r.StepStatus),
				CurrentRunId: r.CurrentRunID, SuggestionTarget: suggestionOf(r.SuggestionTarget), RunnerId: r.RunnerID,
				CreatedBy: gen.TaskCreator(r.CreatedBy), InitiativeId: r.InitiativeID, UpdatedAt: r.UpdatedAt,
				TargetRelease: r.TargetRelease, ReleasedIn: r.ReleasedIn,
			},
		})
	}
	tasks := make([]*gen.TaskSummary, 0, len(items))
	for i := range items {
		tasks = append(tasks, &items[i].Task)
	}
	if err := attachDependencies(ctx, q, tasks...); err != nil {
		return nil, err
	}
	return gen.ListInboxDone200JSONResponse{Items: items, NextCursor: next, Total: int(total)}, nil
}

// AcknowledgeAllInboxDone marks every finished task as seen.
func (h *Handlers) AcknowledgeAllInboxDone(ctx context.Context, _ gen.AcknowledgeAllInboxDoneRequestObject) (gen.AcknowledgeAllInboxDoneResponseObject, error) {
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		rows, err := tx.Queries().AcknowledgeAllDoneTasks(ctx)
		if err != nil {
			return fmt.Errorf("acknowledge finished tasks: %w", err)
		}
		for _, r := range rows {
			pid, tid := r.ProjectID, r.ID
			tx.Publish(events.Event{Kind: events.KindInbox, ID: tid, TaskID: &tid, ProjectID: &pid})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.AcknowledgeAllInboxDone204Response{}, nil
}

// GetProjectBoard returns one column per fixed state and per step.
func (h *Handlers) GetProjectBoard(ctx context.Context, req gen.GetProjectBoardRequestObject) (gen.GetProjectBoardResponseObject, error) {
	q := sqlcgen.New(h.svc.Pool())
	project, err := q.GetProject(ctx, req.ProjectId)
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get project: %w", err)
	}
	version, err := workflow.Newest(ctx, q, project.WorkflowID)
	if err != nil {
		return nil, err
	}
	steps := version.Steps
	counts, err := q.BoardCounts(ctx, sqlcgen.BoardCountsParams{ProjectID: project.ID, Release: req.Params.Release})
	if err != nil {
		return nil, fmt.Errorf("count tasks: %w", err)
	}
	stepKeys := workflow.StepKeys(steps)
	// A task that is pinned to an older revision may stand on a step the newest
	// one lacks. That step gets a column of its own.
	var others []string
	for _, c := range counts {
		if c.State == engine.StateActive && c.StepKey != nil && !slices.Contains(stepKeys, *c.StepKey) && !slices.Contains(others, *c.StepKey) {
			others = append(others, *c.StepKey)
		}
	}
	var extra []sqlcgen.ListBoardStepsRow
	if len(others) > 0 {
		if extra, err = q.ListBoardSteps(ctx, sqlcgen.ListBoardStepsParams{ProjectID: project.ID, StepKeys: others}); err != nil {
			return nil, fmt.Errorf("list the steps of older revisions: %w", err)
		}
		for _, s := range extra {
			stepKeys = append(stepKeys, s.StepKey)
		}
	}
	tasks, err := q.BoardTasks(ctx, sqlcgen.BoardTasksParams{
		ProjectID: project.ID, StepKeys: stepKeys, Release: req.Params.Release,
		States: []string{engine.StateBacklog, engine.StateNew, engine.StateNeedsAttention, engine.StateDone, engine.StateCanceled},
	})
	if err != nil {
		return nil, fmt.Errorf("list board tasks: %w", err)
	}

	summaries := make([]gen.TaskSummary, 0, len(tasks))
	for _, r := range tasks {
		summaries = append(summaries, boardSummary(r))
	}
	if err := attachDependencies(ctx, q, refs(summaries)...); err != nil {
		return nil, err
	}

	type key struct{ state, step string }
	count := map[key]int{}
	for _, c := range counts {
		step := ""
		if c.State == engine.StateActive && c.StepKey != nil {
			step = *c.StepKey
		}
		count[key{c.State, step}] += int(c.Tasks)
	}
	byColumn := map[key][]gen.TaskSummary{}
	for i, r := range tasks {
		step := ""
		if r.State == engine.StateActive && r.StepKey != nil {
			step = *r.StepKey
		}
		byColumn[key{r.State, step}] = append(byColumn[key{r.State, step}], summaries[i])
	}

	column := func(kind gen.BoardColumnKind, k key, id string, name *string, stepType *gen.StepType) gen.BoardColumn {
		ts := byColumn[k]
		if ts == nil {
			ts = []gen.TaskSummary{}
		}
		return gen.BoardColumn{Kind: kind, Key: id, Name: name, StepType: stepType, Count: count[k], Tasks: ts}
	}
	state := func(s string) gen.BoardColumn {
		return column(gen.BoardColumnKindState, key{s, ""}, s, nil, nil)
	}
	board := gen.Board{ProjectId: project.ID, WorkflowId: project.WorkflowID}
	board.Columns = append(board.Columns, state(engine.StateBacklog), state(engine.StateNew))
	for _, s := range steps {
		name, typ := s.Name, s.Type
		board.Columns = append(board.Columns, column(gen.BoardColumnKindStep, key{engine.StateActive, s.Key}, s.Key, &name, &typ))
	}
	for _, s := range extra {
		name, typ := s.Name, gen.StepType(s.Type)
		board.Columns = append(board.Columns, column(gen.BoardColumnKindStep, key{engine.StateActive, s.StepKey}, s.StepKey, &name, &typ))
	}
	board.Columns = append(board.Columns, state(engine.StateNeedsAttention), state(engine.StateDone), state(engine.StateCanceled))
	return gen.GetProjectBoard200JSONResponse(board), nil
}

func boardSummary(r sqlcgen.BoardTasksRow) gen.TaskSummary {
	s := gen.TaskSummary{
		AttentionAudience: audienceOf(r.State, r.StepStatus, r.AttentionAudience),
		Id:                r.ID, Number: int(r.Number), ProjectId: r.ProjectID, Title: r.Title, Priority: gen.Priority(r.Priority),
		State: gen.TaskState(r.State), StepKey: r.StepKey, StepStatus: stepStatusOf(r.StepStatus),
		CurrentRunId: r.CurrentRunID, SuggestionTarget: suggestionOf(r.SuggestionTarget), RunnerId: r.RunnerID,
		CreatedBy: gen.TaskCreator(r.CreatedBy), InitiativeId: r.InitiativeID, UpdatedAt: r.UpdatedAt,
		TargetRelease: r.TargetRelease, ReleasedIn: r.ReleasedIn,
	}
	if s.AttentionAudience != nil {
		s.EscalationReason = r.EscalationReason
	}
	if r.State == engine.StateNeedsAttention && r.AttentionReason != nil {
		a := gen.AttentionReason(*r.AttentionReason)
		s.AttentionReason = &a
	}
	return s
}
