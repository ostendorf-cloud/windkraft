// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

// A deleted runner is marked, not removed: sessions, checks and finished tasks
// keep referring to its row. Everything that starts work on a runner holds it
// first (holdRunner), and the delete locks in the same order, the runner before
// the tasks.

// DeleteRunner deletes a runner. It refuses a runner that a managed host holds,
// that is enabled, that has a live run or that is the only allowed runner of a
// project. discardUnpushed confirms that commits of its tasks may be lost.
// The caller ends the connection of the runner.
func (s *Service) DeleteRunner(ctx context.Context, id uuid.UUID, discardUnpushed bool) error {
	return s.Do(ctx, func(tx *Tx) error {
		if err := tx.q.LockRunnerDeletes(ctx); err != nil {
			return fmt.Errorf("lock the deletes: %w", err)
		}
		return tx.deleteRunner(ctx, id, runnerDelete{discardUnpushed: discardUnpushed})
	})
}

// DeleteHostRunner deletes the runner of a managed host and takes it from the
// host, whether it is enabled or not. The removal warned about unpushed commits
// before it started, so it asks no more. workSaved says that the removal proved
// the work of every task to be on the remote: then no task lost a commit,
// however its last run ended. It returns nil without a runner.
func (s *Service) DeleteHostRunner(ctx context.Context, hostID uuid.UUID, workSaved bool) (*uuid.UUID, error) {
	var deleted *uuid.UUID
	err := s.Do(ctx, func(tx *Tx) error {
		if err := tx.q.LockRunnerDeletes(ctx); err != nil {
			return fmt.Errorf("lock the deletes: %w", err)
		}
		id, err := tx.q.GetHostRunnerID(ctx, hostID)
		if err != nil {
			return fmt.Errorf("get host runner: %w", err)
		}
		if id == nil {
			return nil
		}
		if err := tx.q.SetHostRunner(ctx, sqlcgen.SetHostRunnerParams{ID: hostID, RunnerID: nil}); err != nil {
			return fmt.Errorf("clear host runner: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindHost, ID: hostID})
		if err := tx.deleteRunner(ctx, *id, runnerDelete{discardUnpushed: true, ofHost: true, workSaved: workSaved}); err != nil && !errors.Is(err, problem.ErrNotFound) {
			return err
		}
		deleted = id
		return nil
	})
	if err != nil {
		return nil, err
	}
	return deleted, nil
}

// refuse is a refusal of a delete. The sentence says what to do first.
func refuse(sentence string) error { return problem.InvalidState(sentence) }

// CheckNotOnlyRunner refuses when a project, archived or not, allows no other
// runner: an empty list would allow every runner.
func CheckNotOnlyRunner(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) error {
	names, err := q.ListProjectsOnlyOnRunner(ctx, id)
	if err != nil {
		return fmt.Errorf("list projects of the runner: %w", err)
	}
	if len(names) == 0 {
		return nil
	}
	return refuse("The runner is the only allowed runner of these projects: " + strings.Join(names, ", ") +
		". Change their list of runners first.")
}

// commitsAtRisk tells whether the newest run of a task may have left commits on
// its runner only: a runner pushes before it reports a valid result.
func commitsAtRisk(lastRunState string) bool {
	return lastRunState != "" && lastRunState != "succeeded"
}

// runnerDelete is how a runner is deleted.
type runnerDelete struct {
	// discardUnpushed skips the question about commits that may be lost.
	discardUnpushed bool
	// ofHost deletes the runner of a managed host, also while it is enabled.
	ofHost bool
	// workSaved says that no task has unpushed commits on the runner.
	workSaved bool
}

func (t *Tx) deleteRunner(ctx context.Context, id uuid.UUID, how runnerDelete) error {
	q := t.q
	runner, err := q.LockRunnerForDelete(ctx, id)
	if db.IsNoRows(err) {
		return problem.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock runner: %w", err)
	}
	if !how.ofHost {
		hosts, err := q.CountHostsOfRunner(ctx, id)
		if err != nil {
			return fmt.Errorf("count hosts of the runner: %w", err)
		}
		if hosts > 0 {
			return refuse("A managed host holds the runner. Use Remove runner of the host, " +
				"or delete the host record when the machine cannot be reached.")
		}
		if runner.Enabled {
			return refuse("The runner is not paused. Pause it first.")
		}
	}
	live, err := q.ListLiveRunsOfRunner(ctx, id)
	if err != nil {
		return fmt.Errorf("list live runs: %w", err)
	}
	if len(live) > 0 {
		return refuse("A run is starting or running on the runner. Wait for it or stop it first.")
	}
	if err := CheckNotOnlyRunner(ctx, q, id); err != nil {
		return err
	}
	tasks, err := q.ListUnfinishedTasksOfRunner(ctx, id)
	if err != nil {
		return fmt.Errorf("list tasks of the runner: %w", err)
	}
	if !how.discardUnpushed {
		var atRisk []gen.ProblemTask
		for _, task := range tasks {
			if commitsAtRisk(task.LastRunState) {
				atRisk = append(atRisk, gen.ProblemTask{Id: task.ID, Number: int(task.Number), Title: task.Title})
			}
		}
		if len(atRisk) > 0 {
			return problem.CommitsMayBeLost(atRisk)
		}
	}
	for _, task := range tasks {
		if _, err := t.Transition(ctx, task.ID, Command{
			Kind: CmdRunnerDeleted, RunnerID: &id, ReadAccess: runner.ReadAccess,
			CommitsAtRisk: !how.workSaved && commitsAtRisk(task.LastRunState),
		}); err != nil {
			return fmt.Errorf("release task %d: %w", task.Number, err)
		}
	}

	sessions, err := q.EndSessionsOfRunner(ctx, id)
	if err != nil {
		return fmt.Errorf("end sessions: %w", err)
	}
	for _, se := range sessions {
		t.Publish(events.Event{Kind: events.KindSession, ID: se.ID, TaskID: se.TaskID})
	}
	projects, err := q.DeleteRunnerFromProjects(ctx, id)
	if err != nil {
		return fmt.Errorf("delete the runner from the projects: %w", err)
	}
	for _, p := range projects {
		t.Publish(events.Event{Kind: events.KindProject, ID: p, ProjectID: &p})
	}
	if err := q.DeleteRunnerCapacities(ctx, sqlcgen.DeleteRunnerCapacitiesParams{RunnerID: id, Keep: []string{}}); err != nil {
		return fmt.Errorf("delete runner capacities: %w", err)
	}
	// The token of the runner is replaced by one that is dropped here.
	_, hash, err := token.Generate()
	if err != nil {
		return fmt.Errorf("make runner token: %w", err)
	}
	if err := q.MarkRunnerDeleted(ctx, sqlcgen.MarkRunnerDeletedParams{ID: id, TokenHash: hash}); err != nil {
		return fmt.Errorf("mark runner deleted: %w", err)
	}
	t.Publish(events.Event{Kind: events.KindRunner, ID: id})
	t.After(func(context.Context) { t.s.Wake() })
	return nil
}

// repairRunners releases the unfinished tasks that still point to a deleted
// runner, for example after a rebind that ran while the runner was deleted.
func (t *tick) repairRunners(ctx context.Context, q *sqlcgen.Queries) error {
	rows, err := q.ListTasksOfDeletedRunners(ctx, batch)
	if err != nil {
		return fmt.Errorf("list tasks of deleted runners: %w", err)
	}
	var errs []error
	for _, r := range rows {
		if _, err := t.s.Apply(ctx, r.ID, Command{
			Kind: CmdRunnerDeleted, RunnerID: &r.RunnerID, ReadAccess: r.ReadAccess, CommitsAtRisk: commitsAtRisk(r.LastRunState),
		}); err != nil && !isInvalidState(err) {
			errs = append(errs, fmt.Errorf("release task %s: %w", r.ID, err))
		}
	}
	return errors.Join(errs...)
}

// holdRunner keeps the runner from being deleted or disabled until the
// transaction ends. It is the first statement of everything that starts work on
// a runner, and answers errSkip when the runner takes none. It reads the runner
// again: a tick may have loaded it before a refusal made it not ready.
func holdRunner(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) error {
	_, err := shareRunner(ctx, q, id)
	return err
}

// holdRunnerForRun is holdRunner for the start of an agent run. It also answers
// errSkip while the hold-off after a refusal lasts. A check opens in that time.
func holdRunnerForRun(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, now time.Time) error {
	runner, err := shareRunner(ctx, q, id)
	if err == nil && runner.RefusedUntil != nil && runner.RefusedUntil.After(now) {
		return errSkip
	}
	return err
}

// holdCapacity rechecks the login chosen by the tick and holds it through
// commit. Lock the work item first, as completion does when it signs out
// a rejected login.
func holdCapacity(ctx context.Context, q *sqlcgen.Queries, runnerID uuid.UUID, choice startChoice) error {
	c, err := q.ShareRunnerCapacity(ctx, sqlcgen.ShareRunnerCapacityParams{
		RunnerID: runnerID, AgentType: choice.agentType, Account: choice.account, Login: choice.login,
	})
	if db.IsNoRows(err) {
		return errSkip
	}
	if err != nil {
		return fmt.Errorf("lock the runner capacity: %w", err)
	}
	if c.Slots <= 0 || c.SignInState == SignedOut ||
		(c.Billing != BillingSubscription && c.Billing != BillingAPI) ||
		signInKindMismatch(c.Billing, c.SignInState, deref(c.SignInKind)) {
		return errSkip
	}
	return nil
}

// skipRefusedProject answers errSkip while the runner gets no run of the
// project. It reads again: a tick may have loaded the runner before the refusal.
func skipRefusedProject(ctx context.Context, q *sqlcgen.Queries, runnerID, projectID uuid.UUID, now time.Time) error {
	refused, err := q.IsRunnerProjectRefused(ctx, sqlcgen.IsRunnerProjectRefusedParams{RunnerID: runnerID, ProjectID: projectID, Now: now})
	if err != nil {
		return fmt.Errorf("look up the refusals of the runner: %w", err)
	}
	if refused {
		return errSkip
	}
	return nil
}

// holdUnpaused keeps the scheduler from being paused until the transaction ends,
// and answers errSkip when it is paused. Whoever paused it knows after the answer
// that nothing new starts. Take it after the runner and before the task.
func holdUnpaused(ctx context.Context, q *sqlcgen.Queries) (sqlcgen.Setting, error) {
	settings, err := q.GetSettingsForShare(ctx)
	if err != nil {
		return settings, fmt.Errorf("hold the settings: %w", err)
	}
	if settings.SchedulerPaused {
		return settings, errSkip
	}
	return settings, nil
}

// holdSettings refreshes the defaults used for the dispatch snapshot.
// Like holdUnpaused, it skips a paused scheduler. It also answers
// errSkip when a setting the choice of the tick depends on is another one now.
func holdSettings(ctx context.Context, q *sqlcgen.Queries, seen *sqlcgen.Setting) error {
	now, err := holdUnpaused(ctx, q)
	if err != nil {
		return err
	}
	if now.IndependentFamily != seen.IndependentFamily || !bytes.Equal(now.DefaultRun, seen.DefaultRun) {
		return errSkip
	}
	*seen = now
	return nil
}

// holdAllowed keeps the list of runners of the project as it is until the
// transaction ends, and answers errSkip when the runner is not on it.
func holdAllowed(ctx context.Context, q *sqlcgen.Queries, project, runner uuid.UUID) error {
	if _, err := q.GetProjectForShareTask(ctx, project); err != nil {
		return fmt.Errorf("lock project: %w", err)
	}
	allowed, err := q.ListProjectRunners(ctx, []uuid.UUID{project})
	if err != nil {
		return fmt.Errorf("list project runners: %w", err)
	}
	if len(allowed) > 0 && !slices.ContainsFunc(allowed, func(r sqlcgen.ListProjectRunnersRow) bool { return r.RunnerID == runner }) {
		return errSkip
	}
	return nil
}

func shareRunner(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (sqlcgen.ShareRunnerRow, error) {
	runner, err := q.ShareRunner(ctx, id)
	if db.IsNoRows(err) || (err == nil && (!runner.TakesWork || runner.NotReadySince != nil)) {
		return runner, errSkip
	}
	if err != nil {
		return runner, fmt.Errorf("hold runner: %w", err)
	}
	return runner, nil
}
