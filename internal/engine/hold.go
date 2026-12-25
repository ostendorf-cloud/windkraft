// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// maxHoldReason is the longest reason of a hold.
const maxHoldReason = 500

// Why a hold ended, as task_holds stores it.
const (
	HoldTaskDone     = "task_done"
	HoldTaskCanceled = "task_canceled"
	HoldEnded        = "ended"
	HoldItemEnded    = "item_ended"
	HoldPassedOn     = "passed_on"
	HoldTakenBack    = "taken_back"
)

// CodeHoldTaskCanceled is the note that a canceled task ended a hold. Its body
// names that task.
const CodeHoldTaskCanceled = "hold_task_canceled"

// Hold marks a task that waits in one of the two lists, or one in the backlog,
// under the lock of the task, and returns the ID of the hold. until is a task it
// waits for. A hold stops nothing. In the backlog, the gate of the orchestrator
// reads it: a person's hold keeps it from starting the task.
func (t *Tx) Hold(ctx context.Context, taskID uuid.UUID, actor Actor, reason string, until *uuid.UUID) (uuid.UUID, error) {
	row, reason, err := t.CheckHold(ctx, taskID, reason, until)
	if err != nil {
		return uuid.Nil, err
	}
	id, err := t.q.InsertHold(ctx, sqlcgen.InsertHoldParams{
		TaskID: taskID, Reason: reason, UntilTaskID: until, UserID: actor.UserID,
		ByOrchestrator: actor.Orchestrator, CreatedAt: t.s.now(),
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert hold: %w", err)
	}
	t.publishHold(row.ID, row.ProjectID)
	return id, nil
}

// CheckHold locks the task and refuses a hold that cannot be set, also before
// one is proposed. It returns the task and the reason as it is stored.
func (t *Tx) CheckHold(ctx context.Context, taskID uuid.UUID, reason string, until *uuid.UUID) (sqlcgen.Task, string, error) {
	var row sqlcgen.Task
	reason = strings.TrimSpace(reason)
	switch {
	case reason == "":
		return row, "", problem.Invalid(problem.Field("reason", gen.Required))
	case utf8.RuneCountInString(reason) > maxHoldReason:
		return row, "", problem.Invalid(problem.Field("reason", gen.TooLong))
	}
	row, err := t.lockForHold(ctx, taskID)
	if err != nil {
		return row, "", err
	}
	if !canHold(fromRow(row)) {
		return row, "", problem.InvalidState("Only an item that waits in a list, or a task in the backlog, can be held")
	}
	if _, err := t.q.GetOpenHoldID(ctx, taskID); err == nil {
		return row, "", problem.Conflict("The item is held already: end that hold first")
	} else if !db.IsNoRows(err) {
		return row, "", fmt.Errorf("read the hold: %w", err)
	}
	if until != nil {
		if err := t.checkAwaited(ctx, taskID, *until); err != nil {
			return row, "", err
		}
	}
	return row, reason, nil
}

// OpenHold locks the task and returns the ID of its open hold, or 409 without
// one.
func (t *Tx) OpenHold(ctx context.Context, taskID uuid.UUID) (uuid.UUID, error) {
	if _, err := t.lockForHold(ctx, taskID); err != nil {
		return uuid.Nil, err
	}
	id, err := t.q.GetOpenHoldID(ctx, taskID)
	if db.IsNoRows(err) {
		return uuid.Nil, problem.InvalidState("The task has no hold")
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("read the hold: %w", err)
	}
	return id, nil
}

func (t *Tx) checkAwaited(ctx context.Context, taskID, until uuid.UUID) error {
	refuse := func(code gen.FieldErrorCode, detail string) error {
		return problem.Invalid(problem.FieldWithDetail("until_task_id", code, detail))
	}
	if until == taskID {
		return refuse(gen.InvalidRef, "A task cannot wait for itself.")
	}
	u, err := t.q.GetTask(ctx, until)
	switch {
	case db.IsNoRows(err):
		return refuse(gen.UnknownTask, "The task does not exist.")
	case err != nil:
		return fmt.Errorf("read the awaited task: %w", err)
	case u.State == StateCanceled:
		return refuse(gen.TaskCanceled, "The task is canceled.")
	case u.State == StateDone:
		return refuse(gen.InvalidRef, "The task is done.")
	}
	return nil
}

// EndHold ends the hold of a task for reason, under the lock of the task.
func (t *Tx) EndHold(ctx context.Context, taskID uuid.UUID, reason string) error {
	row, err := t.lockForHold(ctx, taskID)
	if err != nil {
		return err
	}
	ended, err := t.endOpenHold(ctx, taskID, reason)
	if err != nil {
		return err
	}
	if !ended {
		return problem.InvalidState("The task has no hold")
	}
	t.publishHold(row.ID, row.ProjectID)
	return nil
}

func (t *Tx) lockForHold(ctx context.Context, taskID uuid.UUID) (sqlcgen.Task, error) {
	row, err := t.q.GetTaskForUpdate(ctx, taskID)
	if db.IsNoRows(err) {
		return row, problem.ErrNotFound
	}
	if err != nil {
		return row, fmt.Errorf("lock task: %w", err)
	}
	return row, nil
}

// endOpenHold ends the open hold of a locked task and reports whether there was
// one.
func (t *Tx) endOpenHold(ctx context.Context, taskID uuid.UUID, reason string) (bool, error) {
	_, err := t.q.EndOpenHold(ctx, sqlcgen.EndOpenHoldParams{TaskID: taskID, EndReason: reason, EndedAt: t.s.now()})
	if db.IsNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("end the hold: %w", err)
	}
	return true, nil
}

