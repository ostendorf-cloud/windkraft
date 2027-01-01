// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// ReportsHandler implements Reports on a Service.
type ReportsHandler struct{ s *Service }

var _ Reports = (*ReportsHandler)(nil)

// Reports returns what the hub calls with the news of the runners.
func (s *Service) Reports() *ReportsHandler { return &ReportsHandler{s: s} }

// commitID is the form of a commit ID, with SHA-1 or SHA-256.
var commitID = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// maxDetail bounds the text of a failure or a check detail that becomes a comment.
const maxDetail = 20000

func bound(s string) string {
	s = strings.ReplaceAll(s, "\x00", "") // The database cannot store a NUL.
	if len(s) <= maxDetail {
		return s
	}
	cut := maxDetail
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut]
}

// RunnerConnected reconciles the hello of a runner with what the server
// believes: a live run the runner does not list is lost (an interruption of a
// task), a run the runner lists and the server no longer wants is stopped, a
// pending check the runner does not list is sent again and the workspace of a
// finished, canceled or rebound task is cleaned up. A runner the scheduler moved
// a task away from keeps the workspace until the task is done or canceled. A
// pending clean-up is skipped while the task is open and the runner either has
// it bound or keeps its workspace.
func (r *ReportsHandler) RunnerConnected(ctx context.Context, runnerID uuid.UUID, hello Hello) (Reconcile, error) {
	s := r.s
	q := sqlcgen.New(s.pool)
	var out Reconcile

	// Runs the server believes live and the runner does not know.
	live, err := q.ListLiveRunsOfRunner(ctx, runnerID)
	if err != nil {
		return out, fmt.Errorf("list live runs: %w", err)
	}
	known := append(slices.Clone(hello.LiveRuns), hello.FinishedRuns...)
	for _, run := range live {
		if !slices.Contains(known, run.ID) {
			if err := s.LoseRun(ctx, run.ID, "The runner did not report the run after it connected.", LossNotReported); err != nil {
				return out, err
			}
			out.LostRuns = append(out.LostRuns, run.ID)
		}
	}

	// Runs the runner has and the server no longer wants.
	for _, id := range hello.LiveRuns {
		run, err := q.GetRunRunner(ctx, id)
		if db.IsNoRows(err) || (err == nil && run.State != "starting" && run.State != "running") {
			out.StopRuns = append(out.StopRuns, id)
			continue
		}
		if err != nil {
			return out, fmt.Errorf("look up run: %w", err)
		}
	}

	// Pending checks the runner does not list are sent again. A check that was
	// never sent waits for sendChecks, which looks at the pauses.
	// sendChecks may have sent one on the old connection and not marked it yet.
	// It holds the runner until then, so lock the runner before the list is read.
	// A deleted runner has no row and nothing to wait for.
	if _, err := q.GetRunnerEnabled(ctx, runnerID); err != nil && !db.IsNoRows(err) {
		return out, fmt.Errorf("wait for a check on its way: %w", err)
	}
	checks, err := q.ListPendingChecksOfRunner(ctx, runnerID)
	if err != nil {
		return out, fmt.Errorf("list pending checks: %w", err)
	}
	for _, c := range checks {
		if slices.Contains(hello.Checks, c.ID) {
			continue
		}
		out.ResendChecks = append(out.ResendChecks, CheckStart{
			CheckID: c.ID, TaskID: c.TaskID, Action: c.Action, RepositoryURL: c.RepositoryUrl,
			PullRequestURL: deref(c.PullRequestUrl), TimeoutSeconds: int(c.TimeoutSeconds), Lease: c.Lease,
		})
		if err := q.MarkCheckSent(ctx, c.ID); err != nil {
			return out, fmt.Errorf("mark check sent: %w", err)
		}
	}

	// Workspaces of tasks that are over, or that another runner has now and this
	// one does not keep.
	if len(hello.Workspaces) > 0 {
		tasks, err := q.ListTasksWithWorkspaceOnRunner(ctx, sqlcgen.ListTasksWithWorkspaceOnRunnerParams{RunnerID: runnerID, Ids: hello.Workspaces})
		if err != nil {
			return out, fmt.Errorf("list workspaces: %w", err)
		}
		for _, t := range tasks {
			over := t.State == StateDone || t.State == StateCanceled
			elsewhere := t.RunnerID == nil || *t.RunnerID != runnerID
			if over || (elsewhere && (!t.Kept || t.CheckPushed) && t.State != StateNew && t.State != StateBacklog) {
				out.CleanupTasks = append(out.CleanupTasks, CleanupTask{TaskID: t.ID, TaskNumber: t.Number, Branch: t.Branch, KeepUnpushed: !over && t.CheckPushed})
			}
		}
	}

	// A task that came back to this runner, or that the runner keeps, keeps its
	// workspace: a clean-up from before may delete commits that are not pushed.
	if len(hello.PendingCleanups) > 0 {
		tasks, err := q.ListTasksWithWorkspaceOnRunner(ctx, sqlcgen.ListTasksWithWorkspaceOnRunnerParams{RunnerID: runnerID, Ids: hello.PendingCleanups})
		if err != nil {
			return out, fmt.Errorf("list tasks with a pending clean-up: %w", err)
		}
		for _, t := range tasks {
			bound := t.RunnerID != nil && *t.RunnerID == runnerID
			if t.State != StateDone && t.State != StateCanceled && (bound || (t.Kept && !t.CheckPushed)) {
				out.SkipCleanups = append(out.SkipCleanups, t.ID)
			}
		}
	}
	s.Wake()
	return out, nil
}

// RunnerDisconnected notes that a connection ended. The scheduler decides what
// the loss means after the runner stayed away long enough.
func (r *ReportsHandler) RunnerDisconnected(ctx context.Context, runnerID uuid.UUID) {
	r.s.logger.DebugContext(ctx, "runner disconnected", "runner_id", runnerID)
}

