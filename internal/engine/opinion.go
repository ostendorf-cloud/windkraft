// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/token"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// A round of opinions asks several models about one task. Every run of it is a
// job of the round with a session of its own, which belongs to the job and not
// to the task: the runs count in usage and budgets, in no limit of the task, and
// they move no task. Every change of a round locks the round first and then the
// job, so two jobs that end together advance the round once.
const (
	// opinionTimeout is how long one run of a round may run.
	opinionTimeout = 1800
	// opinionWait is how long a job waits for a runner before it is left out. A
	// paused runner is waited for like a busy or an offline one.
	opinionWait = 2 * time.Hour
	// opinionHold is how long the message about an approval waits for its round
	// at most.
	opinionHold = 30 * time.Minute
	// MinOpinionModels and MaxOpinionModels bound the models of a round.
	MinOpinionModels = 2
	MaxOpinionModels = 5
)

// The states of a round and of a job.
const (
	roundRunning = "running"
	roundDone    = "done"
	roundFailed  = "failed"
	// roundCanceled: a person took back the round, a new text replaced it or the
	// request it was for ended. The query CancelOpinionJobs writes the same state
	// to its jobs.
	roundCanceled = "canceled"

	stageOpinions       = "opinions"
	stageSummary        = "summary"
	stageReactions      = "reactions"
	stageRecommendation = "recommendation"

	jobPending   = "pending"
	jobRunning   = "running"
	jobSucceeded = "succeeded"
	jobFailed    = "failed"
	jobLeftOut   = "left_out"

	leftOutLimit        = "limit"
	leftOutNoAccount    = "no_account"
	leftOutNoRunner     = "no_runner"
	leftOutRunnerPaused = "runner_paused"
	leftOutFailed       = "failed"
	leftOutStopped      = "stopped"
	leftOutNotListed    = "repository_not_allowed"
)

// opinionSteps are the step key and the step name of the session of each kind of
// run.
var opinionSteps = map[string]struct{ key, name string }{
	brief.OpinionKindOpinion:        {"opinion", "Opinion"},
	brief.OpinionKindSummary:        {"opinion_summary", "Opinion summary"},
	brief.OpinionKindReaction:       {"opinion_reaction", "Opinion reaction"},
	brief.OpinionKindRecommendation: {"opinion_recommendation", "Opinion recommendation"},
}

// OpinionObserver is the part of an Observer that counts the rounds of
// opinions. An observer that does not implement it counts nothing.
type OpinionObserver interface {
	// OpinionRoundFinished is called when a round ended: done, failed or canceled.
	OpinionRoundFinished(state string)
}

// strongJob tells whether a job is written by the strong model: the summary and
// the recommendation. It runs on the choice of the strong model of the
// orchestrator, else on default_run, and belongs to none of the asked models.
func strongJob(kind string) bool {
	return kind == brief.OpinionKindSummary || kind == brief.OpinionKindRecommendation
}

// StartOpinionRound stores a round with one job per model in the transaction of
// the caller, who checked the choices. actor is who asked for it. It answers a
// conflict while a round of the task runs. The round, its state and its actions
// stay apart from the task.
func (s *Service) StartOpinionRound(ctx context.Context, tx *Tx, taskID uuid.UUID, models []gen.RunChoice, actor Actor) (uuid.UUID, error) {
	return s.startRound(ctx, tx, taskID, models, actor, nil)
}

