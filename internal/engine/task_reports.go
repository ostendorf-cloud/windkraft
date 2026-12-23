// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// Every function here runs under the lock of LockReports. A transaction that
// also changes dependencies takes that lock first.

// closesAsDuplicate reports whether an outcome of the step closes the task as a
// duplicate, so that its result must name the original.
func closesAsDuplicate(step gen.Step, outcome string) bool {
	return step.Type == gen.StepTypeAgent && outcome == workflow.DuplicateOutcome && outcomeTo(step, outcome) == "canceled"
}

// findOriginal returns the task a report of reporter counts on: the named one,
// or the original of a closed duplicate. refused says why there is none.
func findOriginal(ctx context.Context, q *sqlcgen.Queries, reporter sqlcgen.Task, number int) (original sqlcgen.Task, refused string, err error) {
	named, err := q.GetTaskByNumber(ctx, int64(number))
	if db.IsNoRows(err) {
		return original, "the task does not exist.", nil
	}
	if err != nil {
		return original, "", fmt.Errorf("look up the reported task: %w", err)
	}
	id := named.ID
	switch first, err := q.GetOriginalOfDuplicate(ctx, id); {
	case err == nil:
		id = first
	case !db.IsNoRows(err):
		return original, "", fmt.Errorf("look up the original: %w", err)
	}
	if id == reporter.ID {
		return original, "it is the task itself.", nil
	}
	takes, err := q.TaskTakesReports(ctx, id)
	if err != nil {
		return original, "", fmt.Errorf("check whether the task takes repeats: %w", err)
	}
	if !takes {
		return original, "the task takes no repeats: it is released or its project is archived.", nil
	}
	if original, err = q.GetTask(ctx, id); err != nil {
		return original, "", fmt.Errorf("load the original: %w", err)
	}
	return original, "", nil
}

// originalOfDuplicate returns the original a result with the outcome duplicate
// names. A result whose duplicate_of cannot be recorded is invalid.
func originalOfDuplicate(ctx context.Context, q *sqlcgen.Queries, task sqlcgen.Task, res gen.AgentResult) (*sqlcgen.Task, error) {
	if res.DuplicateOf == nil {
		return nil, &errInvalidResult{"The outcome duplicate needs duplicate_of with the number of the original."}
	}
	if err := q.LockReports(ctx); err != nil {
		return nil, fmt.Errorf("lock the reports: %w", err)
	}
	original, refused, err := findOriginal(ctx, q, task, res.DuplicateOf.TaskNumber)
	if err != nil {
		return nil, err
	}
	if refused != "" {
		return nil, &errInvalidResult{fmt.Sprintf("duplicate_of names #%d: %s", res.DuplicateOf.TaskNumber, refused)}
	}
	return &original, nil
}

// recordReport counts reporter on the original and writes the facts it brought
// there as a comment.
func recordReport(ctx context.Context, tx *Tx, reporter, original sqlcgen.Task, facts string, duplicate bool) error {
	q := tx.Queries()
	if err := q.UpsertReport(ctx, sqlcgen.UpsertReportParams{TaskID: original.ID, ReporterID: reporter.ID, Duplicate: duplicate}); err != nil {
		return fmt.Errorf("record the report: %w", err)
	}
	code := CodeReportedAgain
	c, err := q.InsertComment(ctx, sqlcgen.InsertCommentParams{
		TaskID: original.ID, Kind: "system", Code: &code, Body: withFacts(reference(reporter), facts),
	})
	if err != nil {
		return fmt.Errorf("insert the reported facts: %w", err)
	}
	pid, tid := original.ProjectID, original.ID
	tx.Publish(events.Event{Kind: events.KindComment, ID: c.ID, TaskID: &tid, ProjectID: &pid})
	tx.reportsChanged(original)
	return nil
}

// reportsChanged publishes a task whose count changed, also for the inbox when
// the task stands there.
func (t *Tx) reportsChanged(row sqlcgen.Task) {
	t.TaskChanged(row)
	if inInbox(fromRow(row)) {
		pid, tid := row.ProjectID, row.ID
		t.Publish(events.Event{Kind: events.KindInbox, ID: tid, TaskID: &tid, ProjectID: &pid})
	}
}

// reference names a task in a note.
func reference(t sqlcgen.Task) string { return fmt.Sprintf("#%d: %s", t.Number, t.Title) }

// withFacts puts the facts of a report after the line that names its task.
func withFacts(line, facts string) string {
	if facts = strings.TrimSpace(facts); facts != "" {
		line += "\n\n" + facts
	}
	return bound(line)
}

func factsOf(r gen.TaskReport) string { return deref(r.Facts) }