// RunStarted marks a run as running. A repeated call changes nothing, and so
// does a frame with a lease lower than the lease of the task: the run was
// replaced.
func (r *ReportsHandler) RunStarted(ctx context.Context, runID uuid.UUID, lease int64) error {
	return r.s.Do(ctx, func(tx *Tx) error {
		held, err := tx.Queries().GetRunTaskLease(ctx, runID)
		// A turn of the orchestrator and an old run of a chat or a sorting have no task.
		if err != nil && !db.IsNoRows(err) {
			return fmt.Errorf("look up the lease: %w", err)
		}
		if err == nil && lease < held.Lease {
			r.s.logger.InfoContext(ctx, "dropped a started frame with an old lease", "run_id", runID, "task_id", held.TaskID, "lease", lease, "task_lease", held.Lease)
			return nil
		}
		if err := tx.Queries().MarkRunRunning(ctx, runID); err != nil {
			return fmt.Errorf("mark run running: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindRun, ID: runID})
		return nil
	})
}

// RunRefused ends a run the runner refused to start. The run is lost and
// counts no failure and the task waits again. When no run of the task ever
// started and the runner gives its agents read access, the task is unbound, so
// another runner may take it. Without read access it stays bound, because an
// automatic move never widens read access. The runner gets no run for
// RefusalHoldOff, or until it connects again. When the check of the repository
// failed it gets none of the project of the run for that time, and other
// projects go on. With an error of the host it gets no run until it reports
// that its check passed.
func (r *ReportsHandler) RunRefused(ctx context.Context, runnerID, runID uuid.UUID, refusal Refusal) (bool, error) {
	s := r.s
	accepted := false
	err := s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		run, err := q.GetRunForUpdate(ctx, runID)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock run: %w", err)
		}
		if run.RunnerID != runnerID || run.State != "starting" {
			return nil // Not this runner's, or handled already.
		}
		accepted = true
		reason := bound(refusal.Reason)
		s.logger.WarnContext(ctx, "runner refused a run", "runner_id", runnerID, "run_id", runID, "reason", reason)
		detail := "Refused by the runner: " + reason
		// Locks in the order of a start and of a cancellation: the runner, the
		// round, the job and then the session.
		if refusal.Host != nil {
			if err := s.setNotReady(ctx, tx, runnerID, *refusal.Host, reason); err != nil {
				return err
			}
		} else if err := s.holdOff(ctx, q, runnerID, runID, reason, refusal.Repository); err != nil {
			return err
		}
		if run.OpinionJobID != nil {
			if _, _, err := lockOpinion(ctx, q, *run.OpinionJobID); err != nil {
				return err
			}
		}
		if run.UsageReviewID != nil {
			if _, _, err := lockUsageReviewOfRun(ctx, q, runID); err != nil {
				return err
			}
		}
		if err := tx.endRun(ctx, sqlcgen.EndRunParams{ID: runID, State: "lost", FailureDetail: &detail}); err != nil {
			return err
		}
		if err := q.EndSessionOfRunIfUnstarted(ctx, runID); err != nil {
			return fmt.Errorf("end session: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindRunner, ID: runnerID})
		if run.OrchestratorTurnID != nil {
			return s.requeueOfRun(ctx, tx, run.ID, detail)
		}
		if run.MessageID != nil || run.InitiativeID != nil {
			return tx.endOldRun(ctx, run, "lost", detail)
		}
		if run.OpinionJobID != nil {
			return s.refusedOpinion(ctx, tx, run, detail)
		}
		if run.UsageReviewID != nil {
			return s.refusedUsageReview(ctx, tx, run, detail)
		}
		taskID := *run.TaskID
		started, err := q.TaskHasStartedRun(ctx, run.TaskID)
		if err != nil {
			return fmt.Errorf("look up started runs: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindRun, ID: runID, TaskID: &taskID})
		access, err := unbindAllowed(ctx, q, runnerID)
		if err != nil {
			return err
		}
		row, snap, steps, err := tx.Snapshot(ctx, taskID, true)
		if err != nil {
			return err
		}
		if snap.CurrentRunID == nil || *snap.CurrentRunID != runID {
			return nil
		}
		_, err = tx.TransitionFrom(ctx, row, snap, steps, Command{Kind: CmdRunNotStarted, RunID: &runID, Unbind: !started && access})
		if isInvalidState(err) {
			return nil
		}
		return err
	})
	if err == nil && accepted {
		s.Wake()
	}
	return accepted, err
}

// CleanupFinished is called when a runner answered a cleanup. After a move off
// a full runner the server notes the workspace until that answer: a runner that
// removed it keeps nothing, and one that found work the remote lacks keeps it,
// which a comment on the task says. Every other clean-up leaves no state: the
// hello of a runner lists the workspaces it still has.
func (r *ReportsHandler) CleanupFinished(ctx context.Context, runnerID, taskID uuid.UUID, kept bool) error {
	q := sqlcgen.New(r.s.pool)
	tasks, err := q.ListTasksWithWorkspaceOnRunner(ctx, sqlcgen.ListTasksWithWorkspaceOnRunnerParams{RunnerID: runnerID, Ids: []uuid.UUID{taskID}})
	if err != nil {
		return fmt.Errorf("look up task: %w", err)
	}
	if kept {
		return r.s.keepCheckedWorkspace(ctx, runnerID, taskID)
	}
	for _, t := range tasks {
		if t.RunnerID != nil && *t.RunnerID == runnerID && t.State != StateDone && t.State != StateCanceled {
			// A runner removed the workspace of a task that still works there.
			r.s.logger.WarnContext(ctx, "workspace removed of a task that is bound to the runner", "runner_id", runnerID, "task_id", taskID)
		}
	}
	if err := q.ForgetCheckedWorkspace(ctx, sqlcgen.ForgetCheckedWorkspaceParams{TaskID: taskID, RunnerID: runnerID}); err != nil {
		return fmt.Errorf("forget the removed workspace: %w", err)
	}
	r.s.logger.DebugContext(ctx, "workspace removed", "runner_id", runnerID, "task_id", taskID)
	return nil
}

// keepCheckedWorkspace notes that the runner keeps a workspace it was to remove
// and writes the comment that names it, once. A task that is back on the runner
// works in that workspace, so it gets no comment and nothing stays to check.
func (s *Service) keepCheckedWorkspace(ctx context.Context, runnerID, taskID uuid.UUID) error {
	return s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		// The task before the kept row, in the order of a change of the task.
		row, _, _, err := tx.Snapshot(ctx, taskID, true)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if row.RunnerID != nil && *row.RunnerID == runnerID {
			if err := q.ForgetCheckedWorkspace(ctx, sqlcgen.ForgetCheckedWorkspaceParams{TaskID: taskID, RunnerID: runnerID}); err != nil {
				return fmt.Errorf("forget the check of the workspace: %w", err)
			}
			return nil
		}
		name, err := q.KeepCheckedWorkspace(ctx, sqlcgen.KeepCheckedWorkspaceParams{TaskID: taskID, RunnerID: runnerID})
		if db.IsNoRows(err) {
			return nil // The task is over, or the note is written.
		}
		if err != nil {
			return fmt.Errorf("keep the workspace: %w", err)
		}
		s.logger.InfoContext(ctx, "runner keeps a workspace with work that is not pushed", "runner_id", runnerID, "task_id", taskID)
		return tx.SystemComment(ctx, taskID, row.ProjectID, CodeWorkKept, name)
	})
}

// failure describes why a run did not produce a result.
type failure struct {
	kind       string // the value of runs.failure
	detail     string
	usageLimit bool
}

// RunFinished validates the end of a run and moves the task. A repeated call
// for a run that has ended changes nothing.
//
// It returns an error only for a fault a retry can cure, like a database that
// is down. A result the database refuses (SQLSTATE class 22 or 23) ends the run
// as failed in a new transaction, see refusedByDatabase.
func (r *ReportsHandler) RunFinished(ctx context.Context, runID uuid.UUID, fin RunFinished) error {
	err := r.runFinished(ctx, runID, fin, nil)
	if pg := db.DataOrConstraintError(err); pg != nil {
		// Without pg.Detail and pg.Message: they can quote the result.
		r.s.logger.WarnContext(ctx, "the result of a run could not be stored", "run_id", runID, "sqlstate", pg.Code,
			"constraint", pg.ConstraintName, "table", pg.TableName, "column", pg.ColumnName)
		return r.runFinished(ctx, runID, fin, refusedByDatabase(pg))
	}
	return err
}

// refusedByDatabase says whose fault a refused result is. A value the database
// cannot hold (class 22) or a check refuses comes from the agent. Every other
// rule, like a missing row or a second one, is a fault of the server.
func refusedByDatabase(pg *pgconn.PgError) *failure {
	rule := cmp.Or(pg.ConstraintName, pg.ColumnName, "SQLSTATE "+pg.Code)
	if strings.HasPrefix(pg.Code, "22") || pg.Code == "23514" {
		return &failure{kind: "invalid_result", detail: "The database refused a value of the result (" + rule + ")."}
	}
	return &failure{kind: "runner_error", detail: "The server could not store the result (" + rule + ")."}
}

// runFinished does the work of RunFinished. A forced failure replaces what the
// frame says.
func (r *ReportsHandler) runFinished(ctx context.Context, runID uuid.UUID, report RunFinished, forced *failure) error {
	s := r.s
	return s.withBranchRetry(ctx, func(tx *Tx) error {
		fin := report
		q := tx.Queries()
		run, err := q.GetRunForUpdate(ctx, runID)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock run: %w", err)
		}
		if run.State != "starting" && run.State != "running" {
			return nil // Already handled: the runner repeats the frame until it is confirmed.
		}
		fin.SignedOut = fin.SignedOut && run.AgentType == "codex" && !fin.Stopped && !fin.TimedOut && !fin.Interrupted && !fin.UsageLimit && fin.Result == nil
		if run.OrchestratorTurnID != nil {
			return r.orchestratorFinished(ctx, tx, run, fin, forced)
		}
		if run.MessageID != nil {
			return tx.endOldRun(ctx, run, "stopped", "Nothing sorts a message any more.")
		}
		if run.InitiativeID != nil {
			return tx.endOldRun(ctx, run, "stopped", "The upgrade converted the chat.")
		}
		if run.OpinionJobID != nil {
			return r.opinionFinished(ctx, tx, run, fin, forced)
		}
		if run.UsageReviewID != nil {
			return r.usageReviewFinished(ctx, tx, run, fin, forced)
		}
		if run.TaskID == nil {
			return nil // A session of none of these: nothing to move.
		}

		return r.taskFinished(ctx, tx, run, fin, forced)
	})
}