// startRound is StartOpinionRound. textSHA256 is set for a round that starts by
// itself, which nobody asked for: it is the hash of the text it started with.
func (s *Service) startRound(ctx context.Context, tx *Tx, taskID uuid.UUID, models []gen.RunChoice, actor Actor, textSHA256 *string) (uuid.UUID, error) {
	if len(models) < MinOpinionModels || len(models) > MaxOpinionModels {
		return uuid.Nil, fmt.Errorf("a round has %d to %d models, not %d", MinOpinionModels, MaxOpinionModels, len(models))
	}
	q := tx.Queries()
	// The lock makes two requests for one task wait for each other.
	task, err := q.GetTaskForUpdate(ctx, taskID)
	if db.IsNoRows(err) {
		return uuid.Nil, problem.ErrNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("lock task: %w", err)
	}
	running, err := q.HasRunningOpinionRound(ctx, taskID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("look up the running round: %w", err)
	}
	if running {
		return uuid.Nil, problem.Conflict("A round of this task is running")
	}
	project, err := q.GetProject(ctx, task.ProjectID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("load project: %w", err)
	}
	rows, err := q.ListRecentComments(ctx, taskID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("list comments: %w", err)
	}
	// A branch no run pushed is not on the remote: a model could not read it.
	branch := ""
	if task.BranchPushed {
		branch = task.Branch
	}
	subject := brief.OpinionSubject{
		Number: task.Number, Title: task.Title, RepositoryURL: project.RepositoryUrl, DefaultBranch: project.DefaultBranch,
		Branch: branch, PullRequestURL: deref(task.PullRequestUrl), Description: task.Description, Comments: commentsOf(rows),
	}
	roundID, err := q.InsertOpinionRound(ctx, sqlcgen.InsertOpinionRoundParams{
		TaskID: taskID, RequestedByUserID: actor.UserID, ByOrchestrator: actor.Orchestrator, TextSha256: textSHA256, Subject: subject.Text(),
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert round: %w", err)
	}
	for i := range models {
		raw, err := workflow.ChoiceToJSON(&models[i])
		if err != nil {
			return uuid.Nil, err
		}
		if err := s.insertOpinionJob(ctx, q, roundID, brief.OpinionKindOpinion, i+1, raw); err != nil {
			return uuid.Nil, err
		}
	}
	publishOpinion(tx, taskID, task.ProjectID)
	tx.After(func(context.Context) { s.Wake() })
	return roundID, nil
}

// startApprovalRound starts the round of an approval a person has to answer,
// with the models of opinion_runs, and reports whether it did. The same text as
// that of the last such round gets none. A round of the task that still runs,
// also one somebody asked for, is canceled first. The caller holds the lock of
// the task, and read the setting with GetOpinionRunsForShare before it locked a
// round.
func (s *Service) startApprovalRound(ctx context.Context, tx *Tx, taskID uuid.UUID, stored []byte) (bool, error) {
	q := tx.Queries()
	var models []gen.RunChoice
	// A round that cannot start holds no approval back.
	if err := json.Unmarshal(stored, &models); err != nil {
		s.logger.ErrorContext(ctx, "no round for the approval: the setting opinion_runs is unreadable", "task_id", taskID, "error", err)
		return false, nil
	}
	if len(models) == 0 {
		return false, nil
	}
	if len(models) < MinOpinionModels || len(models) > MaxOpinionModels {
		s.logger.ErrorContext(ctx, "no round for the approval: opinion_runs has a wrong number of models", "task_id", taskID, "models", len(models))
		return false, nil
	}
	// Read again: the step that ended may have written a new description.
	task, err := q.GetTask(ctx, taskID)
	if err != nil {
		return false, fmt.Errorf("load task: %w", err)
	}
	sum := sha256.Sum256([]byte(task.Description))
	hash := hex.EncodeToString(sum[:])
	last, err := q.LastApprovalRoundText(ctx, taskID)
	switch {
	case db.IsNoRows(err):
	case err != nil:
		return false, fmt.Errorf("look up the last round of an approval: %w", err)
	case deref(last) == hash:
		return false, nil
	}
	running, err := q.GetRunningOpinionRound(ctx, taskID)
	switch {
	case db.IsNoRows(err):
	case err != nil:
		return false, fmt.Errorf("look up the running round: %w", err)
	default:
		if err := s.cancelIfRunning(ctx, tx, running.ID); err != nil {
			return false, err
		}
	}
	if _, err := s.startRound(ctx, tx, taskID, models, Actor{}, &hash); err != nil {
		return false, err
	}
	return true, nil
}

// endApprovalRound ends what belongs to a request that closed: the running round
// of the approval is canceled and a held message is never sent. A round somebody
// asked for goes on. The caller holds the lock of the task.
func (s *Service) endApprovalRound(ctx context.Context, tx *Tx, taskID uuid.UUID) error {
	q := tx.Queries()
	running, err := q.GetRunningOpinionRound(ctx, taskID)
	switch {
	case db.IsNoRows(err):
	case err != nil:
		return fmt.Errorf("look up the running round: %w", err)
	case running.TextSha256 != nil:
		if err := s.cancelIfRunning(ctx, tx, running.ID); err != nil {
			return err
		}
	}
	// After the cancellation, which releases what it held: the drop wins.
	if err := q.DropHeldNotifications(ctx, sqlcgen.DropHeldNotificationsParams{TaskID: taskID, At: s.now()}); err != nil {
		return fmt.Errorf("drop the held notifications: %w", err)
	}
	return nil
}

// cancelIfRunning cancels a round that was read without a lock: its last run may
// have ended it since. Nobody took it back, so a turn hears of one that the
// orchestrator asked for.
func (s *Service) cancelIfRunning(ctx context.Context, tx *Tx, roundID uuid.UUID) error {
	switch err := s.CancelOpinionRound(ctx, tx, roundID); {
	case errors.Is(err, ErrRoundNotRunning):
		return nil
	case err != nil:
		return err
	}
	return tx.wakeForRound(ctx, roundID)
}

// ErrRoundNotRunning refuses to cancel a round that ended already.
var ErrRoundNotRunning = problem.InvalidState("The round is not running")

// CancelOpinionRound cancels a running round in the transaction of the caller:
// waiting jobs never start and live runs get a stop after the commit. A report
// of such a run changes no round any more; its usage is recorded as usual.
//
// It wakes no turn of the orchestrator. Taking an action back wakes one itself;
// cancelIfRunning wakes one for a round that nobody took back.
func (s *Service) CancelOpinionRound(ctx context.Context, tx *Tx, roundID uuid.UUID) error {
	q := tx.Queries()
	// The round first and then the jobs, as every change of a round locks them.
	round, err := q.GetOpinionRoundForUpdate(ctx, roundID)
	if db.IsNoRows(err) {
		return problem.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock round: %w", err)
	}
	if round.State != roundRunning {
		return ErrRoundNotRunning
	}
	jobs, err := q.ListOpinionJobsForUpdate(ctx, roundID)
	if err != nil {
		return fmt.Errorf("lock jobs: %w", err)
	}
	for _, job := range jobs {
		if job.State != jobPending && job.State != jobRunning {
			continue
		}
		if err := endOpinionSession(ctx, tx, job); err != nil {
			return err
		}
		if job.State == jobRunning && job.RunID != nil {
			if err := s.stopAfterCommit(ctx, tx, *job.RunID); err != nil {
				return err
			}
		}
	}
	if err := q.CancelOpinionJobs(ctx, roundID); err != nil {
		return fmt.Errorf("cancel jobs: %w", err)
	}
	if err := s.finishRound(ctx, tx, round, roundCanceled, ""); err != nil {
		return err
	}
	tx.After(func(context.Context) { s.Wake() })
	return s.publishRound(ctx, tx, round.TaskID)
}

// stopAfterCommit sends the stop of a live run once the transaction is done.
// A runner that is away stops nothing now: the report of the run is ignored.
func (s *Service) stopAfterCommit(ctx context.Context, tx *Tx, runID uuid.UUID) error {
	if s.hub == nil {
		return nil
	}
	run, err := tx.Queries().GetRunRunner(ctx, runID)
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find the runner of the run: %w", err)
	}
	if run.State != "starting" && run.State != "running" {
		return nil
	}
	tx.After(func(ctx context.Context) {
		if err := s.hub.StopRun(ctx, run.RunnerID, run.RunID); err != nil {
			s.logger.WarnContext(ctx, "stop run", "run_id", run.RunID, "error", err)
		}
	})
	return nil
}

// endOpinionSession ends the session of a job, when it has a live one.
func endOpinionSession(ctx context.Context, tx *Tx, job sqlcgen.OpinionJob) error {
	q := tx.Queries()
	alive, err := q.GetAliveOpinionSession(ctx, sqlcgen.GetAliveOpinionSessionParams{OpinionJobID: &job.ID, StepKey: opinionSteps[job.Kind].key})
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load session: %w", err)
	}
	if err := q.EndSession(ctx, alive.ID); err != nil {
		return fmt.Errorf("end session: %w", err)
	}
	tx.Publish(events.Event{Kind: events.KindSession, ID: alive.ID})
	return nil
}

