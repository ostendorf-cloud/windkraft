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
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

func commentOf(id, taskID uuid.UUID, kind string, code *string, stepKey, stepName, outcome *string, runID *uuid.UUID, body string,
	created time.Time, userID *uuid.UUID, login *string, name *string, avatar *string, byOrchestrator bool,
) gen.Comment {
	c := gen.Comment{
		Id: id, TaskId: taskID, Kind: gen.CommentKind(kind), Code: code, StepKey: stepKey, StepName: stepName,
		Outcome: outcome, RunId: runID, Body: body, CreatedAt: created, ByOrchestrator: byOrchestrator,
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
			r.CreatedAt, r.UserID, r.UserLogin, r.UserName, r.UserAvatarUrl, r.ByOrchestrator))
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
		var err error
		out, err = Comment(ctx, tx, engine.Person(uid), req.TaskId, req.Body.Body)
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.CreateComment201JSONResponse(out), nil
}

// Comment writes a comment of the actor on a task.
func Comment(ctx context.Context, tx *engine.Tx, actor engine.Actor, taskID uuid.UUID, body string) (gen.Comment, error) {
	q := tx.Queries()
	row, err := q.GetTask(ctx, taskID)
	if db.IsNoRows(err) {
		return gen.Comment{}, problem.ErrNotFound
	}
	if err != nil {
		return gen.Comment{}, fmt.Errorf("get task: %w", err)
	}
	c, err := q.InsertComment(ctx, sqlcgen.InsertCommentParams{
		TaskID: row.ID, Kind: "comment", UserID: actor.UserID, Body: body, ByOrchestrator: actor.Orchestrator,
	})
	if err != nil {
		return gen.Comment{}, fmt.Errorf("insert comment: %w", err)
	}
	got, err := q.GetCommentWithUser(ctx, c.ID)
	if err != nil {
		return gen.Comment{}, fmt.Errorf("read comment: %w", err)
	}
	pid, tid := row.ProjectID, row.ID
	tx.Publish(events.Event{Kind: events.KindComment, ID: c.ID, TaskID: &tid, ProjectID: &pid})
	return commentOf(got.ID, got.TaskID, got.Kind, got.Code, got.StepKey, got.StepName, got.Outcome, got.RunID, got.Body,
		got.CreatedAt, got.UserID, got.UserLogin, got.UserName, got.UserAvatarUrl, got.ByOrchestrator), nil
}

// inboxCursor reads the position after the last item of an inbox page.
func inboxCursor(c page.Cursor) (int32, time.Time, uuid.UUID, error) {
	if c.ID == uuid.Nil {
		return -2, time.Unix(0, 0).UTC(), uuid.Nil, nil
	}
	place, since, ok := strings.Cut(c.Name, "|")
	if !ok {
		return 0, time.Time{}, uuid.Nil, problem.Invalid(problem.Field("cursor", gen.InvalidFormat))
	}
	r, err := strconv.ParseInt(place, 10, 32)
	if err != nil {
		return 0, time.Time{}, uuid.Nil, problem.Invalid(problem.Field("cursor", gen.InvalidFormat))
	}
	at, err := time.Parse(time.RFC3339Nano, since)
	if err != nil {
		return 0, time.Time{}, uuid.Nil, problem.Invalid(problem.Field("cursor", gen.InvalidFormat))
	}
	return int32(r), at, c.ID, nil
}