// runCompletion keeps the owner's transitions inside the locked run transaction.
type runCompletion struct {
	live, stale bool
	obsolete    string
	stopped     func() error
	lost        func(string) error
	signedOut   func() error
	failed      func(*failure) error
	result      func() (string, error)
	succeeded   func() error
}

func (tx *Tx) finishReport(ctx context.Context, run sqlcgen.GetRunForUpdateRow, fin RunFinished, state string, outcome *string, f *failure) error {
	p := sqlcgen.EndRunParams{ID: run.ID, State: state, Outcome: outcome, ExitCode: toInt32(fin.ExitCode)}
	if run.TaskID != nil && run.OpinionJobID == nil && run.OrchestratorTurnID == nil {
		p.MovedTipPushed = fin.MovedTipPushed != nil && *fin.MovedTipPushed
		if state != "lost" {
			p.DiffIdentity = diffIdentity(fin)
		}
	}
	if f != nil {
		p.FailureDetail = &f.detail
		if state == "failed" {
			p.Failure = &f.kind // The schema allows a failure only on a failed run.
		}
	}
	if err := tx.endRun(ctx, p); err != nil {
		return err
	}
	if run.OrchestratorTurnID != nil && state != "stopped" {
		tx.s.countOrchestratorTokens(ctx, tx, run.ID)
	}
	return nil
}