func (s *Service) insertOpinionJob(ctx context.Context, q *sqlcgen.Queries, roundID uuid.UUID, kind string, number int, choice []byte) error {
	if err := q.InsertOpinionJob(ctx, sqlcgen.InsertOpinionJobParams{
		RoundID: roundID, Kind: kind, Number: int32(number), Choice: choice, WaitingSince: s.now(), //nolint:gosec // At most MaxOpinionModels.
	}); err != nil {
		return fmt.Errorf("insert job: %w", err)
	}
	return nil
}

// publishOpinion says that the task changed: a round is part of its page.
func publishOpinion(tx *Tx, taskID, projectID uuid.UUID) {
	tx.Publish(events.Event{Kind: events.KindTask, ID: taskID, TaskID: &taskID, ProjectID: &projectID})
}

func (s *Service) publishRound(ctx context.Context, tx *Tx, taskID uuid.UUID) error {
	task, err := tx.Queries().GetTask(ctx, taskID)
	if err != nil {
		return fmt.Errorf("load task: %w", err)
	}
	publishOpinion(tx, taskID, task.ProjectID)
	return nil
}

// lockOpinion locks the round of a job and then the job.
func lockOpinion(ctx context.Context, q *sqlcgen.Queries, jobID uuid.UUID) (sqlcgen.OpinionRound, sqlcgen.OpinionJob, error) {
	var round sqlcgen.OpinionRound
	job, err := q.GetOpinionJob(ctx, jobID)
	if err != nil {
		return round, job, fmt.Errorf("load job: %w", err)
	}
	round, err = q.GetOpinionRoundForUpdate(ctx, job.RoundID)
	if err != nil {
		return round, job, fmt.Errorf("lock round: %w", err)
	}
	job, err = q.GetOpinionJobForUpdate(ctx, jobID)
	if err != nil {
		return round, job, fmt.Errorf("lock job: %w", err)
	}
	return round, job, nil
}

// lockOpinionOfRun is lockOpinion for the job of a run. live tells whether the
// job still waits for this run.
func lockOpinionOfRun(ctx context.Context, q *sqlcgen.Queries, runID uuid.UUID) (round sqlcgen.OpinionRound, job sqlcgen.OpinionJob, live bool, err error) {
	ref, err := q.GetOpinionJobOfRun(ctx, runID)
	if db.IsNoRows(err) {
		return round, job, false, nil
	}
	if err != nil {
		return round, job, false, fmt.Errorf("find the job of the run: %w", err)
	}
	round, job, err = lockOpinion(ctx, q, ref.ID)
	if err != nil {
		return round, job, false, err
	}
	live = round.State == roundRunning && job.State == jobRunning && job.RunID != nil && *job.RunID == runID
	return round, job, live, nil
}

// placeOpinions starts the pending jobs on a runner of the project that may work
// on its repository, offers the choice, has a free slot and an account that may
// take the run. A model that no runner can run is left out. It runs after the
// tasks, so they get the slots first.
func (t *tick) placeOpinions(ctx context.Context, q *sqlcgen.Queries) error {
	cursor := sqlcgen.ListPendingOpinionJobsParams{PageSize: batch}
	rows, err := allRows(func() ([]sqlcgen.ListPendingOpinionJobsRow, error) { return q.ListPendingOpinionJobs(ctx, cursor) },
		func(last sqlcgen.ListPendingOpinionJobsRow) { cursor.AfterID = last.OpinionJob.ID })
	if err != nil {
		return fmt.Errorf("list pending opinion jobs: %w", err)
	}
	if len(rows) == 0 {
		return nil
	}
	strong, err := t.strongRun(ctx, q)
	if err != nil {
		return err
	}
	var errs []error
	for _, row := range rows {
		if err := t.placeOpinion(ctx, q, row, strong); err != nil {
			errs = append(errs, fmt.Errorf("place opinion job %s: %w", row.OpinionJob.ID, err))
		}
	}
	return errors.Join(errs...)
}

// strongRun is what writes the summary and the recommendation: the setting of
// the strong model of the orchestrator, whatever its mode, else default_run.
func (t *tick) strongRun(ctx context.Context, q *sqlcgen.Queries) (*gen.RunChoice, error) {
	set, err := q.GetOrchestratorTurnSettings(ctx)
	if err != nil && !db.IsNoRows(err) {
		return nil, fmt.Errorf("read the orchestrator: %w", err)
	}
	choice, err := workflow.ChoiceFromJSON(set.DecideRun)
	if err != nil || choice != nil {
		return choice, err
	}
	return t.defaultRun, nil
}

func (t *tick) placeOpinion(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.ListPendingOpinionJobsRow, strong *gen.RunChoice) error {
	job := row.OpinionJob
	choice, err := workflow.ChoiceFromJSON(job.Choice)
	if err != nil {
		return err
	}
	if strongJob(job.Kind) {
		choice = strong
	} else if choice == nil {
		choice = t.defaultRun
	}
	var choices []gen.RunChoice
	if choice != nil {
		choices = append(choices, *choice)
	}
	refs, missing := t.refsOfChoices(choices)
	if len(refs) == 0 {
		return t.s.leaveOut(ctx, job.ID, leftOutNoAccount, fmt.Sprintf("The provider account %q does not exist.", missing))
	}
	private, ok := t.private[row.ProjectID]
	if !ok {
		if private, err = q.GetProjectPrivate(ctx, row.ProjectID); err != nil {
			return fmt.Errorf("read the project: %w", err)
		}
		t.private[row.ProjectID] = private
	}
	// Paused runners too: a run waits for one that could take it. optionsOn
	// starts nothing on it.
	all, err := t.candidates(ctx, q, row.ProjectID, nil)
	if err != nil {
		return err
	}
	// The start frame of the run names no repository, so the runner cannot compare it with
	// its list: the server does.
	repo, repoErr := wire.ParseRepository(row.RepositoryUrl)
	runners := slices.DeleteFunc(slices.Clone(all), func(r *runnerState) bool { return !r.mayReadForOpinion(repo, repoErr == nil) })
	p := &placement{project: row.ProjectID, refs: refs, private: private}
	if opt := t.best(t.optionsOn(p, runners)); opt != nil {
		opt.c.busy++
		if err := t.s.startOpinion(ctx, job.ID, row.ProjectID, opt.r.id, t.startChoiceOf(opt), t.settings); err != nil {
			opt.c.busy--
			return err
		}
		return nil
	}
	reason := t.leftOutReason(p, runners)
	// An account may run it on a runner that the list took away.
	if reason == leftOutNoAccount && t.leftOutReason(p, all) != leftOutNoAccount {
		reason = leftOutNotListed
	}
	switch {
	case reason == leftOutNotListed:
		name := row.RepositoryUrl
		if repoErr == nil {
			name = repo.Slug()
		}
		return t.s.leaveOut(ctx, job.ID, reason, fmt.Sprintf("No runner with an account for it may take a run about %s. The repository is not on its list, or the runner is older and does not report its list.", name))
	case reason == leftOutNoAccount:
		return t.s.leaveOut(ctx, job.ID, reason, "No runner of the project has an account that may run it.")
	case reason == leftOutLimit && !strongJob(job.Kind):
		return t.s.leaveOut(ctx, job.ID, reason, "The accounts that may run it are at a limit.")
	case t.now.Sub(job.WaitingSince) >= opinionWait:
		// The pause is named only when it alone held the run.
		taking := slices.DeleteFunc(slices.Clone(runners), func(r *runnerState) bool { return !r.takesWork })
		if reason == "" && t.leftOutReason(p, taking) != "" {
			return t.s.leaveOut(ctx, job.ID, leftOutRunnerPaused, "It waited for 2 hours, and only a runner that is paused or outside its hours has an account that could run it.")
		}
		return t.s.leaveOut(ctx, job.ID, leftOutNoRunner, "No runner could take it for 2 hours.")
	}
	return nil
}