// reportAgain records the tasks a result found again. An entry that cannot be
// recorded leaves a note with its facts, and the result still counts.
func (r *ReportsHandler) reportAgain(ctx context.Context, tx *Tx, task sqlcgen.Task, step gen.Step, reports []gen.TaskReport) error {
	q := tx.Queries()
	for _, report := range reports {
		original, refused, err := findOriginal(ctx, q, task, report.TaskNumber)
		if err != nil {
			return err
		}
		if refused != "" {
			body := withFacts(fmt.Sprintf("#%d: %s", report.TaskNumber, refused), factsOf(report))
			if err := r.note(ctx, tx, task, step, CodeReportIgnored, body); err != nil {
				return err
			}
			continue
		}
		if err := recordReport(ctx, tx, task, original, factsOf(report), false); err != nil {
			return err
		}
		if err := r.note(ctx, tx, task, step, CodeReportAdded, reference(original)); err != nil {
			return err
		}
	}
	return nil
}

// keptOpen says why a task must not close as a duplicate by itself, because
// that would stop other work or hide existing work. It is empty when it closes.
func keptOpen(ctx context.Context, q *sqlcgen.Queries, task sqlcgen.Task, pullRequest *string, pushed bool) (string, error) {
	waiting, err := q.HasWaitingDependents(ctx, task.ID)
	if err != nil {
		return "", fmt.Errorf("list the dependents: %w", err)
	}
	switch {
	case waiting:
		return "Other tasks wait for this one.", nil
	case task.PullRequestUrl != nil || pullRequest != nil:
		return "The task has a pull request.", nil
	case pushed:
		return "The branch of the task is pushed.", nil
	}
	return "", nil
}

// closeAsDuplicate records the task as a duplicate of the original. The reports
// the task had collected move to the original with their facts, so no chain of
// duplicates forms.
func (r *ReportsHandler) closeAsDuplicate(ctx context.Context, tx *Tx, task, original sqlcgen.Task, step gen.Step, facts string) error {
	q := tx.Queries()
	if err := q.CopyReports(ctx, sqlcgen.CopyReportsParams{FromID: task.ID, ToID: original.ID}); err != nil {
		return fmt.Errorf("move the reports: %w", err)
	}
	moved, err := q.DeleteReportsOfTask(ctx, task.ID)
	if err != nil {
		return fmt.Errorf("move the reports: %w", err)
	}
	reporters := make([]uuid.UUID, 0, len(moved))
	duplicates := []uuid.UUID{}
	for _, m := range moved {
		reporters = append(reporters, m.ReporterID)
		if m.Duplicate {
			duplicates = append(duplicates, m.ReporterID)
		}
	}
	if err := q.MarkDuplicates(ctx, sqlcgen.MarkDuplicatesParams{TaskID: original.ID, ReporterIds: duplicates}); err != nil {
		return fmt.Errorf("move the duplicates: %w", err)
	}
	if err := q.MoveReportComments(ctx, sqlcgen.MoveReportCommentsParams{FromID: task.ID, ToID: original.ID}); err != nil {
		return fmt.Errorf("move the facts: %w", err)
	}
	// Their pages link to the original now.
	if err := tx.publishTasks(ctx, reporters); err != nil {
		return err
	}
	if err := recordReport(ctx, tx, task, original, facts, true); err != nil {
		return err
	}
	return r.note(ctx, tx, task, step, CodeClosedAsDuplicate, reference(original))
}

var errArchived = problem.InvalidState("The project of the task is archived")

// Reopen starts a canceled task again. A duplicate loses its link, so the
// count of the original drops. person is the login of who asked.
func (t *Tx) Reopen(ctx context.Context, taskID uuid.UUID, person string, userID *uuid.UUID) error {
	row, snap, steps, err := t.Snapshot(ctx, taskID, true)
	if err != nil {
		return err
	}
	// The share lock keeps the project from being archived in between.
	project, err := t.q.GetProjectForShareTask(ctx, row.ProjectID)
	if err != nil {
		return fmt.Errorf("lock project: %w", err)
	}
	if _, err := t.TransitionFrom(ctx, row, snap, steps, Command{Kind: CmdReopen, Person: person, UserID: userID}); err != nil {
		return err
	}
	// After the transition, so that a task in another state is told that first.
	// An error rolls the transition back.
	if project.Archived {
		return errArchived
	}
	if err := t.q.LockReports(ctx); err != nil {
		return fmt.Errorf("lock the reports: %w", err)
	}
	original, err := t.q.DeleteDuplicateLink(ctx, row.ID)
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("remove the duplicate link: %w", err)
	}
	first, err := t.q.GetTask(ctx, original)
	if err != nil {
		return fmt.Errorf("load the original: %w", err)
	}
	t.reportsChanged(first)
	return nil
}