func (r *ReportsHandler) completeRun(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow, fin RunFinished, forced *failure, c runCompletion) error {
	if fin.Stopped && (!c.stale || !c.live) {
		if err := tx.finishReport(ctx, run, fin, "stopped", nil, nil); err != nil || !c.live {
			return err
		}
		return c.stopped()
	}
	if !c.live {
		return tx.finishReport(ctx, run, fin, "stopped", nil, &failure{detail: c.obsolete})
	}
	// A current task whose runner lost the lease would otherwise stay running forever.
	if c.stale || (forced == nil && interrupted(fin)) {
		detail := interruptionDetail(fin)
		if err := tx.finishReport(ctx, run, fin, "lost", nil, &failure{detail: detail}); err != nil {
			return err
		}
		return c.lost(detail)
	}
	if fin.SignedOut && c.signedOut != nil {
		return c.signedOut()
	}
	f := forced
	if f == nil {
		f = classify(fin)
	}
	if f == nil {
		outcome, err := c.result()
		if err == nil {
			if err := tx.finishReport(ctx, run, fin, "succeeded", &outcome, nil); err != nil {
				return err
			}
			return c.succeeded()
		}
		var invalid *errInvalidResult
		var turn *InvalidResult
		switch {
		case errors.As(err, &invalid):
			f = &failure{kind: "invalid_result", detail: invalid.detail}
		case errors.As(err, &turn):
			f = &failure{kind: "invalid_result", detail: turn.Detail}
		default:
			return err
		}
	}
	if err := tx.finishReport(ctx, run, fin, "failed", nil, f); err != nil {
		return err
	}
	if f.usageLimit {
		if err := r.pause(ctx, tx.Queries(), run, fin.UsageLimitUntil); err != nil {
			return err
		}
		tx.Publish(events.Event{Kind: events.KindScheduler})
	}
	return c.failed(f)
}