// mayReadForOpinion reports whether a run of an opinion round about the repository may be
// placed on the runner. parsed is false for an address that no list can allow. A runner
// that is away counts as possible: its list is unknown and it gets no run until it is back.
func (r *runnerState) mayReadForOpinion(repo wire.Repository, parsed bool) bool {
	if !r.connected {
		return true
	}
	if !r.reportsRepositories {
		return false
	}
	return len(r.repositories) == 0 || (parsed && wire.Policy{Repositories: r.repositories}.RepositoryAllowed(repo))
}

// leftOutReason says why no runner can run the choice: limit or no_account. It
// is empty while an account may run it, so that only a slot or a runner that is
// paused, away or not ready is missing.
func (t *tick) leftOutReason(p *placement, runners []*runnerState) string {
	limited := false
	for _, r := range runners {
		for _, ref := range p.refs {
			for _, c := range r.capacities {
				if c.account == "" || c.agentType != ref.agentType || !ref.takes(c.account) || c.slots <= 0 {
					continue
				}
				// A connected runner tells what it cannot run at all.
				if r.connected && ((c.login != "" && !r.further) || (!r.notReady && !r.types[c.agentType])) {
					continue
				}
				switch t.reasonFor(p, c, ref.model) {
				case "":
					return ""
				case ReasonLimitPause, ReasonBudgetSpent, ReasonBelowReserve:
					limited = true
				case ReasonBillingUnknown, ReasonAPIWithoutBudget, ReasonNotSignedIn, ReasonSignInKind, ReasonPublicProject, ReasonSameFamily,
					waitPaused, waitDependency, waitNoSlot, waitRunnerRefused, waitNoRunner, waitRunnerNotReady:
				}
			}
		}
	}
	if limited {
		return leftOutLimit
	}
	return leftOutNoAccount
}

// leaveOut ends a pending job that no runner will run and advances its round.
func (s *Service) leaveOut(ctx context.Context, jobID uuid.UUID, reason, detail string) error {
	return s.Do(ctx, func(tx *Tx) error {
		round, job, err := lockOpinion(ctx, tx.Queries(), jobID)
		if err != nil {
			return err
		}
		if round.State != roundRunning || job.State != jobPending {
			return nil
		}
		return s.endJob(ctx, tx, round, job, jobLeftOut, reason, detail)
	})
}

// endJob ends a job without a result, ends its session and advances the round.
// The caller holds the locks.
func (s *Service) endJob(ctx context.Context, tx *Tx, round sqlcgen.OpinionRound, job sqlcgen.OpinionJob, state, reason, detail string) error {
	detail = boundDetail(detail)
	if err := tx.Queries().EndOpinionJob(ctx, sqlcgen.EndOpinionJobParams{ID: job.ID, State: state, LeftOut: &reason, FailureDetail: &detail}); err != nil {
		return fmt.Errorf("end job: %w", err)
	}
	return s.jobEnded(ctx, tx, round, job)
}

// failRun ends the job of a run that gave no result. A model is left out, the
// summary and the recommendation failed.
func (s *Service) failRun(ctx context.Context, tx *Tx, round sqlcgen.OpinionRound, job sqlcgen.OpinionJob, reason, detail string) error {
	state := jobLeftOut
	if strongJob(job.Kind) {
		state = jobFailed
	}
	return s.endJob(ctx, tx, round, job, state, reason, detail)
}

func (s *Service) jobEnded(ctx context.Context, tx *Tx, round sqlcgen.OpinionRound, job sqlcgen.OpinionJob) error {
	if err := endOpinionSession(ctx, tx, job); err != nil {
		return err
	}
	if err := s.advanceRound(ctx, tx, round); err != nil {
		return err
	}
	tx.After(func(context.Context) { s.Wake() })
	return s.publishRound(ctx, tx, round.TaskID)
}

