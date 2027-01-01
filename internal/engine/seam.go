// SPDX-License-Identifier: Elastic-2.0

// Package engine decides what happens to a task: the one transition function,
// the scheduler, the handling of run and check results and the brief.
package engine

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// Hub is what the engine needs from the runner hub. The hub implements it.
// Every method only sends or queues a frame. It never blocks on the runner
// and never changes task state.
type Hub interface {
	// Connected lists the runners with a live connection and the agent
	// types each one reported.
	Connected() []ConnectedRunner
	// StartRun sends a start frame. ErrRunnerGone when the runner has no
	// live connection.
	StartRun(ctx context.Context, runnerID uuid.UUID, start RunStart) error
	// StopRun asks the runner to stop a run. No error when the run is unknown.
	StopRun(ctx context.Context, runnerID, runID uuid.UUID) error
	// StartCheck sends a check frame. ErrRunnerGone as above.
	StartCheck(ctx context.Context, runnerID uuid.UUID, check CheckStart) error
	// CancelCheck ends a check on the runner.
	CancelCheck(ctx context.Context, runnerID, checkID uuid.UUID) error
	// Cleanup asks the runner to remove the workspace of a task. The hub
	// repeats it after a reconnect until the runner confirmed, but not while
	// the task is open and the runner has it bound or keeps its workspace.
	Cleanup(ctx context.Context, runnerID, taskID uuid.UUID, taskNumber int64, branch string) error
	// CleanupIfPushed is Cleanup for a workspace the runner removes only when it
	// holds no work the remote lacks. A runner that cannot check gets nothing.
	CleanupIfPushed(ctx context.Context, runnerID, taskID uuid.UUID, taskNumber int64, branch string) error
}

// ConnectedRunner is a runner with a live connection.
type ConnectedRunner struct {
	ConnectionID uuid.UUID
	ID           uuid.UUID
	AgentTypes   []string
	// Accounts tells that the runner can use further accounts of one program, each with a
	// login directory of its own.
	Accounts bool
	// ChecksCleanup tells that the runner can check a workspace for work that is
	// not pushed before it removes it.
	ChecksCleanup bool
	// ReportsRepositories tells that the runner said which repositories it serves. A runner
	// that did not gets no run of an opinion round. It still gets runs and checks of
	// tasks and compares the repository by itself.
	ReportsRepositories bool
	// Repositories is that list, "owner" or "owner/repository". Empty: every repository.
	// The scheduler places runs of tasks, opinion runs and checks of tasks without a
	// runner by it.
	Repositories []string
}

// RunStart mirrors the frame RunnerStart of the API contract.
type RunStart struct {
	PublicationHelper                                bool
	PictureHelper                                    bool
	PrepareRebase                                    bool
	Sections                                         map[string]int64
	CommandOutputChars                               int
	RunWarningTokens, RunStopTokens, TaskLimitTokens int64
	RunID, SessionID, TaskID                         uuid.UUID
	// Lease is the lease of the task for this run.
	Lease      int64
	TaskNumber int64
	// Branch is the branch of the task. BranchPushed tells that it is on the remote.
	Branch            string
	BranchPushed      bool
	PendingPushCommit string
	// InitiativeID is set instead of TaskID for a run without a task: it has no
	// repository and no branch. It is the key of the scratch directory of the
	// run. The name is from the chats of earlier releases.
	InitiativeID uuid.UUID
	// TurnID is set for a turn of the orchestrator. It has no task, no
	// repository and no branch, and runs in a scratch directory like a turn.
	TurnID uuid.UUID
	// OpinionJobID is set for a run of an opinion round. It has no task, no
	// repository and no branch either, and runs in a scratch directory.
	OpinionJobID uuid.UUID
	// UsageReviewID is set for the run of a usage review. It has no task, no
	// repository and no branch either, and runs in a scratch directory.
	UsageReviewID uuid.UUID
	StepKey       string
	Resume        bool
	// Push says the runner pushes the branch after the step.
	Push bool
	// PushRule is what the runner checks right before the push.
	PushRule      gen.PushRule
	RepositoryURL string
	DefaultBranch string
	AgentType     string
	// Login is the login directory of the account, empty for the default login.
	Login string
	Model string
	// Thinking is the thinking level of the choice. Empty is the default of the program.
	Thinking string
	// Account is the provider account of the run.
	Account        string
	Brief          string
	TimeoutSeconds int
	Cols, Rows     int
	// ReadonlyRepositories are the repositories of the other projects the
	// agent may read.
	ReadonlyRepositories []ReadonlyRepository
	// IndexRepositories are the repositories whose decision records and concept
	// the runner reports.
	IndexRepositories []IndexRepository
	// ReadToken is the read token of the run for the API, in plain text. It is
	// empty when the runner does not allow read access. It is sent in the start
	// frame only and never stored or logged: the server keeps its hash.
	ReadToken string
}