func (r *ReportsHandler) taskFinished(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow, fin RunFinished, forced *failure) error {
	s, q, runID := r.s, tx.Queries(), run.ID
	taskID := *run.TaskID
	row, snap, steps, err := tx.Snapshot(ctx, taskID, true)
	if err != nil {
		return err
	}
	current := snap.State == StateActive && snap.CurrentRunID != nil && *snap.CurrentRunID == runID
	tx.Publish(events.Event{Kind: events.KindRun, ID: runID, TaskID: &taskID, ProjectID: &row.ProjectID})
	identity := diffIdentity(fin)
	// Only a verified tip or the exact attempt that failed settles a pending push.
	if pending := row.PushConfirmedCommit; pending != nil {
		live := current && fin.Lease == row.Lease
		verified := live && fin.VerifiedPush == *pending
		failed := live && row.PushConfirmedRun != nil && *row.PushConfirmedRun == runID && slices.Contains(fin.FailedPushes, *pending)
		if !verified && !failed {
			fin.Pushed = new(false)
			fin.PushedCommit = nil
		} else {
			fin.Pushed = new(verified || (failed && wire.ValidCommit(fin.VerifiedPush)))
			if !*fin.Pushed || deref(fin.PushedCommit) != fin.VerifiedPush {
				fin.PushedCommit = nil
			}
			if err := q.ClearTaskPushConfirmed(ctx, sqlcgen.ClearTaskPushConfirmedParams{ID: row.ID, RunID: row.PushConfirmedRun, CommitID: pending}); err != nil {
				return fmt.Errorf("clear the confirmed push: %w", err)
			}
			row.PushConfirmedRun, row.PushConfirmedCommit = nil, nil
		}
	}
	// The runner says whether the branch is on the remote. A run that pushed it
	// makes the name final, also when it was stopped or its result does not count.
	pushed := row.BranchPushed || (fin.Pushed != nil && *fin.Pushed)
	if pushed && !row.BranchPushed {
		if err := q.MarkTaskBranchPushed(ctx, row.ID); err != nil {
			return fmt.Errorf("mark the branch as pushed: %w", err)
		}
	}

	// A report with an old lease: its result does not count.
	stale := fin.Lease < row.Lease
	if stale {
		s.logger.InfoContext(ctx, "dropped the result of a finished frame with an old lease", "run_id", runID, "task_id", run.TaskID, "lease", fin.Lease, "task_lease", row.Lease)
	}
	// The commit is a fact about the remote: a stopped or failed run counts too.
	// The query drops a report with an old lease.
	if c := fin.PushedCommit; c != nil {
		if !commitID.MatchString(*c) {
			s.logger.WarnContext(ctx, "dropped a pushed commit that is not a commit ID", "run_id", runID, "task_id", row.ID)
		} else if err := q.SetTaskPushedCommit(ctx, sqlcgen.SetTaskPushedCommitParams{ID: row.ID, Lease: fin.Lease, Commit: *c}); err != nil {
			return fmt.Errorf("store the pushed commit: %w", err)
		}
	}
	if current && fin.Lease == row.Lease && !fin.Stopped && run.RunStopTokens != nil && *run.RunStopTokens > 0 && run.UsageRequests != nil {
		used := usage.StoredWeight(run.UsageInputTokens, run.UsageCacheCreationTokens, run.UsageCacheReadTokens, run.UsageOutputTokens)
		if used >= *run.RunStopTokens {
			detail := fmt.Sprintf("Step %s used %d weighted tokens against a run limit of %d.", run.StepKey, used, *run.RunStopTokens)
			if fin.StoppedByTokenLimit && run.AgentType == "claude" && forced == nil && !fin.TimedOut && !fin.Interrupted && !fin.UsageLimit {
				if err := q.RecordTokenStop(ctx, runID); err != nil {
					return fmt.Errorf("record token stop: %w", err)
				}
				var delivery *failure
				if fin.Error != nil && *fin.Error != "" {
					delivery = &failure{kind: "runner_error", detail: bound(*fin.Error)}
					detail += " " + delivery.detail
				}
				if err := tx.finishReport(ctx, run, fin, "stopped", nil, delivery); err != nil {
					return err
				}
				if fin.Pushed != nil && *fin.Pushed {
					detail += " The branch was pushed."
				} else {
					detail += " No push was confirmed."
				}
				detail += " Check the work and adjust the limits before retrying."
				return r.move(ctx, tx, row, snap, steps, Command{Kind: CmdRunStopped, Reason: ReasonLimitReached, Detail: detail, RunID: &runID})
			}
			if err := tx.SystemComment(ctx, row.ID, row.ProjectID, "run_token_limit", detail+" Usage was checked at completion."); err != nil {
				return err
			}
		}
	}
	step, ok := stepByKey(steps, deref(snap.StepKey))
	if current && (!fin.Stopped || stale) && !ok {
		// The step is gone: the run ends and the repair moves the task.
		if err := tx.finishReport(ctx, run, fin, "stopped", nil, &failure{kind: "runner_error", detail: "The step does not exist any more."}); err != nil {
			return err
		}
		return r.move(ctx, tx, row, snap, steps, Command{Kind: CmdWorkflowChanged})
	}
	var result gen.AgentResult
	var original *sqlcgen.Task
	var enabled, assisted bool
	c := runCompletion{
		live: current, stale: stale, obsolete: "The task moved on while the run was alive.",
		stopped: func() error {
			return r.move(ctx, tx, row, snap, steps, Command{Kind: CmdRunStopped, RunID: &runID})
		},
		lost: func(detail string) error {
			return r.move(ctx, tx, row, snap, steps, Command{Kind: CmdRunFailed, RunID: &runID, Detail: detail, Interrupted: true})
		},
		failed: func(f *failure) error {
			cmd := Command{Kind: CmdRunFailed, RunID: &runID, Detail: f.detail, UsageLimit: f.usageLimit}
			return r.move(ctx, tx, row, snap, steps, cmd)
		},
	}
	if fin.Lease == row.Lease {
		c.signedOut = func() error {
			if err := r.signOut(ctx, tx, run); err != nil {
				return err
			}
			if err := tx.finishReport(ctx, run, fin, "failed", nil, &failure{kind: "runner_error", detail: "Codex is signed out."}); err != nil {
				return err
			}
			return r.move(ctx, tx, row, snap, steps, Command{Kind: CmdRunFailed, RunID: &runID, SignedOut: true})
		}
	}
	c.result = func() (string, error) {
		var perr error
		result, perr = ParseResult(*fin.Result)
		if row.WorkflowRevisionID != nil {
			v, err := workflow.ByRevision(ctx, q, *row.WorkflowRevisionID)
			if err != nil {
				return "", err
			}
			enabled = publicationStep(steps, v.Builtin != nil)
		}
		if perr == nil && step.Key == "open_pr" && enabled && run.AgentType != wire.Publication && result.Outcome == "opened" && result.PullRequestUrl == nil {
			perr = checkPublicationURL(snap, steps, step, deref(identity))
		}
		internalOutcome := run.AgentType == wire.Publication && step.Key == "open_pr" && enabled && slices.Contains([]string{"verified_empty", "agent_required", "rebased"}, result.Outcome) && result.PullRequestUrl == nil
		if perr == nil && step.Key == "open_pr" && enabled && run.AgentType != wire.Publication {
			p, err := evidence(ctx, q, row.ID)
			if err != nil {
				return "", err
			}
			if p.Missing != "" {
				if !p.Fallback || p.Assisted[p.Missing] || !p.Secure || !p.Reviewed || result.PullRequestUrl != nil || result.Branch != nil || !slices.Contains([]string{"prepared", "needs_work", "blocked"}, result.Outcome) {
					perr = &errInvalidResult{"Publication preparation may only report prepared, needs_work or blocked without a branch or pull request."}
				} else {
					assisted = result.Outcome == "prepared"
				}
			}
		}
		if perr == nil && !internalOutcome && !assisted {
			perr = checkResult(result, step, row, q, ctx)
		}
		if perr == nil {
			perr = checkReturnReason(result, steps, step)
		}
		if perr == nil {
			// A frame without the field counts as pushed, as below.
			perr = checkPlanBranch(result, *fin.Result, row.Branch, pushed || fin.Pushed == nil)
		}
		if perr == nil {
			perr = checkBranchMoved(ctx, q, row.ID, steps, step, result, fin.BranchMoved)
		}

		if perr == nil && closesAsDuplicate(step, result.Outcome) {
			original, perr = originalOfDuplicate(ctx, q, row, result)
		}
		return result.Outcome, perr
	}
	c.succeeded = func() error {
		// A frame without the field comes from a runner that pushed after every
		// valid result, so it counts as pushed.
		if fin.Pushed == nil && !pushed {
			pushed = true
			if err := q.MarkTaskBranchPushed(ctx, row.ID); err != nil {
				return fmt.Errorf("mark the branch as pushed: %w", err)
			}
		}
		seen := reviewedState{identity: deref(identity), change: deref(changeIdentity(fin)), commit: deref(fin.PushedCommit)}
		if !commitID.MatchString(seen.commit) {
			seen.commit = ""
		}
		// The reported commit is the branch on the remote when the run ended. A
		// judging step pushes nothing, so another commit than the one stored before
		// this report was pushed by somebody else while it ran: it never saw it.
		if judges(step) && seen.commit != deref(row.PushedCommit) {
			seen.commit = ""
		}
		if step.Key == "open_pr" && (assisted || run.AgentType == wire.Publication || result.Outcome == "opened") {
			p, current, err := currentPublication(ctx, q, row.ID)
			if err != nil {
				return err
			}
			// Without runner publication, a run from before an upgrade has no captured directions.
			if !current && (enabled || p.AgentRun == runID) {
				return r.move(ctx, tx, row, snap, steps, Command{Kind: CmdOutcome, RunID: &runID, Outcome: "blocked", Comment: "The personal publication directions changed."})
			}
		}
		if enabled {
			if assisted {
				return r.resumePublication(ctx, tx, row, snap, steps, runID, fin, result, seen)
			}
			if run.AgentType == wire.Publication {
				return r.finishPublication(ctx, tx, row, snap, steps, runID, fin, result, seen)
			}
			if err := recordPublication(ctx, q, row, steps, step, result, fin, seen); err != nil {
				return err
			}
		}
		return r.applyResult(ctx, tx, row, snap, steps, step, runID, pushed, seen, result, original)
	}
	return r.completeRun(ctx, tx, run, fin, forced, c)
}

// checkBranchMoved refuses the outcome of an agent step that another agent or
// check step sent back when the branch tip did not move: the findings stay
// unanswered. The step ends with blocked to dispute a finding. A runner that
// did not say, a return from a person and a blocked result are not checked. An
// unmoved tip is accepted when an earlier run of the step pushed a change since
// the return, for example a run whose result was refused.
func checkBranchMoved(ctx context.Context, q *sqlcgen.Queries, taskID uuid.UUID, steps []gen.Step, step gen.Step, res gen.AgentResult, moved *bool) error {
	if moved == nil || *moved || res.Outcome == workflow.BlockedOutcome || step.Type != gen.StepTypeAgent {
		return nil
	}
	rows, err := q.ListRecentComments(ctx, taskID)
	if err != nil {
		return fmt.Errorf("list comments: %w", err)
	}
	ret, ok := returnOf(commentsOf(rows), steps, step.Key)
	if !ok || ret.Comment.Code == CodePreReview || (ret.FromType != gen.StepTypeAgent && ret.FromType != gen.StepTypeCheck) {
		return nil
	}
	// The current run has not ended yet, so it never counts itself.
	pushed, err := q.StepPushedSince(ctx, sqlcgen.StepPushedSinceParams{TaskID: taskID, StepKey: step.Key, CommentID: ret.Comment.ID})
	if err != nil {
		return fmt.Errorf("look for a pushed change of the step: %w", err)
	}
	if pushed {
		return nil
	}
	return &errInvalidResult{fmt.Sprintf(
		"The step %s sent the task back with %s, but this run ended with %s and the branch tip did not move. Commit a fix for each finding, or end with blocked and answer each finding in the comment. When a check failed for a reason no commit cures, such as a flaky test or an outage, end with blocked and say so, so that a person can retry the check.",
		ret.From.Name, ret.Comment.Outcome, res.Outcome)}
}