// advanceRound moves a running round on once every job of its stage ended. The
// caller holds the lock of the round.
func (s *Service) advanceRound(ctx context.Context, tx *Tx, round sqlcgen.OpinionRound) error {
	q := tx.Queries()
	jobs, err := q.ListOpinionJobs(ctx, round.ID)
	if err != nil {
		return fmt.Errorf("list jobs: %w", err)
	}
	kind := map[string]string{
		stageOpinions: brief.OpinionKindOpinion, stageSummary: brief.OpinionKindSummary,
		stageReactions: brief.OpinionKindReaction, stageRecommendation: brief.OpinionKindRecommendation,
	}[round.Stage]
	var done, all []sqlcgen.OpinionJob
	for _, j := range jobs {
		if j.Kind != kind {
			continue
		}
		if j.State == jobPending || j.State == jobRunning {
			return nil
		}
		all = append(all, j)
		if j.State == jobSucceeded {
			done = append(done, j)
		}
	}
	if len(all) == 0 {
		return nil
	}
	switch round.Stage {
	case stageOpinions:
		if len(done) < MinOpinionModels {
			return s.finishRound(ctx, tx, round, roundFailed, "Fewer than 2 models answered, so there is nothing to compare.")
		}
		if err := s.insertOpinionJob(ctx, q, round.ID, brief.OpinionKindSummary, 0, nil); err != nil {
			return err
		}
		return setStage(ctx, q, round.ID, stageSummary)
	case stageSummary:
		if len(done) == 0 {
			return s.finishRound(ctx, tx, round, roundFailed, "The summary is missing. "+deref(all[0].FailureDetail))
		}
		return s.summarized(ctx, tx, round, done[0], jobs)
	case stageReactions:
		if len(done) == 0 {
			// The recommendation of the summary stands.
			return s.finishRound(ctx, tx, round, roundDone, "")
		}
		return s.reacted(ctx, tx, round, done)
	default:
		if len(done) == 0 {
			return s.finishRound(ctx, tx, round, roundDone,
				"The recommendation after the reactions is missing, so the one of the summary stands. "+deref(all[0].FailureDetail))
		}
		a, err := storedAnswer(done[0])
		if err != nil {
			return err
		}
		if err := q.SetOpinionRoundRecommendation(ctx, sqlcgen.SetOpinionRoundRecommendationParams{ID: round.ID, Recommendation: a.Recommendation, Decision: a.Decision}); err != nil {
			return fmt.Errorf("store the recommendation: %w", err)
		}
		return s.finishRound(ctx, tx, round, roundDone, "")
	}
}

func storedAnswer(job sqlcgen.OpinionJob) (opinionAnswer, error) {
	var a opinionAnswer
	if err := json.Unmarshal(job.Result, &a); err != nil {
		return a, fmt.Errorf("read the result of a job: %w", err)
	}
	return a, nil
}

// summarized stores what the summary found and, with disputed points, asks
// every model that answered to react.
func (s *Service) summarized(ctx context.Context, tx *Tx, round sqlcgen.OpinionRound, summary sqlcgen.OpinionJob, jobs []sqlcgen.OpinionJob) error {
	q := tx.Queries()
	a, err := storedAnswer(summary)
	if err != nil {
		return err
	}
	agreed := []string{}
	for _, p := range a.Agreed {
		agreed = append(agreed, p.Statement)
	}
	disputed := []gen.OpinionDisputedPoint{}
	for _, p := range a.Disputed {
		point := gen.OpinionDisputedPoint{Id: p.ID, Statement: p.Statement, Positions: []gen.OpinionPosition{}}
		for _, pos := range p.Positions {
			point.Positions = append(point.Positions, gen.OpinionPosition{Number: pos.Number, Position: pos.Position})
		}
		slices.SortFunc(point.Positions, func(x, y gen.OpinionPosition) int { return x.Number - y.Number })
		disputed = append(disputed, point)
	}
	if err := setPoints(ctx, q, round.ID, agreed, disputed); err != nil {
		return err
	}
	if err := q.SetOpinionRoundRecommendation(ctx, sqlcgen.SetOpinionRoundRecommendationParams{ID: round.ID, Recommendation: a.Recommendation, Decision: a.Decision}); err != nil {
		return fmt.Errorf("store the recommendation: %w", err)
	}
	if len(disputed) == 0 {
		return s.finishRound(ctx, tx, round, roundDone, "")
	}
	for _, j := range jobs {
		if j.Kind == brief.OpinionKindOpinion && j.State == jobSucceeded {
			if err := s.insertOpinionJob(ctx, q, round.ID, brief.OpinionKindReaction, int(j.Number), j.Choice); err != nil {
				return err
			}
		}
	}
	return setStage(ctx, q, round.ID, stageReactions)
}

// reacted puts the reactions on the points and asks for the recommendation.
func (s *Service) reacted(ctx context.Context, tx *Tx, round sqlcgen.OpinionRound, done []sqlcgen.OpinionJob) error {
	q := tx.Queries()
	agreed, disputed, err := storedPoints(round)
	if err != nil {
		return err
	}
	for _, j := range done {
		a, err := storedAnswer(j)
		if err != nil {
			return err
		}
		for _, r := range a.Reactions {
			for i := range disputed {
				if disputed[i].Id != r.ID {
					continue
				}
				for k := range disputed[i].Positions {
					if disputed[i].Positions[k].Number == int(j.Number) {
						reaction, reason := r.Reaction, r.Reason
						disputed[i].Positions[k].Reaction, disputed[i].Positions[k].Reason = &reaction, &reason
					}
				}
			}
		}
	}
	if err := setPoints(ctx, q, round.ID, agreed, disputed); err != nil {
		return err
	}
	if err := s.insertOpinionJob(ctx, q, round.ID, brief.OpinionKindRecommendation, 0, nil); err != nil {
		return err
	}
	return setStage(ctx, q, round.ID, stageRecommendation)
}

func storedPoints(round sqlcgen.OpinionRound) ([]string, []gen.OpinionDisputedPoint, error) {
	var agreed []string
	var disputed []gen.OpinionDisputedPoint
	if err := json.Unmarshal(round.Agreed, &agreed); err != nil {
		return nil, nil, fmt.Errorf("read the agreed points: %w", err)
	}
	if err := json.Unmarshal(round.Disputed, &disputed); err != nil {
		return nil, nil, fmt.Errorf("read the disputed points: %w", err)
	}
	return agreed, disputed, nil
}

func setPoints(ctx context.Context, q *sqlcgen.Queries, roundID uuid.UUID, agreed []string, disputed []gen.OpinionDisputedPoint) error {
	a, err := json.Marshal(agreed)
	if err != nil {
		return fmt.Errorf("write the agreed points: %w", err)
	}
	d, err := json.Marshal(disputed)
	if err != nil {
		return fmt.Errorf("write the disputed points: %w", err)
	}
	if err := q.SetOpinionRoundPoints(ctx, sqlcgen.SetOpinionRoundPointsParams{ID: roundID, Agreed: a, Disputed: d}); err != nil {
		return fmt.Errorf("store the points: %w", err)
	}
	return nil
}