func (t *Tx) publishHold(taskID, projectID uuid.UUID) {
	t.Publish(events.Event{Kind: events.KindTask, ID: taskID, TaskID: &taskID, ProjectID: &projectID})
	t.Publish(events.Event{Kind: events.KindInbox, ID: taskID, TaskID: &taskID, ProjectID: &projectID})
}

// canHold reports whether a task can be held.
func canHold(t Task) bool { return inInbox(t) || t.State == StateBacklog }

// endHoldWithItem ends the hold of an item that a transition ends: it is passed
// on, it does not wait any more, or it waits for something else. The hold of a
// task in the backlog ends when the task leaves the backlog.
func (t *Tx) endHoldWithItem(ctx context.Context, row sqlcgen.Task, c Change) error {
	before := fromRow(row)
	if !canHold(before) {
		return nil
	}
	var reason string
	switch after := c.Task; {
	case before.State == StateBacklog:
		if after.State == StateBacklog {
			return nil
		}
		reason = HoldItemEnded
	case before.PassedOnReason == nil && after.PassedOnReason != nil:
		reason = HoldPassedOn
	case !inInbox(after) || c.Effects.CloseRequest != nil || c.Effects.OpenRequest != nil || !sameTime(before.AttentionAt, after.AttentionAt):
		reason = HoldItemEnded
	default:
		return nil
	}
	_, err := t.endOpenHold(ctx, row.ID, reason)
	return err
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// EndFinishedHolds ends each open hold whose awaited task is done or canceled,
// each in its own transaction. A canceled one leaves a comment. The server
// calls it after a task ended and in every tick, which catches a hold that was
// set while the other task ended.
func (s *Service) EndFinishedHolds(ctx context.Context) error {
	holds, err := sqlcgen.New(s.pool).ListFinishedHolds(ctx)
	if err != nil {
		return fmt.Errorf("list the finished holds: %w", err)
	}
	var errs []error
	for _, h := range holds {
		if err := s.Do(ctx, func(tx *Tx) error { return tx.endFinishedHold(ctx, h.ID, h.TaskID) }); err != nil {
			// One hold that cannot end does not hold up the others.
			s.logger.ErrorContext(ctx, "end a hold", slog.String("task_id", h.TaskID.String()), slog.Any("error", err))
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (t *Tx) endFinishedHold(ctx context.Context, holdID, taskID uuid.UUID) error {
	row, err := t.lockForHold(ctx, taskID)
	if err != nil {
		return err
	}
	// Under the lock: the hold may have ended, and another one begun.
	open, err := t.q.GetOpenHoldID(ctx, taskID)
	if db.IsNoRows(err) || (err == nil && open != holdID) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the hold: %w", err)
	}
	h, err := t.q.GetHold(ctx, holdID)
	if err != nil || h.UntilTaskID == nil {
		return err
	}
	awaited, err := t.q.GetTask(ctx, *h.UntilTaskID)
	if err != nil {
		return fmt.Errorf("read the awaited task: %w", err)
	}
	reason := HoldTaskDone
	switch awaited.State {
	case StateDone:
	case StateCanceled:
		reason = HoldTaskCanceled
	default:
		return nil // It was reopened meanwhile.
	}
	if _, err := t.endOpenHold(ctx, taskID, reason); err != nil {
		return err
	}
	if reason == HoldTaskCanceled {
		body := fmt.Sprintf("#%d", awaited.Number)
		if err := t.SystemComment(ctx, row.ID, row.ProjectID, CodeHoldTaskCanceled, body); err != nil {
			return err
		}
	}
	t.publishHold(row.ID, row.ProjectID)
	return nil
}