// move runs a command and ignores a task that has moved on.
func (r *ReportsHandler) move(ctx context.Context, tx *Tx, row sqlcgen.Task, snap Task, steps []gen.Step, cmd Command) error {
	_, err := tx.TransitionFrom(ctx, row, snap, steps, cmd)
	if isInvalidState(err) {
		return nil
	}
	return err
}

func toInt32(p *int) *int32 {
	if p == nil {
		return nil
	}
	v := int32(*p) //nolint:gosec // An exit code fits.
	return &v
}

// identityForm is the form of an identity of the runner: a version and a SHA-256.
var identityForm = regexp.MustCompile(`^v1:[0-9a-f]{64}$`)

// reviewedState is what a runner says about the branch after a run: the
// identities of its diff and the commit on the remote.
type reviewedState struct {
	identity, change, commit string
}

// changeIdentity returns the identity of the change of the task alone, or nil
// when the runner said none or one of another form. Without it a return counts
// visits.
func changeIdentity(fin RunFinished) *string {
	if fin.ChangeIdentity == nil || !identityForm.MatchString(*fin.ChangeIdentity) {
		return nil
	}
	return fin.ChangeIdentity
}

// diffIdentity returns the identity of a finished run, or nil when the runner
// said none or one of another form. No identity means that a judging step runs
// again.
func diffIdentity(fin RunFinished) *string {
	if fin.DiffIdentity == nil || !identityForm.MatchString(*fin.DiffIdentity) {
		return nil
	}
	return fin.DiffIdentity
}

// interrupted reports whether the run ended only because its runner did. A
// result the runner read counts as usual.
func interrupted(fin RunFinished) bool {
	return fin.Interrupted && (fin.Result == nil || strings.TrimSpace(*fin.Result) == "")
}

// interruptionDetail says how the runner ended the run.
func interruptionDetail(fin RunFinished) string {
	if fin.Error != nil && *fin.Error != "" {
		return bound(*fin.Error)
	}
	return "The runner shut down or restarted during the run."
}

// interruptedTooOften says that a run without a task was interrupted n times.
func interruptedTooOften(n int32, detail string) string {
	return fmt.Sprintf("The runner interrupted the run %d times in a row. The last time: %s", n, detail)
}

// Wake makes the scheduler look at once.
func (r *ReportsHandler) Wake() { r.s.Wake() }

// classify says why a finished run has no usable result, or nil when it has one.
func classify(fin RunFinished) *failure {
	switch {
	case fin.UsageLimit:
		return &failure{kind: "usage_limit", detail: "The agent stopped at a usage limit.", usageLimit: true}
	case fin.TimedOut:
		return &failure{kind: "timeout", detail: "The run ran into its timeout."}
	case fin.Result != nil && strings.TrimSpace(*fin.Result) != "":
		// A result the runner read counts, whatever the exit code and a note of
		// the runner say: the agent may have been ended after it wrote it.
		return nil
	case fin.Error != nil && *fin.Error != "":
		return &failure{kind: "runner_error", detail: bound(*fin.Error)}
	case fin.ExitCode != nil && *fin.ExitCode != 0:
		return &failure{kind: "exit_code", detail: fmt.Sprintf("The agent ended with exit code %d.", *fin.ExitCode)}
	}
	return &failure{kind: "no_result", detail: "The agent wrote no result."}
}

func stepByKey(steps []gen.Step, key string) (gen.Step, bool) {
	i := slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == key })
	if i < 0 {
		return gen.Step{}, false
	}
	return steps[i], true
}

// pause pauses an agent type for the account of a run until the reset time, or
// for an hour when the agent named none. The capacity may hold another account
// by now. A run without an account pauses nothing.
func (r *ReportsHandler) pause(ctx context.Context, q *sqlcgen.Queries, run sqlcgen.GetRunForUpdateRow, until *time.Time) error {
	if run.Account == nil {
		return nil
	}
	now := r.s.now()
	var window *string
	at := now.Add(DefaultLimitPause)
	if until != nil && until.After(now) {
		at = *until
		minute := at.UTC().Truncate(time.Minute)
		match, err := q.LimitWindowAtReset(ctx, sqlcgen.LimitWindowAtResetParams{
			Name: *run.Account, Oldest: now.Add(-QuotaMaxAge), HitAt: now,
			MinuteStart: minute, MinuteEnd: minute.Add(time.Minute),
		})
		if err == nil {
			window = &match
		} else if !db.IsNoRows(err) {
			return fmt.Errorf("identify limit window: %w", err)
		}
	}
	if longest := now.Add(MaxLimitPause); at.After(longest) {
		at = longest
	}
	if err := q.UpsertLimitPause(ctx, sqlcgen.UpsertLimitPauseParams{
		Account: *run.Account, AgentType: run.AgentType, PausedUntil: at, HitAt: now, LimitWindow: window,
	}); err != nil {
		return fmt.Errorf("store limit pause: %w", err)
	}
	return nil
}

// CheckFinished moves the task of a check. ok and failed are outcomes of the
// step, timeout and error need attention. conflict marks a failure whose only
// cause is a conflict with the default branch. A repeated call changes nothing,
// and so does an answer with a lease lower than the lease of the task.
func (r *ReportsHandler) CheckFinished(ctx context.Context, checkID uuid.UUID, lease int64, outcome, detail string, conflict bool, lines *ChangedLines) error {
	return r.checkFinished(ctx, checkID, &lease, outcome, detail, conflict, lines)
}