func setStage(ctx context.Context, q *sqlcgen.Queries, roundID uuid.UUID, stage string) error {
	if err := q.SetOpinionRoundStage(ctx, sqlcgen.SetOpinionRoundStageParams{ID: roundID, Stage: stage}); err != nil {
		return fmt.Errorf("set the stage: %w", err)
	}
	return nil
}

// finishRound ends a round as done, failed or canceled. Every end goes through
// it: the message that waited for the round of an approval goes out.
func (s *Service) finishRound(ctx context.Context, tx *Tx, round sqlcgen.OpinionRound, state, detail string) error {
	var d *string
	if detail != "" {
		v := boundDetail(detail)
		d = &v
	}
	if err := tx.Queries().FinishOpinionRound(ctx, sqlcgen.FinishOpinionRoundParams{ID: round.ID, State: state, FailureDetail: d}); err != nil {
		return fmt.Errorf("finish round: %w", err)
	}
	if round.TextSha256 != nil {
		if err := tx.Queries().ReleaseHeldNotifications(ctx, sqlcgen.ReleaseHeldNotificationsParams{TaskID: round.TaskID, At: s.now()}); err != nil {
			return fmt.Errorf("release the held notifications: %w", err)
		}
		if notifier := s.notify; notifier != nil {
			tx.After(func(context.Context) { notifier.Wake() })
		}
	}
	if obs, ok := s.observer.(OpinionObserver); ok {
		tx.After(func(context.Context) { obs.OpinionRoundFinished(state) })
	}
	if state == roundCanceled {
		return nil
	}
	return tx.wakeForRound(ctx, round.ID)
}

// wakeForRound wakes a turn about an ended round the orchestrator asked for, so
// that it answers in the conversation. A round of a person or of the server
// stays quiet there.
func (t *Tx) wakeForRound(ctx context.Context, roundID uuid.UUID) error {
	round, err := t.q.GetOpinionRound(ctx, roundID)
	if err != nil {
		return fmt.Errorf("load round: %w", err)
	}
	if !round.ByOrchestrator {
		return nil
	}
	return t.WakeOrchestrator(ctx, WakeEvent{Kind: WakeRoundEnded, TaskID: &round.TaskID, RoundID: &roundID})
}

// startOpinion starts the run of a pending job: it builds the brief, creates the
// session and the run, marks the job running and, after the commit, sends the
// start frame. When the frame cannot be sent the job waits again.
func (s *Service) startOpinion(ctx context.Context, jobID, projectID, runnerID uuid.UUID, choice startChoice, seen sqlcgen.Setting) error {
	var start RunStart
	var runID uuid.UUID
	// started is false when the job ended without a run: there is no frame to send.
	var started bool
	err := s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		if err := holdRunnerForRun(ctx, q, runnerID, s.now()); err != nil {
			return err
		}
		if err := holdSettings(ctx, q, &seen); err != nil {
			return err
		}
		if err := holdAllowed(ctx, q, projectID, runnerID); err != nil {
			return err
		}
		round, job, err := lockOpinion(ctx, q, jobID)
		if err != nil {
			return err
		}
		if round.State != roundRunning || job.State != jobPending {
			return errSkip
		}
		if err := holdCapacity(ctx, q, runnerID, choice); err != nil {
			return err
		}
		project, err := q.GetProjectOfTask(ctx, round.TaskID)
		if err != nil {
			return fmt.Errorf("look up the project of the round: %w", err)
		}
		if err := skipRefusedProject(ctx, q, runnerID, project, s.now()); err != nil {
			return err
		}
		text, err := s.opinionBrief(ctx, q, round, job)
		if errors.Is(err, brief.ErrOverBound) {
			return s.failRun(ctx, tx, round, job, leftOutFailed, "input over the bound")
		}
		if err != nil {
			return err
		}
		sessionID, err := s.opinionSession(ctx, tx, job, runnerID, choice)
		if err != nil {
			return err
		}
		next, err := q.NextAttempt(ctx, sessionID)
		if err != nil {
			return fmt.Errorf("next attempt: %w", err)
		}
		account, family := choice.account, choice.family
		full, hash, err := withReleaseRules(text)
		if err != nil {
			return err
		}
		runID, err = q.InsertRun(ctx, sqlcgen.InsertRunParams{
			SessionID: sessionID, Attempt: next.Attempt, Account: &account, Family: &family, Release: s.release, RulesHash: hash,
		})
		if err != nil {
			return fmt.Errorf("insert run: %w", err)
		}
		readToken := ""
		if access, err := q.GetRunnerReadAccess(ctx, runnerID); err != nil {
			return fmt.Errorf("load read access of the runner: %w", err)
		} else if access {
			tok, hash, err := token.GenerateRead()
			if err != nil {
				return fmt.Errorf("make read token: %w", err)
			}
			if err := q.SetRunReadToken(ctx, sqlcgen.SetRunReadTokenParams{RunID: runID, Hash: hash}); err != nil {
				return fmt.Errorf("store read token: %w", err)
			}
			readToken = tok
		}
		if err := q.StartOpinionJob(ctx, sqlcgen.StartOpinionJobParams{ID: job.ID, RunID: &runID}); err != nil {
			return fmt.Errorf("mark job running: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindRun, ID: runID})
		if err := s.publishRound(ctx, tx, round.TaskID); err != nil {
			return err
		}
		if s.observer != nil {
			wait, agentType := max(s.now().Sub(job.WaitingSince), 0), choice.agentType
			obs := s.observer
			tx.After(func(context.Context) { obs.RunStarted(agentType, wait) })
		}
		start = RunStart{
			RunID: runID, SessionID: sessionID, OpinionJobID: job.ID, StepKey: opinionSteps[job.Kind].key,
			AgentType: choice.agentType, Model: choice.model, Thinking: choice.thinking, Account: choice.account, Login: choice.login, Brief: full,
			TimeoutSeconds: opinionTimeout, Cols: terminalCols, Rows: terminalRows, ReadToken: readToken,
		}
		started = true
		return nil
	})
	if err == errSkip { //nolint:errorlint // The sentinel is returned as it is.
		return nil
	}
	if err != nil || !started {
		return err
	}
	if s.hub == nil {
		return s.opinionNotSent(ctx, runID, "No runner hub is connected.")
	}
	if err := s.hub.StartRun(ctx, runnerID, start); err != nil {
		return s.opinionNotSent(ctx, runID, err.Error())
	}
	return nil
}