// IndexRepository is a repository whose index a runner reports.
type IndexRepository struct {
	URL string
	// Commit is the commit of the stored index, empty when there is none.
	Commit string
}

// ReadonlyRepository is a repository of another project.
type ReadonlyRepository struct {
	URL, DefaultBranch string
}

// CheckStart mirrors the frame RunnerCheck.
type CheckStart struct {
	CheckID, TaskID uuid.UUID
	Action          string
	RepositoryURL   string
	PullRequestURL  string
	TimeoutSeconds  int
	// Lease is the lease of the task for this check.
	Lease int64
}

// ChangedLines are the added and removed lines of a merged pull request.
type ChangedLines struct {
	Added, Removed int32
}

// Reports is what the hub tells the engine. The engine implements it.
// Every method is idempotent: the hub may call it again after a reconnect.
// A method returns only after the database transaction committed, so the hub
// may acknowledge the frame to the runner afterwards.
type Reports interface {
	// RunnerConnected is called after a valid hello. liveRuns, finishedRuns,
	// checks and workspaces are what the runner reported. The engine decides
	// what is lost, what must be stopped, what must be sent again, and
	// returns those decisions. A clean-up the runner has not confirmed is sent
	// again, but not while the task is open and the runner has it bound or keeps
	// its workspace.
	RunnerConnected(ctx context.Context, runnerID uuid.UUID, hello Hello) (Reconcile, error)
	// RunnerDisconnected is called when the connection ended.
	RunnerDisconnected(ctx context.Context, runnerID uuid.UUID)
	// RunStarted is called for a started frame.
	RunStarted(ctx context.Context, runID uuid.UUID, lease int64) error
	// RunRefused is called for a refused frame of the runner of the run: the
	// agent never started. It returns false when the frame changed nothing: the
	// run is unknown, belongs to another runner or is not starting any more.
	RunRefused(ctx context.Context, runnerID, runID uuid.UUID, refusal Refusal) (bool, error)
	// RunnerReady is called for a ready frame: the check of the runner passed.
	RunnerReady(ctx context.Context, runnerID uuid.UUID) error
	// SecretCaught is called for a secret_caught frame of the runner of the run.
	// A frame of another runner and a repeated one change nothing.
	SecretCaught(ctx context.Context, runnerID, runID uuid.UUID, caught SecretCatch) error
	// RunFinished is called for a finished frame, after the hub stored all
	// output up to OutputSize. The engine validates the result and moves the task.
	RunFinished(ctx context.Context, runID uuid.UUID, finished RunFinished) error
	// CheckFinished is called for a check_finished frame. A lease lower than the
	// lease of the task makes the answer stale: it changes nothing. conflict marks
	// a failure whose only cause is a conflict with the default branch. lines are
	// the changed lines of the merged pull request, nil when the runner sent none.
	CheckFinished(ctx context.Context, checkID uuid.UUID, lease int64, outcome, detail string, conflict bool, lines *ChangedLines) error
	// Confirm answers whether the runner is still responsible for the task
	// before it pushes or merges. ok is true only when the task is bound to the
	// runner, its lease is the lease asked about and its live run, or for a
	// merge its open merge_pull_request check, is on that runner. Every run and
	// check has its own lease, so that is the one that asks. reason says why not.
	Confirm(ctx context.Context, runnerID, taskID uuid.UUID, lease int64, effect string, intent PushIntent) (ok bool, reason string, err error)
	// CheckRepeating is called for a check_repeat frame: the failed checks of
	// a pending check run again, or with no name none does any more.
	CheckRepeating(ctx context.Context, checkID uuid.UUID, names []string) error
	// Wake is called when a connection became ready for runs.
	Wake()
	// CleanupFinished is called for a cleanup_finished frame. kept says that the
	// runner checked the workspace and keeps it.
	CleanupFinished(ctx context.Context, runnerID, taskID uuid.UUID, kept bool) error
}