// checkFinished is CheckFinished. Without a lease the server itself ends the
// check, for example at its deadline, and nothing is stale.
func (r *ReportsHandler) checkFinished(ctx context.Context, checkID uuid.UUID, lease *int64, outcome, detail string, conflict bool, lines *ChangedLines) error {
	return r.s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		c, err := q.GetCheck(ctx, checkID)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("load check: %w", err)
		}
		if c.State != "pending" {
			return nil
		}
		detail = bound(detail)
		if !slices.Contains([]string{"ok", "failed", "timeout", "error"}, outcome) {
			outcome = "error" // An outcome nobody knows is an error of the check.
		}
		// The snapshot comes first: it sees the check as pending.
		row, snap, steps, err := tx.Snapshot(ctx, c.TaskID, true)
		if err != nil {
			return err
		}
		if lease != nil && *lease < row.Lease {
			r.s.logger.InfoContext(ctx, "dropped a check answer with an old lease", "check_id", checkID, "task_id", c.TaskID, "lease", *lease, "task_lease", row.Lease)
			return nil
		}
		// The check may have ended, or got more time, while this waited for the task.
		var ended int64
		if lease == nil {
			ended, err = q.TimeOutCheck(ctx, sqlcgen.TimeOutCheckParams{ID: checkID, Detail: &detail, MarginSeconds: int32(CheckMargin / time.Second)})
		} else {
			finish := sqlcgen.FinishCheckParams{ID: checkID, Outcome: &outcome, Detail: &detail}
			// The pull request is the one the task has now, which the check saw.
			if lines != nil && outcome == "ok" && isMergeAction(c.Action) && row.PullRequestUrl != nil && *row.PullRequestUrl != "" {
				finish.MergedPullRequestUrl, finish.LinesAdded, finish.LinesRemoved = row.PullRequestUrl, &lines.Added, &lines.Removed
			} else if lines == nil && outcome == "ok" && isMergeAction(c.Action) && strings.TrimSpace(deref(row.PullRequestUrl)) != "" {
				finish.MergeUrlWithoutLines = row.PullRequestUrl
			}
			ended, err = q.FinishCheck(ctx, finish)
		}
		if err != nil {
			return fmt.Errorf("finish check: %w", err)
		}
		if ended == 0 {
			return nil
		}
		var cmd Command
		switch outcome {
		case "ok", "failed":
			cmd = Command{Kind: CmdOutcome, Outcome: outcome, Comment: detail, CheckID: &checkID, Conflict: conflict}
		case "timeout":
			cmd = Command{Kind: CmdAttention, Reason: ReasonCheckTimeout, Detail: detail}
		default:
			cmd = Command{Kind: CmdAttention, Reason: ReasonCheckError, Detail: detail}
		}
		if outcome == "ok" && r.s.merged != nil && isMergeAction(c.Action) {
			// The head of the default branch changed, or is about to.
			merged, project := r.s.merged, row.ProjectID
			tx.After(func(context.Context) { merged(project) })
		}
		return (&ReportsHandler{s: r.s}).move(ctx, tx, row, snap, steps, cmd)
	})
}

// CheckRepeating records the names of the failed checks that run again. It
// writes no comment and moves nothing: a late or repeated frame changes nothing.
func (r *ReportsHandler) CheckRepeating(ctx context.Context, checkID uuid.UUID, names []string) error {
	if len(names) == 0 {
		names = nil
	}
	return r.s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		taskID, err := q.SetCheckRepeating(ctx, sqlcgen.SetCheckRepeatingParams{ID: checkID, Names: names})
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("store the repeated checks: %w", err)
		}
		t, err := q.GetTask(ctx, taskID)
		if err != nil {
			return fmt.Errorf("load task: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindTask, ID: taskID, TaskID: &taskID, ProjectID: &t.ProjectID})
		return nil
	})
}

// The effects a runner asks to confirm.
const (
	EffectPush  = "push"
	EffectMerge = "merge"
)

// Confirm tells a runner whether it may change something outside before it
// does: push the branch or merge the pull request. It says yes only when the
// task is bound to the runner, the lease is the one of the task and the run of
// the task, or for a merge the open check that merges, is the runner's own. It
// answers under the lock of the task, so the task cannot move in between.
func (r *ReportsHandler) Confirm(ctx context.Context, runnerID, taskID uuid.UUID, lease int64, effect string, intent PushIntent) (bool, string, error) {
	var refusal string
	err := r.s.Do(ctx, func(tx *Tx) error {
		var err error
		refusal, err = confirmRefusal(ctx, tx.Queries(), runnerID, taskID, lease, effect, intent)
		return err
	})
	if err != nil {
		return false, "", err
	}
	return refusal == "", refusal, nil
}

