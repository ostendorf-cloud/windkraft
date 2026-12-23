// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
)

// CodeSecretCaught is the code of the system comment about a caught secret.
const CodeSecretCaught = "secret_caught"

// The sources of a caught secret, as the frame of the runner names them.
const (
	sourceGitHubLogin = "github_login"
	sourceRunnerToken = "runner_token"
	sourceRunToken    = "run_token"
	sourceVariable    = "variable"
)

// SecretCaught writes the comment on the task of the run, puts an item into the
// inbox and tells a person which login to replace. The token of a run ends with
// the run, so it needs no item and no notification: nobody has anything to do. A
// run of a chat, of the sorting or of a round of opinions has no task, and gets
// no comment. The state of the task does not change.
func (r *ReportsHandler) SecretCaught(ctx context.Context, runnerID, runID uuid.UUID, caught SecretCatch) error {
	s := r.s
	return s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		// The lock of the run makes a repeated report wait, so it sees the first.
		run, err := q.GetRunForUpdate(ctx, runID)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock run: %w", err)
		}
		if run.RunnerID != runnerID {
			return nil
		}
		runner, err := q.GetRunnerName(ctx, runnerID)
		if err != nil {
			return fmt.Errorf("load the runner: %w", err)
		}
		n := Notification{
			Kind: NotifyNeedsPerson, Reason: ReasonSecretCaught, Audience: gen.AttentionAudiencePerson, Level: LevelUrgent, OccurredAt: s.now(),
			Secret: &CaughtSecret{Source: caught.Source, Name: caught.Name, Runner: runner, RunID: runID},
		}
		var row sqlcgen.Task
		if run.TaskID != nil {
			if row, _, _, err = tx.Snapshot(ctx, *run.TaskID, true); err != nil {
				return err
			}
		}
		// Before the early returns: the item does not depend on the comment or on a notifier.
		if err := tx.catchItem(ctx, run.TaskID, row.ProjectID, runnerID, runID, caught); err != nil {
			return err
		}
		if run.TaskID != nil {
			taskID := *run.TaskID
			body := secretText(caught, runner)
			exists, err := q.SecretCommentExists(ctx, sqlcgen.SecretCommentExistsParams{RunID: &runID, Body: body})
			if err != nil {
				return fmt.Errorf("look for the comment: %w", err)
			}
			if exists {
				return nil
			}
			code := CodeSecretCaught
			comment, err := q.InsertComment(ctx, sqlcgen.InsertCommentParams{
				TaskID: taskID, Kind: "system", Code: &code, StepKey: &run.StepKey, RunID: &runID, Body: body,
			})
			if err != nil {
				return fmt.Errorf("insert comment: %w", err)
			}
			tx.Publish(events.Event{Kind: events.KindComment, ID: comment.ID, TaskID: &taskID, ProjectID: &row.ProjectID})
			n.TaskID, n.ProjectID, n.TaskNumber, n.Title = taskID, row.ProjectID, row.Number, cutTitle(row.Title)
		}
		if caught.Source == sourceRunToken || s.notify == nil {
			return nil
		}
		if run.TaskID == nil {
			exists, err := q.SecretNotificationExists(ctx, sqlcgen.SecretNotificationExistsParams{RunID: runID.String(), Source: caught.Source, Name: caught.Name})
			if err != nil {
				return fmt.Errorf("look for the notification: %w", err)
			}
			if exists {
				return nil
			}
		}
		if err := s.notify.Notify(ctx, q, n); err != nil {
			return fmt.Errorf("store the notification: %w", err)
		}
		notifier := s.notify
		tx.After(func(context.Context) { notifier.Wake() })
		return nil
	})
}

// catchItem keeps the catch in the inbox until a person closes it.
func (tx *Tx) catchItem(ctx context.Context, taskID *uuid.UUID, projectID, runnerID, runID uuid.UUID, caught SecretCatch) error {
	if caught.Source == sourceRunToken {
		return nil
	}
	id, err := tx.Queries().InsertCaughtSecret(ctx, sqlcgen.InsertCaughtSecretParams{
		Source: caught.Source, Name: caught.Name, RunnerID: runnerID, RunID: runID, TaskID: taskID, CaughtAt: tx.s.now(),
	})
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("insert the caught secret: %w", err)
	}
	e := events.Event{Kind: events.KindInbox, ID: id, TaskID: taskID}
	if taskID != nil {
		e.ProjectID = &projectID
	}
	tx.Publish(e)
	return nil
}

// secretText is the body of the comment about a caught secret.
func secretText(c SecretCatch, runner string) string {
	place := map[string]string{
		"output": "the terminal output", "result": "the result", "error": "an error text",
		"commit": "a commit of the branch, which was not pushed",
	}[c.Place]
	switch c.Source {
	case sourceGitHubLogin:
		return fmt.Sprintf("The GitHub login of the runner %s was in %s. Replace it.", runner, place)
	case sourceRunnerToken:
		return fmt.Sprintf("The token of the runner %s was in %s. Replace it.", runner, place)
	case sourceRunToken:
		return fmt.Sprintf("The read token of the run was in %s. It ends with the run, so nothing has to be replaced.", place)
	case sourceVariable:
		return fmt.Sprintf("The value of the variable %s of the runner %s was in %s. Replace it.", c.Name, runner, place)
	default:
		return fmt.Sprintf("Something that looks like a %s was in %s on the runner %s. windkraft does not know the login. Replace it if it is real.", c.Name, place, runner)
	}
}