// SecretCatch is the report of a runner about a secret it found in a run.
type SecretCatch struct {
	// Place is output, result, error or commit.
	Place string
	// Source is github_login, runner_token, run_token, variable or pattern.
	Source string
	// Name is the variable or the kind of token, or empty.
	Name string
}

// Hello is what a runner reports after it connected.
type Hello struct {
	Version      string
	AgentTypes   []string
	Problems     []string
	LiveRuns     []uuid.UUID
	FinishedRuns []uuid.UUID
	Checks       []uuid.UUID
	Workspaces   []uuid.UUID
	// PendingCleanups are the tasks whose clean-up the runner has not
	// confirmed. The hub fills it, the runner does not report it.
	PendingCleanups []uuid.UUID
}

// Reconcile is the answer to a hello.
type Reconcile struct {
	StopRuns     []uuid.UUID  // runs the runner has and the server no longer wants
	LostRuns     []uuid.UUID  // runs the runner does not list: no start of them may follow
	ResendChecks []CheckStart // pending checks the runner does not list
	CleanupTasks []CleanupTask
	SkipCleanups []uuid.UUID // pending clean-ups the hub must not send
}

// CleanupTask names a workspace the runner must remove.
type CleanupTask struct {
	// KeepUnpushed leaves the workspace when it holds work the remote lacks.
	KeepUnpushed bool
	TaskID       uuid.UUID
	TaskNumber   int64
	Branch       string
}

// RunFinished is the finished frame of a run.
type RunFinished struct {
	CheckedHead         string
	StoppedByTokenLimit bool
	SignedOut           bool
	ExitCode            *int
	OutputSize          int64
	TimedOut            bool
	Stopped             bool
	// Interrupted tells that the runner shut down or restarted during the run.
	Interrupted     bool
	UsageLimit      bool
	UsageLimitUntil *time.Time
	Result          *string // raw content of the result file
	Error           *string
	// BranchMoved is nil when the runner did not say.
	BranchMoved *bool
	// Pushed tells whether the branch of the task is on the remote after the
	// run. Nil counts as pushed.
	Pushed *bool
	// MovedTipPushed tells that the tip moved and that the remote branch holds
	// it after the run. Nil when the runner did not say.
	MovedTipPushed *bool
	// DiffIdentity is the identity of the hand-written diff of the branch. Nil
	// when the runner did not say.
	DiffIdentity *string
	// ChangeIdentity identifies the added and removed lines of the task alone.
	// Nil when the runner did not say.
	ChangeIdentity *string
	// Lease is the lease of the start frame. A lower number than the lease of
	// the task is stale.
	Lease int64
	// PushedCommit is the commit of the task branch on the remote, nil when the
	// runner did not say.
	PushedCommit *string
	VerifiedPush string
	FailedPushes []string
}

// Refusal is what a runner says about a run it will not start.
type Refusal struct {
	Reason string
	// Host is set when the failure is one of the host: the runner is not ready
	// until RunnerReady.
	Host *HostFailure
	// Repository says that the check of the repository failed, without an error
	// of the host.
	Repository bool
}

// RefusalHoldOff is how long the scheduler gives a runner no run after it
// refused one, or no run of the project when the check of its repository
// failed, unless the runner connects again before.
const RefusalHoldOff = 10 * time.Minute

// HostFailure is an error of the host of a runner, as a refused frame names it.
type HostFailure struct {
	Cause gen.RunnerNotReadyCause
	// RepositoryURL is the repository that failed, empty when none did.
	RepositoryURL string
	// Push says that the push to the repository failed.
	Push bool
}

// ErrRunnerGone is returned when the runner has no live connection.
var ErrRunnerGone = errors.New("the runner has no live connection")

// PushIntent identifies the update a live run asks to make.
type PushIntent struct {
	RunID          *uuid.UUID
	Branch, Commit string
}

// Optional during runner upgrades. A pending comparison never occupies a run slot.
type comparisonHub interface {
	PreReview(uuid.UUID, string, gen.RunnerPreReview) (gen.RunnerPreReviewFinished, bool)
}