// ListInbox returns what waits for a person or the orchestrator, tasks, open
// proposals and caught secrets: by the place from the priority group of the
// project and the priority of the task, then the longest waiting.
func (h *Handlers) ListInbox(ctx context.Context, req gen.ListInboxRequestObject) (gen.ListInboxResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	place, since, id, err := inboxCursor(cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	q := sqlcgen.New(h.svc.Pool())
	audience := gen.ListInboxParamsAudienceAll
	if req.Params.Audience != nil {
		audience = *req.Params.Audience
	}
	// The token of a run reads no log of the orchestrator, so no proposal, and
	// no caught secret.
	_, run := auth.RunIDFrom(ctx)
	proposals := h.proposals != nil && !run
	keys, err := q.ListInbox(ctx, sqlcgen.ListInboxParams{
		Audience: string(audience), Proposals: proposals, Secrets: !run, AfterPlace: place, AfterSince: since, AfterID: id, PageSize: page.Fetch(size),
	})
	if err != nil {
		return nil, fmt.Errorf("list inbox: %w", err)
	}
	total, err := q.CountInbox(ctx, sqlcgen.CountInboxParams{Audience: string(audience), Proposals: proposals, Secrets: !run})
	if err != nil {
		return nil, fmt.Errorf("count inbox: %w", err)
	}
	keys, next := page.Cut(keys, size, func(r sqlcgen.ListInboxRow) page.Cursor {
		return page.Cursor{ID: r.ID, Name: fmt.Sprintf("%d|%s", r.Place, r.Since.UTC().Format(time.RFC3339Nano))}
	})
	items, err := h.inboxItems(ctx, q, keys, proposals)
	if err != nil {
		return nil, err
	}
	return gen.ListInbox200JSONResponse{Items: items, NextCursor: next, Total: int(total)}, nil
}

// inboxItems reads what the keys of a page name, in their order. What left the
// inbox since is left out.
func (h *Handlers) inboxItems(ctx context.Context, q *sqlcgen.Queries, keys []sqlcgen.ListInboxRow, proposals bool) ([]gen.InboxItem, error) {
	var taskIDs, entryIDs, secretIDs []uuid.UUID
	for _, k := range keys {
		switch gen.InboxItemKind(k.Kind) {
		case gen.InboxKindProposal:
			entryIDs = append(entryIDs, k.ID)
		case gen.InboxKindSecret:
			secretIDs = append(secretIDs, k.ID)
		case gen.InboxKindTask:
			taskIDs = append(taskIDs, k.ID)
		}
	}
	entries := map[uuid.UUID]gen.OrchestratorLogEntry{}
	if len(entryIDs) > 0 {
		var err error
		if entries, err = h.proposals.Proposals(ctx, q, entryIDs); err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.Task != nil {
				taskIDs = append(taskIDs, e.Task.Id)
			}
		}
	}
	secrets := map[uuid.UUID]sqlcgen.ListInboxSecretsRow{}
	if len(secretIDs) > 0 {
		rows, err := q.ListInboxSecrets(ctx, secretIDs)
		if err != nil {
			return nil, fmt.Errorf("list the caught secrets of the inbox: %w", err)
		}
		for _, r := range rows {
			secrets[r.ID] = r
			if r.TaskID != nil {
				taskIDs = append(taskIDs, *r.TaskID)
			}
		}
	}
	waiting, err := q.ListInboxTasks(ctx, sqlcgen.ListInboxTasksParams{Proposals: proposals, Ids: taskIDs})
	if err != nil {
		return nil, fmt.Errorf("list the tasks of the inbox: %w", err)
	}
	byID := make(map[uuid.UUID]gen.InboxItem, len(waiting))
	for _, r := range waiting {
		byID[r.ID] = inboxTask(r)
	}
	// The task of a proposal or of a secret may run, so it is not among the
	// waiting ones.
	var named []uuid.UUID
	for _, e := range entries {
		if e.Task != nil {
			named = append(named, e.Task.Id)
		}
	}
	for _, c := range secrets {
		if c.TaskID != nil {
			named = append(named, *c.TaskID)
		}
	}
	rest, err := otherTasks(ctx, q, named, byID)
	if err != nil {
		return nil, err
	}
	// taskOf puts the task with this ID and its project into the item.
	taskOf := func(item *gen.InboxItem, id uuid.UUID) {
		of, ok := byID[id]
		if !ok {
			of = rest[id]
		}
		item.Task, item.ProjectName = of.Task, of.ProjectName
	}
	items := make([]gen.InboxItem, 0, len(keys))
	for _, k := range keys {
		if gen.InboxItemKind(k.Kind) == gen.InboxKindTask {
			if item, ok := byID[k.ID]; ok {
				items = append(items, item)
			}
			continue
		}
		if gen.InboxItemKind(k.Kind) == gen.InboxKindSecret {
			// A secret closed since the keys were read is left out.
			if c, ok := secrets[k.ID]; ok {
				item := secretItem(c)
				if c.TaskID != nil {
					taskOf(&item, *c.TaskID)
				}
				items = append(items, item)
			}
			continue
		}
		e, ok := entries[k.ID]
		if !ok || e.State != gen.EntryProposed {
			continue
		}
		item := gen.InboxItem{
			Id: e.Id, Kind: gen.InboxKindProposal, Reason: gen.InboxReasonProposal, Audience: gen.AttentionAudiencePerson,
			Level: gen.NotificationLevelImportant, WaitingSince: e.CreatedAt, Proposal: &e, OpenProposals: 1,
		}
		if e.Task != nil {
			taskOf(&item, e.Task.Id)
		}
		items = append(items, item)
	}
	var summaries []*gen.TaskSummary
	for i := range items {
		if items[i].Task != nil {
			// Two rows may name one task: each gets its own copy.
			t := *items[i].Task
			items[i].Task = &t
			summaries = append(summaries, &t)
		}
	}
	if err := attachLinks(ctx, q, summaries...); err != nil {
		return nil, err
	}
	return items, nil
}