// opinionBrief writes the brief of a job from what its round holds. The job of
// an opinion gets the subject alone, so it sees no other answer.
func (s *Service) opinionBrief(ctx context.Context, q *sqlcgen.Queries, round sqlcgen.OpinionRound, job sqlcgen.OpinionJob) (string, error) {
	in := brief.OpinionInput{Kind: job.Kind, Subject: round.Subject, Number: int(job.Number)}
	if job.Kind == brief.OpinionKindOpinion {
		return brief.BuildOpinion(in)
	}
	jobs, err := q.ListOpinionJobs(ctx, round.ID)
	if err != nil {
		return "", fmt.Errorf("list jobs: %w", err)
	}
	for _, j := range jobs {
		if j.Kind != brief.OpinionKindOpinion {
			continue
		}
		if j.State != jobSucceeded {
			in.Missing++
			continue
		}
		// The summary reads every answer, a reaction its own one.
		if job.Kind == brief.OpinionKindSummary || (job.Kind == brief.OpinionKindReaction && j.Number == job.Number) {
			a, err := storedAnswer(j)
			if err != nil {
				return "", err
			}
			in.Opinions = append(in.Opinions, brief.OpinionText{Number: int(j.Number), Text: a.Comment})
		}
	}
	if job.Kind == brief.OpinionKindSummary {
		return brief.BuildOpinion(in)
	}
	agreed, disputed, err := storedPoints(round)
	if err != nil {
		return "", err
	}
	if job.Kind == brief.OpinionKindRecommendation {
		agreed, disputed = ShownPoints(agreed, disputed)
		in.Agreed, in.Recommendation, in.Decision = agreed, deref(round.Recommendation), deref(round.Decision)
	}
	for _, p := range disputed {
		point := brief.OpinionPoint{ID: p.Id, Statement: p.Statement}
		for _, pos := range p.Positions {
			bp := brief.OpinionPosition{Number: pos.Number, Position: pos.Position, Reason: deref(pos.Reason)}
			if pos.Reaction != nil {
				bp.Reaction = string(*pos.Reaction)
			}
			point.Positions = append(point.Positions, bp)
		}
		in.Points = append(in.Points, point)
	}
	return brief.BuildOpinion(in)
}

// opinionSession returns the alive session of the job on the runner, or a new
// one. A session on another runner ends: a run of a round is a fresh start
// anywhere.
func (s *Service) opinionSession(ctx context.Context, tx *Tx, job sqlcgen.OpinionJob, runnerID uuid.UUID, choice startChoice) (uuid.UUID, error) {
	q := tx.Queries()
	step := opinionSteps[job.Kind]
	alive, err := q.GetAliveOpinionSession(ctx, sqlcgen.GetAliveOpinionSessionParams{OpinionJobID: &job.ID, StepKey: step.key})
	switch {
	case err == nil && alive.RunnerID == runnerID && alive.AgentType == choice.agentType && alive.Account == choice.account && alive.Login == choice.login && alive.Model == choice.model && alive.Thinking == choice.thinking:
		return alive.ID, nil
	case err == nil:
		if err := q.EndSession(ctx, alive.ID); err != nil {
			return uuid.Nil, fmt.Errorf("end session: %w", err)
		}
	case !db.IsNoRows(err):
		return uuid.Nil, fmt.Errorf("load session: %w", err)
	}
	id, err := q.InsertOpinionSession(ctx, sqlcgen.InsertOpinionSessionParams{
		OpinionJobID: &job.ID, StepKey: step.key, StepName: step.name, RunnerID: runnerID,
		Account: choice.account, Login: choice.login, AgentType: choice.agentType, Model: choice.model, Thinking: choice.thinking,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert session: %w", err)
	}
	tx.Publish(events.Event{Kind: events.KindSession, ID: id})
	return id, nil
}

// opinionNotSent undoes a run whose start frame could not be sent: the run is
// lost, the session ends and the job waits again without counting an attempt.
func (s *Service) opinionNotSent(ctx context.Context, runID uuid.UUID, detail string) error {
	s.logger.WarnContext(ctx, "start frame of an opinion not sent", "run_id", runID, "error", detail)
	return s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		if err := tx.endUnsentRun(ctx, runID, unsentDetail); err != nil {
			return err
		}
		// The round and the job before the session, in the order
		// CancelOpinionRound takes them.
		round, job, live, err := lockOpinionOfRun(ctx, q, runID)
		if err != nil {
			return err
		}
		if err := q.EndSessionOfRunIfUnstarted(ctx, runID); err != nil {
			return fmt.Errorf("end session: %w", err)
		}
		if !live {
			return nil
		}
		tx.Publish(events.Event{Kind: events.KindRun, ID: runID})
		return s.requeueOpinion(ctx, tx, round, job, unsentDetail, 1, job.Interruptions)
	})
}

// requeueOpinion puts a job back to pending after a failed run. The session
// stays alive, so the repeat is attempt 2 of the same session. A run whose
// attempt is given back (refund) does not restart the wait: a runner that
// refuses every start, or an account that is always at its limit, would
// otherwise keep the round running for ever.
func (s *Service) requeueOpinion(ctx context.Context, tx *Tx, round sqlcgen.OpinionRound, job sqlcgen.OpinionJob, detail string, refund, interruptions int32) error {
	detail = boundDetail(detail)
	since := s.now()
	if refund > 0 && interruptions <= job.Interruptions {
		since = job.WaitingSince
	}
	if err := tx.Queries().RequeueOpinionJob(ctx, sqlcgen.RequeueOpinionJobParams{
		ID: job.ID, FailureDetail: &detail, Refund: refund, Interruptions: interruptions, WaitingSince: since,
	}); err != nil {
		return fmt.Errorf("requeue job: %w", err)
	}
	tx.After(func(context.Context) { s.Wake() })
	return s.publishRound(ctx, tx, round.TaskID)
}