// confirmRefusal locks the task and says why Confirm refuses, or "" when it
// allows. A push it allows is noted on the task.
func confirmRefusal(ctx context.Context, q *sqlcgen.Queries, runnerID, taskID uuid.UUID, lease int64, effect string, intent PushIntent) (string, error) {
	task, err := q.GetTaskForUpdate(ctx, taskID)
	if db.IsNoRows(err) {
		return "the task does not exist", nil
	}
	if err != nil {
		return "", fmt.Errorf("lock task: %w", err)
	}
	switch {
	case task.State != StateActive:
		return "the task is not active", nil
	case task.RunnerID == nil || *task.RunnerID != runnerID:
		return "the task is bound to another runner", nil
	case task.Lease != lease:
		return "the lease of the task changed", nil
	}
	switch effect {
	case EffectPush, wire.EffectPublish:
		if task.CurrentRunID == nil || intent.RunID == nil || *task.CurrentRunID != *intent.RunID {
			return "the run is no longer current", nil
		}
		if task.Branch != intent.Branch || intent.Branch == "" || !wire.ValidCommit(intent.Commit) {
			return "invalid push branch or commit", nil
		}
		if !wire.NamedTaskBranch(task.Branch) {
			return "a temporary branch cannot be pushed", nil
		}
		run, err := q.GetRunForUpdate(ctx, *task.CurrentRunID)
		if db.IsNoRows(err) {
			return "the run does not exist", nil
		}
		if err != nil {
			return "", fmt.Errorf("load run: %w", err)
		}
		if run.RunnerID != runnerID || (run.State != "starting" && run.State != "running") {
			return "the run of the task is not live on this runner", nil
		}
		if run.AgentType == wire.Publication || effect == wire.EffectPublish {
			current, err := q.PublicationCurrent(ctx, sqlcgen.PublicationCurrentParams{RunID: *task.CurrentRunID, TaskID: &taskID})
			if err != nil {
				return "", err
			}
			p, same, err := currentPublication(ctx, q, taskID)
			if err != nil {
				return "", err
			}
			if !same || !current || deref(task.StepKey) != "open_pr" || !task.BranchPushed || task.PushConfirmedCommit != nil {
				return "publication is no longer current", nil
			}
			if p.Input.Head != deref(task.PushedCommit) || !p.Secure || !p.Reviewed || p.Input.Reason != "" || p.Input.Summary == "" || p.Input.Why == "" || p.Input.Tests == "" {
				return "the reviewed publication evidence changed", nil
			}
			if effect == EffectPush {
				if p.Input.PreparedHead != "" && p.Input.PreparedHead != intent.Commit {
					return "the prepared branch is no longer current", nil
				}
			} else if deref(task.PushedCommit) != intent.Commit {
				return "the reviewed commit changed", nil
			}
			if effect == wire.EffectPublish {
				return "", nil
			}
		} else if run.StepKey == "open_pr" {
			p, same, err := currentPublication(ctx, q, taskID)
			if err != nil {
				return "", err
			}
			if p.Missing != "" {
				return "the publication helper cannot push", nil
			}
			if !same && p.AgentRun == *task.CurrentRunID {
				return "the personal publication directions changed", nil
			}
		}
		if err := q.MarkTaskPushConfirmed(ctx, sqlcgen.MarkTaskPushConfirmedParams{ID: taskID, RunID: task.CurrentRunID, CommitID: &intent.Commit}); err != nil {
			return "", fmt.Errorf("note the confirmed push: %w", err)
		}
		return "", nil
	case EffectMerge:
		id, err := q.GetPendingCheckID(ctx, taskID)
		if db.IsNoRows(err) {
			return "the task has no open check", nil
		}
		if err != nil {
			return "", fmt.Errorf("load check: %w", err)
		}
		check, err := q.GetCheck(ctx, id)
		if err != nil {
			return "", fmt.Errorf("load check: %w", err)
		}
		if check.RunnerID != runnerID {
			return "the open check belongs to another runner", nil
		}
		if check.Action != string(gen.MergePullRequest) {
			return "the open check does not merge", nil
		}
		return "", nil
	}
	return "the effect is unknown", nil
}

// StopRunByUser asks the runner to stop a live run. The run ends with the
// finished frame, and the task then needs attention with the reason stopped.
func (s *Service) StopRunByUser(ctx context.Context, runID uuid.UUID) error {
	send, err := s.stopRunSender(ctx, sqlcgen.New(s.pool), runID)
	if err != nil {
		return err
	}
	return send(ctx)
}

// StopRun checks inside the transaction that the run can be stopped and returns
// what sends the frame. The caller calls it after the commit.
func (t *Tx) StopRun(ctx context.Context, runID uuid.UUID) (func(context.Context) error, error) {
	return t.s.stopRunSender(ctx, t.q, runID)
}

func (s *Service) stopRunSender(ctx context.Context, q *sqlcgen.Queries, runID uuid.UUID) (func(context.Context) error, error) {
	run, err := q.GetRunRunner(ctx, runID)
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("look up run: %w", err)
	}
	if run.State != "starting" && run.State != "running" {
		return nil, problem.InvalidState("The run is not running")
	}
	if s.hub == nil {
		return nil, problem.InvalidState("No runner is connected")
	}
	return func(ctx context.Context) error { return s.sendStop(ctx, run.RunnerID, runID) }, nil
}

func (s *Service) sendStop(ctx context.Context, runnerID, runID uuid.UUID) error {
	if err := s.hub.StopRun(ctx, runnerID, runID); err != nil {
		if errors.Is(err, ErrRunnerGone) {
			return problem.InvalidState("The runner of the run is not connected")
		}
		return fmt.Errorf("stop run: %w", err)
	}
	return nil
}

// holdOff keeps work from a runner that refused a run without an error of its
// host: the project of the run when the check of the repository failed, else
// every run.
func (s *Service) holdOff(ctx context.Context, q *sqlcgen.Queries, runnerID, runID uuid.UUID, reason string, repository bool) error {
	now := s.now()
	until := now.Add(RefusalHoldOff)
	if repository {
		project, err := q.GetProjectOfRun(ctx, runID)
		if err == nil {
			if err := q.SetRunnerProjectRefused(ctx, sqlcgen.SetRunnerProjectRefusedParams{RunnerID: runnerID, ProjectID: project, Reason: reason, Until: until, Now: now}); err != nil {
				return fmt.Errorf("mark project refused: %w", err)
			}
			return nil
		}
		if !db.IsNoRows(err) {
			return fmt.Errorf("look up the project of the run: %w", err)
		}
	}
	if err := q.SetRunnerRefused(ctx, sqlcgen.SetRunnerRefusedParams{ID: runnerID, Reason: &reason, Until: until}); err != nil {
		return fmt.Errorf("mark runner refused: %w", err)
	}
	return nil
}

// signOut resolves the login from the assigned account, never from a frame.
func (r *ReportsHandler) signOut(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow) error {
	q := tx.Queries()
	rows, err := q.ListRunnerCapacities(ctx, []uuid.UUID{run.RunnerID})
	if err != nil {
		return fmt.Errorf("read assigned login: %w", err)
	}
	for _, row := range rows {
		if row.AgentType != run.AgentType || deref(row.Account) != deref(run.Account) {
			continue
		}
		now, reason := r.s.now(), "not_signed_in"
		if err := q.SetCapacitySignIn(ctx, sqlcgen.SetCapacitySignInParams{RunnerID: run.RunnerID, AgentType: run.AgentType, Login: row.Login, State: "signed_out", Reason: &reason, CheckedAt: &now}); err != nil {
			return fmt.Errorf("sign out assigned login: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindRunner, ID: run.RunnerID})
		break
	}
	return nil
}