// otherTasks reads the named tasks that do not wait themselves.
func otherTasks(ctx context.Context, q *sqlcgen.Queries, named []uuid.UUID, waiting map[uuid.UUID]gen.InboxItem) (map[uuid.UUID]gen.InboxItem, error) {
	var ids []uuid.UUID
	for _, id := range named {
		if _, ok := waiting[id]; !ok {
			ids = append(ids, id)
		}
	}
	out := map[uuid.UUID]gen.InboxItem{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.ListTasksByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list the tasks of the other items: %w", err)
	}
	for _, r := range rows {
		project, err := q.GetProject(ctx, r.ProjectID)
		if err != nil {
			return nil, fmt.Errorf("load project: %w", err)
		}
		sum := summary(r)
		out[r.ID] = gen.InboxItem{Task: &sum, ProjectName: &project.Name}
	}
	return out, nil
}

// itemLevel is the level of a waiting item.
func itemLevel(level *string) gen.NotificationLevel {
	if level == nil {
		return gen.NotificationLevelImportant
	}
	return gen.NotificationLevel(*level)
}

// inboxTask is the item of a waiting task.
func inboxTask(r sqlcgen.ListInboxTasksRow) gen.InboxItem {
	summary := gen.TaskSummary{
		AttentionAudience: audienceOf(r.State, r.StepStatus, r.AttentionAudience),
		PassedOnReason:    r.PassedOnReason, PersonReason: personReasonOf(r.PersonReason), NoReactionSince: r.NoReactionSince,
		Id: r.ID, Number: int(r.Number), ProjectId: r.ProjectID, Title: r.Title, Priority: gen.Priority(r.Priority),
		State: gen.TaskState(r.State), StepKey: r.StepKey, StepStatus: stepStatusOf(r.StepStatus),
		CurrentRunId: r.CurrentRunID, SuggestionTarget: suggestionOf(r.SuggestionTarget), RunnerId: r.RunnerID,
		CreatedBy: gen.TaskCreator(r.CreatedBy), InitiativeId: r.InitiativeID, UpdatedAt: r.UpdatedAt,
		TargetRelease: r.TargetRelease, ReleasedIn: r.ReleasedIn,
	}
	item := gen.InboxItem{
		Id: r.ID, Kind: gen.InboxKindTask, Audience: gen.AttentionAudience(r.AttentionAudience), Level: itemLevel(r.AttentionLevel),
		ProjectName: &r.ProjectName, WaitingSince: r.WaitingSince, Task: &summary, OpenProposals: int(r.OpenProposals),
	}
	if r.State == engine.StateNeedsAttention {
		item.Reason = gen.InboxReasonNeedsAttention
		if r.AttentionReason != nil {
			a := gen.AttentionReason(*r.AttentionReason)
			summary.AttentionReason = &a
		}
	} else {
		item.Reason = gen.InboxReasonHumanStep
		if r.HumanKind != nil {
			k := gen.HumanKind(*r.HumanKind)
			item.HumanKind = &k
		}
	}
	return item
}

// secretItem is the item of a caught secret, without its task.
func secretItem(c sqlcgen.ListInboxSecretsRow) gen.InboxItem {
	return gen.InboxItem{
		Id: c.ID, Kind: gen.InboxKindSecret, Reason: gen.InboxReasonSecretCaught, Audience: gen.AttentionAudiencePerson,
		Level:        gen.NotificationLevel(engine.LevelUrgent),
		WaitingSince: c.CaughtAt,
		Secret:       &gen.CaughtSecret{Source: gen.SecretSource(c.Source), Name: c.Name, Runner: c.Runner, CaughtAt: c.CaughtAt},
	}
}