// opinionFinished handles the end of the run of a job. A failed run repeats
// once, an invalid result does not: the same input would give the same refusal.
// A usage limit pauses the account and gives the attempt back.
func (r *ReportsHandler) opinionFinished(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow, fin RunFinished, forced *failure) error {
	s := r.s
	q := tx.Queries()
	round, job, live, err := lockOpinionOfRun(ctx, q, run.ID)
	if err != nil {
		return err
	}
	if live && fin.SignedOut {
		if err := r.signOut(ctx, tx, run); err != nil {
			return err
		}
	}
	tx.Publish(events.Event{Kind: events.KindRun, ID: run.ID})
	end := func(state string, outcome *string, f *failure) error {
		p := sqlcgen.EndRunParams{ID: run.ID, State: state, Outcome: outcome, ExitCode: toInt32(fin.ExitCode)}
		if f != nil {
			p.FailureDetail = &f.detail
			if state == "failed" {
				p.Failure = &f.kind
			}
		}
		return tx.endRun(ctx, p)
	}
	if fin.Stopped {
		if err := end("stopped", nil, nil); err != nil || !live {
			return err
		}
		return s.failRun(ctx, tx, round, job, leftOutStopped, "The run was stopped.")
	}
	if !live {
		return end("stopped", nil, &failure{kind: "runner_error", detail: "The round moved on while the run was alive."})
	}
	if forced == nil && interrupted(fin) {
		detail := interruptionDetail(fin)
		if err := end("lost", nil, &failure{detail: detail}); err != nil {
			return err
		}
		return s.interruptedOpinion(ctx, tx, round, job, detail)
	}
	f := classify(fin)
	if forced != nil {
		f = forced
	}
	if f != nil {
		if err := end("failed", nil, f); err != nil {
			return err
		}
		if f.usageLimit {
			if err := r.pause(ctx, q, run, fin.UsageLimitUntil); err != nil {
				return err
			}
			tx.Publish(events.Event{Kind: events.KindScheduler})
			return s.requeueOpinion(ctx, tx, round, job, f.detail, 1, 0)
		}
		if f.kind != "invalid_result" && job.Attempts < maxFailures {
			return s.requeueOpinion(ctx, tx, round, job, f.detail, 0, 0)
		}
		return s.failRun(ctx, tx, round, job, leftOutFailed, f.detail)
	}

	answer, perr := parseOpinionResult(job.Kind, *fin.Result)
	if perr == nil && answer.Outcome != outcomeBlocked {
		perr = checkOpinionAnswer(ctx, q, round, job, answer)
	}
	var invalid *errInvalidResult
	if errors.As(perr, &invalid) {
		f := &failure{kind: "invalid_result", detail: invalid.detail}
		if err := end("failed", nil, f); err != nil {
			return err
		}
		return s.failRun(ctx, tx, round, job, leftOutFailed, f.detail)
	}
	if perr != nil {
		return perr
	}
	if err := end("succeeded", &answer.Outcome, nil); err != nil {
		return err
	}
	if answer.Outcome == outcomeBlocked {
		return s.failRun(ctx, tx, round, job, leftOutFailed, "Blocked: "+answer.Comment)
	}
	raw, err := json.Marshal(answer)
	if err != nil {
		return fmt.Errorf("write the result: %w", err)
	}
	if err := q.SucceedOpinionJob(ctx, sqlcgen.SucceedOpinionJobParams{ID: job.ID, Result: raw}); err != nil {
		return fmt.Errorf("store the result: %w", err)
	}
	return s.jobEnded(ctx, tx, round, job)
}

// checkOpinionAnswer checks a result against what its round holds.
func checkOpinionAnswer(ctx context.Context, q *sqlcgen.Queries, round sqlcgen.OpinionRound, job sqlcgen.OpinionJob, answer opinionAnswer) error {
	switch job.Kind {
	case brief.OpinionKindSummary:
		jobs, err := q.ListOpinionJobs(ctx, round.ID)
		if err != nil {
			return fmt.Errorf("list jobs: %w", err)
		}
		var numbers []int
		for _, j := range jobs {
			if j.Kind == brief.OpinionKindOpinion && j.State == jobSucceeded {
				numbers = append(numbers, int(j.Number))
			}
		}
		return checkSummary(answer, numbers)
	case brief.OpinionKindReaction:
		_, disputed, err := storedPoints(round)
		if err != nil {
			return err
		}
		return checkReactions(answer, disputed)
	}
	return nil
}

// loseOpinionRun ends the run of a job that was lost. A runner that stayed away
// fails the job. A run the runner does not list was interrupted, and a run that
// never started repeats like a failed run.
func (s *Service) loseOpinionRun(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow, detail string, loss Loss) error {
	d := detail
	if err := tx.endRun(ctx, sqlcgen.EndRunParams{ID: run.ID, State: "lost", FailureDetail: &d}); err != nil {
		return err
	}
	tx.Publish(events.Event{Kind: events.KindRun, ID: run.ID})
	round, job, live, err := lockOpinionOfRun(ctx, tx.Queries(), run.ID)
	if err != nil || !live {
		return err
	}
	if loss == LossNotReported {
		return s.interruptedOpinion(ctx, tx, round, job, detail)
	}
	if loss != LossRunnerAway && job.Attempts < maxFailures {
		return s.requeueOpinion(ctx, tx, round, job, detail, 0, 0)
	}
	return s.failRun(ctx, tx, round, job, leftOutFailed, detail)
}

// interruptedOpinion repeats the job of a run that ended with its runner. It
// counts no attempt, and the third in a row ends the job.
func (s *Service) interruptedOpinion(ctx context.Context, tx *Tx, round sqlcgen.OpinionRound, job sqlcgen.OpinionJob, detail string) error {
	if n := job.Interruptions + 1; n >= maxInterruptions {
		return s.failRun(ctx, tx, round, job, leftOutFailed, interruptedTooOften(n, detail))
	}
	return s.requeueOpinion(ctx, tx, round, job, detail, 1, job.Interruptions+1)
}

// refusedOpinion puts the job of a run the runner refused back in the queue.
// The refusal is no failure: the attempt is given back.
func (s *Service) refusedOpinion(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow, detail string) error {
	tx.Publish(events.Event{Kind: events.KindRun, ID: run.ID})
	round, job, live, err := lockOpinionOfRun(ctx, tx.Queries(), run.ID)
	if err != nil || !live {
		return err
	}
	return s.requeueOpinion(ctx, tx, round, job, detail, 1, job.Interruptions)
}

// boundDetail bounds the failure detail of a run, which the database holds up
// to 4000 characters.
func boundDetail(s string) string {
	r := []rune(bound(s))
	if len(r) > 4000 {
		r = r[:4000]
	}
	return string(r)
}