// CloseCaughtSecret takes a caught secret out of the inbox. Only a person does
// that: the route takes no token.
func (h *Handlers) CloseCaughtSecret(ctx context.Context, req gen.CloseCaughtSecretRequestObject) (gen.CloseCaughtSecretResponseObject, error) {
	user, err := auth.SessionUser(ctx)
	if err != nil {
		return nil, err
	}
	err = h.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		row, err := q.GetCaughtSecretForUpdate(ctx, req.SecretId)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock the caught secret: %w", err)
		}
		if row.ClosedAt != nil {
			return problem.ErrInvalidState
		}
		if req.Body.Resolution == gen.NotALogin && row.Source != string(gen.SecretSourcePattern) {
			return problem.Invalid(problem.Field("resolution", gen.OutOfRange))
		}
		if err := q.CloseCaughtSecret(ctx, sqlcgen.CloseCaughtSecretParams{
			ID: req.SecretId, UserID: user.ID, Resolution: string(req.Body.Resolution),
		}); err != nil {
			return fmt.Errorf("close the caught secret: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindInbox, ID: req.SecretId, TaskID: row.TaskID, ProjectID: row.ProjectID})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.CloseCaughtSecret204Response{}, nil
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
	if err := attachLinks(ctx, q, tasks...); err != nil {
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

// columnKey names a column of a board. The step is empty for a fixed state.
type columnKey struct{ state, step string }

func keyOf(state string, stepKey *string) columnKey {
	if state == engine.StateActive && stepKey != nil {
		return columnKey{state, *stepKey}
	}
	return columnKey{state, ""}
}

// olderSteps returns the steps that active tasks of the counts stand on and
// stepKeys lacks. A task pinned to an older revision may stand on such a step,
// which then gets a column of its own.
func olderSteps(ctx context.Context, q *sqlcgen.Queries, projectID uuid.UUID, stepKeys []string, counts []sqlcgen.BoardCountsRow,
) ([]sqlcgen.ListBoardStepsRow, error) {
	var others []string
	for _, c := range counts {
		if c.State == engine.StateActive && c.StepKey != nil && !slices.Contains(stepKeys, *c.StepKey) && !slices.Contains(others, *c.StepKey) {
			others = append(others, *c.StepKey)
		}
	}
	if len(others) == 0 {
		return nil, nil
	}
	extra, err := q.ListBoardSteps(ctx, sqlcgen.ListBoardStepsParams{ProjectID: projectID, StepKeys: others})
	if err != nil {
		return nil, fmt.Errorf("list the steps of older revisions: %w", err)
	}
	return extra, nil
}

// readBoard returns the counts and the first cards of each column.
func readBoard(ctx context.Context, q *sqlcgen.Queries, projectID uuid.UUID, stepKeys []string, release *string,
	counts []sqlcgen.BoardCountsRow,
) (map[columnKey]int, map[columnKey][]gen.TaskSummary, error) {
	tasks, err := q.BoardTasks(ctx, sqlcgen.BoardTasksParams{
		ProjectID: projectID, StepKeys: stepKeys, Release: release,
		States: []string{engine.StateBacklog, engine.StateNew, engine.StateNeedsAttention, engine.StateDone, engine.StateCanceled},
	})
	if err != nil {
		return nil, nil, fmt.Errorf("list board tasks: %w", err)
	}
	count := map[columnKey]int{}
	for _, c := range counts {
		count[keyOf(c.State, c.StepKey)] += int(c.Tasks)
	}
	byColumn := map[columnKey][]gen.TaskSummary{}
	for _, r := range tasks {
		k := keyOf(r.State, r.StepKey)
		byColumn[k] = append(byColumn[k], boardSummary(r))
	}
	return count, byColumn, nil
}

// readBoard is readBoard for the matches of the search.
func (s *search) readBoard(ctx context.Context, q *sqlcgen.Queries, projectID uuid.UUID, stepKeys []string, release *string,
) (map[columnKey]int, map[columnKey][]gen.TaskSummary, error) {
	rows, err := q.SearchBoard(ctx, sqlcgen.SearchBoardParams{
		ProjectID: projectID, StepKeys: stepKeys, Release: release,
		Number: s.number, Words: s.words, Longest: s.longest, Rest: s.rest,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("search board tasks: %w", err)
	}
	count := map[columnKey]int{}
	byColumn := map[columnKey][]gen.TaskSummary{}
	for _, r := range rows {
		k := keyOf(r.State, r.StepKey)
		count[k] = int(r.ColumnTasks)
		byColumn[k] = append(byColumn[k], boardSummary(sqlcgen.BoardTasksRow{
			ID: r.ID, Number: r.Number, ProjectID: r.ProjectID, Title: r.Title, Priority: r.Priority, State: r.State,
			StepKey: r.StepKey, StepStatus: r.StepStatus, CurrentRunID: r.CurrentRunID, SuggestionTarget: r.SuggestionTarget,
			AttentionReason: r.AttentionReason, RunnerID: r.RunnerID, CreatedBy: r.CreatedBy, InitiativeID: r.InitiativeID,
			UpdatedAt: r.UpdatedAt, AttentionAudience: r.AttentionAudience, PassedOnReason: r.PassedOnReason, PersonReason: r.PersonReason,
			TargetRelease: r.TargetRelease, ReleasedIn: r.ReleasedIn,
		}))
	}
	return count, byColumn, nil
}

// GetProjectBoard returns one column per fixed state and per step.
func (h *Handlers) GetProjectBoard(ctx context.Context, req gen.GetProjectBoardRequestObject) (gen.GetProjectBoardResponseObject, error) {
	s, err := parseSearch(req.Params.Q)
	if err != nil {
		return nil, err
	}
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
	// The columns are the same with and without a search, so they follow all
	// tasks of the board.
	counts, err := q.BoardCounts(ctx, sqlcgen.BoardCountsParams{ProjectID: project.ID, Release: req.Params.Release})
	if err != nil {
		return nil, fmt.Errorf("count tasks: %w", err)
	}
	stepKeys := workflow.StepKeys(steps)
	extra, err := olderSteps(ctx, q, project.ID, stepKeys, counts)
	if err != nil {
		return nil, err
	}
	for _, s := range extra {
		stepKeys = append(stepKeys, s.StepKey)
	}
	var count map[columnKey]int
	var byColumn map[columnKey][]gen.TaskSummary
	if s != nil {
		count, byColumn, err = s.readBoard(ctx, q, project.ID, stepKeys, req.Params.Release)
	} else {
		count, byColumn, err = readBoard(ctx, q, project.ID, stepKeys, req.Params.Release, counts)
	}
	if err != nil {
		return nil, err
	}
	var summaries []*gen.TaskSummary
	for _, tasks := range byColumn {
		summaries = append(summaries, refs(tasks)...)
	}
	if err := attachLinks(ctx, q, summaries...); err != nil {
		return nil, err
	}

	column := func(kind gen.BoardColumnKind, k columnKey, id string, name *string, stepType *gen.StepType) gen.BoardColumn {
		ts := byColumn[k]
		if ts == nil {
			ts = []gen.TaskSummary{}
		}
		return gen.BoardColumn{Kind: kind, Key: id, Name: name, StepType: stepType, Count: count[k], Tasks: ts}
	}
	state := func(s string) gen.BoardColumn {
		return column(gen.BoardColumnKindState, columnKey{s, ""}, s, nil, nil)
	}
	board := gen.Board{ProjectId: project.ID, WorkflowId: project.WorkflowID}
	board.Columns = append(board.Columns, state(engine.StateBacklog), state(engine.StateNew))
	for _, s := range steps {
		name, typ := s.Name, s.Type
		board.Columns = append(board.Columns, column(gen.BoardColumnKindStep, columnKey{engine.StateActive, s.Key}, s.Key, &name, &typ))
	}
	for _, s := range extra {
		name, typ := s.Name, gen.StepType(s.Type)
		board.Columns = append(board.Columns, column(gen.BoardColumnKindStep, columnKey{engine.StateActive, s.StepKey}, s.StepKey, &name, &typ))
	}
	board.Columns = append(board.Columns, state(engine.StateNeedsAttention), state(engine.StateDone), state(engine.StateCanceled))
	if s != nil {
		all, err := q.CountMatches(ctx, sqlcgen.CountMatchesParams{Number: s.number, Longest: s.longest, Rest: s.rest})
		if err != nil {
			return nil, fmt.Errorf("count matches: %w", err)
		}
		hidden := int(all)
		for _, c := range board.Columns {
			hidden -= c.Count
		}
		// A task can change between the two queries.
		hidden = max(hidden, 0)
		board.HiddenMatches = &hidden
	}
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
		s.PassedOnReason, s.PersonReason = r.PassedOnReason, personReasonOf(r.PersonReason)
		s.NoReactionSince = r.NoReactionSince
	}
	if r.State == engine.StateNeedsAttention && r.AttentionReason != nil {
		a := gen.AttentionReason(*r.AttentionReason)
		s.AttentionReason = &a
	}
	return s
}
