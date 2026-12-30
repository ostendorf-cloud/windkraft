// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// States and step statuses of a task, as stored.
const (
	StateBacklog        = "backlog"
	StateNew            = "new"
	StateActive         = "active"
	StateNeedsAttention = "needs_attention"
	StateDone           = "done"
	StateCanceled       = "canceled"

	StatusWaiting          = "waiting"
	StatusRunning          = "running"
	StatusWaitingForPerson = "waiting_for_person"
	StatusChecking         = "checking"
)

// The reasons a task needs attention, as stored.
const (
	ReasonRunFailed    = "run_failed"
	ReasonVisitLimit   = "visit_limit"
	ReasonStepMissing  = "step_missing"
	ReasonStopped      = "stopped"
	ReasonRunnerLost   = "runner_lost"
	ReasonCheckTimeout = "check_timeout"
	ReasonCheckError   = "check_error"
	ReasonAgentBlocked = "agent_blocked"
	// ReasonLimitReached stops a task that used its cost, run or run time limit.
	ReasonLimitReached = "limit_reached"
	// ReasonDependencyCanceled stops a held task whose dependency was canceled.
	ReasonDependencyCanceled = "dependency_canceled"
	// ReasonBriefTooLarge stops a task whose start frame is above the limit of
	// a frame. The answers of people are never cut, so it would stay above it.
	ReasonBriefTooLarge = "brief_too_large"
)

// Who created a task.
const (
	CreatorUser  = "user"
	CreatorAgent = "agent"
	// CreatorSource marks a task that an incoming item started by itself.
	CreatorSource = "source"
	// CreatorOrchestrator acts for a person: its tasks count as those of one.
	CreatorOrchestrator = "orchestrator"
	// CreatorSystem is the server itself: it files the repair task of a red
	// default branch.
	CreatorSystem = "system"
)

// forPerson reports whether a task of this creator counts as the task of a
// person. The orchestrator acts for one, and otherwise it would approve its own
// task after an extra run.
func forPerson(createdBy string) bool {
	return createdBy == CreatorUser || createdBy == CreatorOrchestrator
}

// maxFailures is how many failed runs of one step end the repeat: the first
// failure repeats the run, the second moves the task to needs attention.
const maxFailures = 2

// maxInterruptions is how many interruptions of one step in a row end the
// repeat: then a person looks.
const maxInterruptions = 3

// maxUncountedReturns is how often a task may go back without counting visits,
// for a conflict with the default branch, for an outdated approval or without a
// change of its own: then a person looks.
const maxUncountedReturns = 10

// Task is the part of a task the decision needs. The decision never touches
// the database: it reads this snapshot and returns the new one.
type Task struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	Number    int64
	// Branch is the branch of the task, deleted from the runner with its workspace.
	Branch    string
	Priority  string
	CreatedBy string
	// BacklogByOrchestrator says that the orchestrator put the task into the
	// backlog, so it may start it.
	BacklogByOrchestrator bool

	State        string
	StepKey      *string
	StepStatus   *string
	EntryStepKey *string
	StepEntered  *time.Time

	RunnerID *uuid.UUID
	// Lease rises with every run and every check, and when the task is bound to
	// another runner or unbound. A report or a request with a lower number is
	// stale.
	Lease int64
	// UnsavedWork is true when a finished step may have left work that is only
	// on the runner: the branch is not pushed, a step that may push ended with
	// a result and the newest judged run is not one that succeeded.
	UnsavedWork    bool
	PullRequestURL *string
	CurrentRunID   *uuid.UUID

	AttentionReason *string
	AttentionDetail *string
	AttentionAt     *time.Time
	// AttentionAudience is who acts next on a waiting item, PersonReason why it
	// needs a person and PassedOnReason what the one who passed it on wrote.
	AttentionAudience gen.AttentionAudience
	PersonReason      *gen.PersonReason
	PassedOnReason    *string
	// NoReactionSince is when the clock of an item started that went to a person
	// without a reaction of the orchestrator.
	NoReactionSince *time.Time
	// AttentionLevel is how urgent the waiting item is. Nil while nothing waits.
	AttentionLevel *Level

	DeferredState      *string
	DeferredStepStatus *string

	// Visits, Failures and Interruptions count per step key.
	Visits   map[string]int
	Failures map[string]int
	// Interruptions counts the runs of a step in a row that ended because the
	// runner shut down, restarted or was lost.
	Interruptions map[string]int
	// ConflictReturns counts the returns without visits per step that caused
	// them, by cause.
	ConflictReturns map[string]ReturnCounts
	// ConflictRound is the step whose round without visits is open, or empty. A
	// conflict, an outdated approval or a return that left the change of the
	// task as it was starts one.
	ConflictRound string
	// OpenReturn is the step that sent the task back while the server does not
	// know yet how the return counts, or empty. The next judging step decides.
	OpenReturn string
	// Reviewed is what each judging step last reviewed without a finding.
	Reviewed map[string]Reviewed
	// Approvals are the approvals of judging steps per step key, each with the
	// identity of the diff it saw.
	Approvals map[string]Approval
	// QuestionCount is how many questions the last agent step kept.
	QuestionCount int
	// Questions are those questions, for the comment of the answers.
	Questions []gen.Question
	// CancelReason is why a person canceled the task, if they said so.
	CancelReason *string
	// OpenRequestID is the pending request for a person, if any.
	OpenRequestID *uuid.UUID
	// PendingCheckID is the check that waits for the runner, if any.
	PendingCheckID *uuid.UUID
	// OnPausedRunner says that the runner of the task is paused and got no
	// pending check of it.
	OnPausedRunner bool
	// KeptOnRunner says that the task stays with a runner that did not start its
	// run, because an automatic move never widens read access.
	KeptOnRunner bool

	// Dependencies are the links that are not waived to tasks that are not done.
	Dependencies []Dependency
	// Held says that a dependency holds the task on its queue step. Only
	// Actions reads it, the transitions work it out from the steps.
	Held bool
	// OnHold says that a person or the orchestrator holds the task. Only Actions
	// reads it.
	OnHold bool
}

// Approval is what a judging step approved.
type Approval struct {
	// Identity is the identity of the hand-written diff the step approved.
	Identity string
	// Outcome is the outcome the step gave.
	Outcome string
}

// ReturnCounts counts the returns without visits of one step.
type ReturnCounts struct {
	// Conflict: a conflict with the default branch.
	Conflict int
	// Outdated: the step left a diff that was not the approved one.
	Outdated int
	// Unchanged: a red check or a return after which the change of the task was
	// the reviewed one.
	Unchanged int
}

// Reviewed is what a judging step saw when it approved, or asked only for a
// rebase.
type Reviewed struct {
	// Commit is the commit of the task branch on the remote.
	Commit string
	// Change identifies the added and removed lines of the task, empty when the
	// runner did not say.
	Change string
}

// Clone returns a copy whose maps can change without touching the original.
func (t Task) Clone() Task {
	t.Visits = copyCounts(t.Visits)
	t.Failures = copyCounts(t.Failures)
	t.Interruptions = copyCounts(t.Interruptions)
	returns := make(map[string]ReturnCounts, len(t.ConflictReturns)+1)
	maps.Copy(returns, t.ConflictReturns)
	t.ConflictReturns = returns
	reviewed := make(map[string]Reviewed, len(t.Reviewed)+1)
	maps.Copy(reviewed, t.Reviewed)
	t.Reviewed = reviewed
	approvals := make(map[string]Approval, len(t.Approvals)+1)
	maps.Copy(approvals, t.Approvals)
	t.Approvals = approvals
	return t
}

func copyCounts(m map[string]int) map[string]int {
	out := make(map[string]int, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	return out
}

// CommandKind names what happens to a task.
type CommandKind string

// The commands of the transition function. Every path that changes a task
// uses one of them: the handlers, the results of runs and checks, the
// answers of people, the scheduler and the change of a workflow.
const (
	CmdStart           CommandKind = "start"            // the scheduler starts a task in new
	CmdDefer           CommandKind = "defer"            // to the backlog
	CmdActivate        CommandKind = "activate"         // out of the backlog
	CmdCancel          CommandKind = "cancel"           // end as canceled
	CmdRetry           CommandKind = "retry"            // run the step again
	CmdMove            CommandKind = "move"             // put on another step
	CmdRebind          CommandKind = "rebind"           // another runner
	CmdReleaseRunner   CommandKind = "release_runner"   // the scheduler frees a waiting task of a gone runner
	CmdRunnerDeleted   CommandKind = "runner_deleted"   // the runner of the task is deleted
	CmdRespond         CommandKind = "respond"          // the answer of a person
	CmdOutcome         CommandKind = "outcome"          // a step ended with an outcome
	CmdRunStarting     CommandKind = "run_starting"     // the scheduler starts a run
	CmdRunNotStarted   CommandKind = "run_not_started"  // the start frame was not sent: wait again, or need attention with a Reason
	CmdRunFailed       CommandKind = "run_failed"       // a run failed
	CmdRunStopped      CommandKind = "run_stopped"      // a person stopped a run
	CmdRunnerReturned  CommandKind = "runner_returned"  // the lost runner of a task is back
	CmdOpenCheck       CommandKind = "open_check"       // the scheduler opens the check of a step
	CmdAttention       CommandKind = "attention"        // needs attention for a given reason
	CmdPassOn          CommandKind = "pass_on"          // pass an item of the orchestrator to a person
	CmdReassign        CommandKind = "reassign"         // the orchestrator may not keep the item any more
	CmdNoReaction      CommandKind = "no_reaction"      // the orchestrator did not react to the item
	CmdSetLevel        CommandKind = "set_level"        // the orchestrator says how urgent an item is
	CmdStartAnyway     CommandKind = "start_anyway"     // waive the open dependencies
	CmdReopen          CommandKind = "reopen"           // start a canceled task again
	CmdTakeBack        CommandKind = "take_back"        // undo an approval or answer of the orchestrator
	CmdWorkflowChanged CommandKind = "workflow_changed" // the steps of the workflow changed
)

// Command is the input of the transition function.
type Command struct {
	Kind CommandKind
	Now  time.Time
	// NewID makes the IDs of requests and checks the command creates.
	NewID func() uuid.UUID
	// Standing is what the orchestrator may do now. It decides who acts next.
	Standing Standing
	// UserID is the person behind the command, if any.
	UserID *uuid.UUID
	// Since is when the clock of an item started that goes to a person, and
	// PersonReason why CmdNoReaction moves it there.
	Since        time.Time
	PersonReason gen.PersonReason
	// StaysWhileNotReacting keeps a reassigned item with an orchestrator that
	// does not react, as a hold does.
	StaysWhileNotReacting bool
	// Orchestrator marks a command of the orchestrator: what it writes names the
	// orchestrator and no user.
	Orchestrator bool
	// Person is the login of the person who starts a task anyway, reopens it,
	// chooses Retry or moves it.
	Person string

	// StepKey: the step to move to.
	StepKey string
	// RunnerID: the runner of a rebind (nil lets the scheduler choose), of a
	// run that starts and of a check that opens.
	RunnerID *uuid.UUID
	// LeftRunner is the name of the runner the task leaves with a run that
	// starts (run_starting), which keeps the workspace. Empty when it does not move.
	LeftRunner string
	// ReadAccess and CommitsAtRisk describe a deleted runner: whether its
	// agents had read access, and whether the newest run of the task may have
	// left commits on it only.
	ReadAccess    bool
	CommitsAtRisk bool
	// Response: the answer of a person.
	Response *Response

	// Outcome and Comment: how a step ended. RunID names the run of an agent
	// step and CheckID the check of a check step that ended. A result of
	// another run or check is stale and changes nothing. Questions and
	// PullRequestURL come from the result of an agent step.
	verifiedEmpty  bool
	Outcome        string
	Comment        string
	RunID          *uuid.UUID
	CheckID        *uuid.UUID
	Questions      []gen.Question
	PullRequestURL *string
	// DiffIdentity is the identity of the hand-written diff of the branch after
	// the run of an agent step. Empty when the runner reported none.
	DiffIdentity string
	// ChangeIdentity identifies the added and removed lines of the task after
	// that run, and PushedCommit is the commit the branch then had on the
	// remote. Empty when the runner reported none.
	ChangeIdentity string
	PushedCommit   string
	// FollowNext makes an outcome lead to the next step instead of its target:
	// a task that must not be closed as a duplicate goes on.
	FollowNext bool
	// ReturnReason is why the result of an agent step sends the task back:
	// "finding", "conflict" or empty.
	ReturnReason string
	// CancelReason: why a cancel says the task is not needed, or empty.
	CancelReason string

	// Level: how urgent the item is, for set_level and for pass_on, where it
	// may be empty.
	Level Level

	// Reason and Detail: why a task needs attention, or why a run failed. For
	// CmdRunNotStarted, a Reason says that another start would fail the same way.
	Reason string
	Detail string
	// UsageLimit marks a failed run that stopped at a usage limit. It does not
	// count as a failure.
	SignedOut  bool
	UsageLimit bool
	// Unbind undoes the binding of a run that was never sent (run_not_started):
	// the task goes back to RunnerID, the runner it moved from, or has none.
	Unbind bool
	// Lost marks a run lost because the runner stayed away: the task moves to
	// another runner, or needs attention until the runner is back.
	Lost bool
	// Interrupted marks a run that ended because the runner shut down or
	// restarted: the task waits again.
	Interrupted bool
	// Conflict marks a failed check whose only cause is a conflict of the pull
	// request with its base branch.
	Conflict bool
}

// Response is what a person answers on a human step.
type Response struct {
	RequestID uuid.UUID
	Outcome   string
	Comment   string
	Answers   []gen.Answer
	// CancelReason is why the task is not needed, for an outcome that ends it
	// as canceled. Empty when the person gave none.
	CancelReason string
}

// Change is the result of the transition function: the new task and what has
// to happen besides saving it.
type Change struct {
	Task    Task
	Effects Effects
	// Changed is false when the command changed nothing: the task is as it
	// was and there are no effects. The layer then writes and publishes nothing.
	Changed bool
}

// Effects lists what a transition asks the layer around it to do.
type Effects struct {
	// OpenRequest creates the pending request of a human step.
	OpenRequest *RequestOpen
	// CloseRequest closes the open request.
	CloseRequest *RequestClose
	// OpenCheck creates the pending check of a check step.
	OpenCheck *CheckOpen
	// CancelCheck cancels the pending check.
	CancelCheck *uuid.UUID
	// StopRun asks the runner to stop this run.
	StopRun *uuid.UUID
	// EndSessions ends every session of the task.
	EndSessions bool
	// Cleanup asks this runner to remove the workspace of the task.
	Cleanup *uuid.UUID
	// CleanupKept asks every runner that keeps a workspace of the task to
	// remove it.
	CleanupKept bool
	// SetQuestions replaces the kept questions. Nil leaves them, an empty
	// list drops them.
	SetQuestions *[]gen.Question
	// WaiveDependencies marks the open links of the task as waived.
	WaiveDependencies bool
	// Comments are written on the task, in order.
	Comments []NewComment
	// Returned is the reason of the return when a result sends the task back
	// to an earlier step, empty otherwise.
	Returned string
	// Inbox is set when the task has a new item for the inbox.
	Inbox bool
}

// RequestOpen describes the pending request of a human step.
type RequestOpen struct {
	ID          uuid.UUID
	StepKey     string
	Kind        string
	Instruction *string
	Outcomes    []string
	// WithQuestions copies the kept questions into the request.
	WithQuestions bool
	// PersonOnly: only a signed-in person answers. Several models give their view
	// on the text first.
	PersonOnly bool
}

// RequestClose closes a request.
type RequestClose struct {
	ID         uuid.UUID
	Resolution string // answered or canceled
	Outcome    *string
	UserID     *uuid.UUID
	// ByOrchestrator marks an answer of the orchestrator.
	ByOrchestrator bool
}

// CheckOpen describes the pending check of a check step.
type CheckOpen struct {
	ID             uuid.UUID
	StepKey        string
	Action         string
	TimeoutSeconds int
	RunnerID       uuid.UUID
}

// NewComment is a comment the transition writes.
type NewComment struct {
	Kind string // comment, result, response or system
	// Code is the stable code of a system comment. The web app translates it.
	// Body then holds the detail in English.
	Code     string
	UserID   *uuid.UUID
	StepKey  *string
	StepName *string
	Outcome  *string
	RunID    *uuid.UUID
	Body     string
	// ReturnReason is stored with a result that sends the task back.
	ReturnReason *string
	// ByOrchestrator marks a comment or answer of the orchestrator.
	ByOrchestrator bool
}

// The codes of system comments. A code never changes its meaning. A task that
// needs attention has the code "needs_attention." and the reason.
const (
	CodeAttentionPrefix = "needs_attention."
	CodeRunRepeated     = "run_repeated"
	CodeRunInterrupted  = "run_interrupted"
	CodeRunnerReturned  = "runner_returned"
	CodeRunnerReleased  = "runner_released"
	CodeRunnerDeleted   = "runner_deleted"
	CodeWorkKept        = "work_kept_on_runner"
	CodeUsageLimit      = "usage_limit"
	CodeStepChanged     = "step_changed"
	CodeWorkIgnored     = "work_ignored"
	CodeTaskCreated     = "task_created"
	CodeSuggestionTask  = "suggestion_task"
	CodeLikelyDuplicate = "likely_duplicate"
	CodeSuggestionNote  = "suggestion_note"
	CodeBranchNamed     = "branch_named"
	CodeBranchKept      = "branch_kept"
	// CodeApprovalKept notes a judging step that was skipped, CodeApprovalOutdated
	// one that runs again because the diff changed after it approved.
	CodeApprovalKept     = "approval_kept"
	CodeApprovalOutdated = "approval_outdated"
	// CodeConflictReturn counts a return for a conflict with the default branch,
	// CodeUnchangedReturn one after which the change of the task was the
	// reviewed one.
	CodeConflictReturn  = "conflict_return"
	CodeUnchangedReturn = "unchanged_return"
	// CodeDependencyAdded and CodeDependencyIgnored note the links an agent
	// result asked for, CodeStartedAnyway the links a person waived.
	CodeDependencyAdded   = "dependency_added"
	CodeDependencyIgnored = "dependency_ignored"
	CodeStartedAnyway     = "started_anyway"
	// CodeReportedAgain brings the facts of another task to the reported one,
	// CodeReportAdded and CodeReportIgnored note it on the task that reported.
	CodeReportedAgain = "reported_again"
	CodeReportAdded   = "report_added"
	CodeReportIgnored = "report_ignored"
	// CodeClosedAsDuplicate and CodeDuplicateNotClosed say what the outcome
	// duplicate did, CodeReopened that a person reopened the task.
	CodeClosedAsDuplicate  = "closed_as_duplicate"
	CodeDuplicateNotClosed = "duplicate_not_closed"
	CodeReopened           = "reopened"
	// The notes of Retry and Move name the person in the body. The brief of the
	// next agent run reads them.
	CodeRetried = "retried"
	CodeMoved   = "moved"
	// CodeTaskNotCreated keeps a new task that named a project the server
	// does not have.
	CodeTaskNotCreated = "task_not_created"
	// CodeRestoredAs and CodeRestoredFrom link a canceled task and the one that
	// took its place when a person took an action of the orchestrator back.
	CodeRestoredAs   = "restored_as"
	CodeRestoredFrom = "restored_from"
	// CodePassedOn notes that an item went from the orchestrator to a person.
	CodePassedOn = "passed_on"
)

// Decide is the one transition function of a task. It applies the rules of
// "Life of a task" and "Steps" in the contract to a snapshot and returns the
// new snapshot with the effects. It has no side effects. A command that is not
// valid in the state of the task returns an error of package problem. A report
// of a run or a check that is not the current one is stale: it changes nothing
// and is no error.
func Decide(t Task, steps []gen.Step, c Command) (Change, error) {
	d := &decision{t: t.Clone(), steps: steps, c: c}
	if err := d.run(); err != nil {
		return Change{}, err
	}
	changed := !reflect.DeepEqual(t.Clone(), d.t) || !reflect.DeepEqual(d.fx, Effects{})
	return Change{Task: d.t, Effects: d.fx, Changed: changed}, nil
}

type decision struct {
	t     Task
	steps []gen.Step
	c     Command
	fx    Effects
	// entered counts the steps the command entered. It ends a circle of steps
	// in which none waits.
	entered int
}

func (d *decision) run() error {
	switch d.c.Kind {
	case CmdPreReview:
		return d.preReview()
	case CmdStart:
		return d.start()
	case CmdDefer:
		return d.deferTask()
	case CmdActivate:
		return d.activate()
	case CmdCancel:
		return d.cancel()
	case CmdRetry:
		return d.retry()
	case CmdMove:
		return d.move()
	case CmdRebind:
		return d.rebind()
	case CmdReleaseRunner:
		return d.releaseRunner()
	case CmdRunnerDeleted:
		return d.runnerDeleted()
	case CmdRespond:
		return d.respond()
	case CmdOutcome:
		return d.outcome()
	case CmdRunStarting:
		return d.runStarting()
	case CmdRunNotStarted:
		return d.runNotStarted()
	case CmdRunFailed:
		return d.runFailed()
	case CmdRunStopped:
		return d.runStopped()
	case CmdRunnerReturned:
		return d.runnerReturned()
	case CmdOpenCheck:
		return d.openCheckCommand()
	case CmdAttention:
		return d.attention(d.c.Reason, d.c.Detail)
	case CmdPassOn:
		return d.passOn()
	case CmdReassign:
		return d.reassign()
	case CmdNoReaction:
		return d.noReaction()
	case CmdSetLevel:
		return d.setLevel()
	case CmdWorkflowChanged:
		return d.workflowChanged()
	case CmdStartAnyway:
		return d.startAnyway()
	case CmdReopen:
		return d.reopen()
	case CmdTakeBack:
		return d.takeBack()
	}
	return fmt.Errorf("unknown command %q", d.c.Kind)
}

// Actions lists the actions valid now, in the order of the contract.
func Actions(t Task) []gen.TaskAction {
	var actions []gen.TaskAction
	switch t.State {
	case StateNew:
		return []gen.TaskAction{gen.Defer, gen.Cancel}
	case StateBacklog:
		return []gen.TaskAction{gen.Activate, gen.Cancel, t.holdAction()}
	case StateActive:
		actions = []gen.TaskAction{gen.Defer, gen.Cancel}
		if t.canLeaveRunner() {
			actions = append([]gen.TaskAction{gen.Rebind}, actions...)
		}
		if t.StepStatus != nil && *t.StepStatus == StatusWaitingForPerson {
			actions = append([]gen.TaskAction{gen.Respond}, actions...)
		}
		if t.Held {
			actions = append([]gen.TaskAction{gen.StartAnyway}, actions...)
		}
	case StateNeedsAttention:
		actions = []gen.TaskAction{gen.Retry, gen.Move, gen.Rebind, gen.Defer, gen.Cancel}
		if t.AttentionReason != nil && *t.AttentionReason == ReasonDependencyCanceled {
			actions = append([]gen.TaskAction{gen.StartAnyway}, actions...)
		}
	case StateCanceled:
		return []gen.TaskAction{gen.Reopen}
	default:
		return []gen.TaskAction{}
	}
	if t.canPassOn() {
		actions = append(actions, gen.PassOn)
	}
	if inInbox(t) {
		actions = append(actions, t.holdAction())
	}
	return actions
}

func (t Task) holdAction() gen.TaskAction {
	if t.OnHold {
		return gen.EndHold
	}
	return gen.Hold
}

// canLeaveRunner reports whether a person may move an active task off its
// runner: the runner is paused or outside its hours and the task waits for a run, or for a check the
// runner never got, or the task waits and is kept on a runner that did not start
// its run.
func (t Task) canLeaveRunner() bool {
	if t.State != StateActive {
		return false
	}
	status := deref(t.StepStatus)
	if t.KeptOnRunner && status == StatusWaiting {
		return true
	}
	return t.OnPausedRunner && (status == StatusWaiting || status == StatusChecking)
}

func (t Task) canPassOn() bool {
	return inInbox(t) && t.AttentionAudience == gen.AttentionAudienceOrchestrator
}

// WaitsForPerson reports whether the item of the task waits for a person.
func (t Task) WaitsForPerson() bool {
	return inInbox(t) && t.AttentionAudience == gen.AttentionAudiencePerson
}

func (d *decision) passOn() error {
	if !d.t.canPassOn() {
		return d.invalid("Only items that wait with the orchestrator can be passed on")
	}
	reason := strings.TrimSpace(d.c.Reason)
	if reason == "" {
		return problem.Invalid(problem.Field("reason", gen.Required))
	}
	if utf8.RuneCountInString(reason) > 500 {
		return problem.Invalid(problem.Field("reason", gen.TooLong))
	}
	d.t.PassedOnReason = &reason
	passedOn := gen.PersonReasonPassedOn
	d.t.AttentionAudience, d.t.PersonReason = gen.AttentionAudiencePerson, &passedOn
	level := d.c.Level
	if level == "" {
		level = d.c.Standing.defaultLevel(d.t.AttentionAudience, d.t.PersonReason)
	}
	d.t.AttentionLevel = &level
	d.fx.Inbox = true
	d.t.NoReactionSince = nil
	d.system(CodePassedOn, reason)
	return nil
}

// InitialState is the state of a new task. A task of a person starts in the
// state it asks for, a task of the server starts at once. A task of an agent
// starts in the backlog
// unless the workflow has a triage approval: a human step that is skipped
// for the tasks of a person. So no such task runs unseen.
func InitialState(createdBy, requested string, steps []gen.Step) string {
	if forPerson(createdBy) {
		if requested == StateBacklog {
			return StateBacklog
		}
		return StateNew
	}
	if createdBy == CreatorSystem {
		return StateNew
	}
	for _, s := range steps {
		if s.Type == gen.StepTypeHuman && s.SkipForUserTasks != nil && *s.SkipForUserTasks {
			return StateNew
		}
	}
	return StateBacklog
}

func (d *decision) invalid(reason string) error { return problem.InvalidState(reason) }

func (d *decision) require(states ...string) error {
	if slices.Contains(states, d.t.State) {
		return nil
	}
	return d.invalid("The action is not valid in the state " + d.t.State)
}

func str(s string) *string { return &s }

func (d *decision) stepIndex(key string) int {
	for i, s := range d.steps {
		if s.Key == key {
			return i
		}
	}
	return -1
}

// currentStep returns the step the task stands on.
func (d *decision) currentStep() (int, bool) {
	if d.t.StepKey == nil {
		return -1, false
	}
	i := d.stepIndex(*d.t.StepKey)
	return i, i >= 0
}

func (d *decision) system(code, body string) {
	d.fx.Comments = append(d.fx.Comments, NewComment{Kind: "system", Code: code, StepKey: d.t.StepKey, Body: body})
}

// leaveStep ends everything that belongs to the step the task stands on:
// the run, the check and the open request, which closes as canceled.
func (d *decision) leaveStep() {
	if d.t.CurrentRunID != nil {
		id := *d.t.CurrentRunID
		d.fx.StopRun = &id
		d.t.CurrentRunID = nil
		d.clearInterruptions() // The run ends because a person or a repair stopped it.
	}
	if d.t.PendingCheckID != nil {
		id := *d.t.PendingCheckID
		d.fx.CancelCheck = &id
		d.t.PendingCheckID = nil
	}
	if d.t.OpenRequestID != nil {
		d.fx.CloseRequest = &RequestClose{ID: *d.t.OpenRequestID, Resolution: "canceled"}
		d.t.OpenRequestID = nil
	}
	d.t.StepStatus = nil
	d.t.AttentionLevel = nil
}

func (d *decision) setState(state string) {
	d.t.State = state
	// Who put the task into the backlog last decides who may start it.
	d.t.BacklogByOrchestrator = state == StateBacklog && d.c.Orchestrator
	// Only a canceled task has a reason: a reopened one forgets it.
	if state != StateCanceled {
		d.t.CancelReason = nil
	}
}

// clearInterruptions ends the row of interruptions of the current step.
func (d *decision) clearInterruptions() {
	if d.t.StepKey != nil {
		delete(d.t.Interruptions, *d.t.StepKey)
	}
}

// unbindRunner takes the task from its runner. The lease rises, so the reports
// of the runner that had the task are stale.
func (d *decision) unbindRunner() {
	if d.t.RunnerID == nil {
		return
	}
	d.t.RunnerID = nil
	d.t.Lease++
}

// finish ends the task as done or canceled.
func (d *decision) finish(state string) {
	d.leaveStep()
	d.setState(state)
	d.t.PassedOnReason, d.t.PersonReason = nil, nil
	d.t.AttentionReason, d.t.AttentionDetail, d.t.AttentionAt = nil, nil, nil
	d.t.DeferredState, d.t.DeferredStepStatus = nil, nil
	d.fx.EndSessions = true
	d.fx.CleanupKept = true
	if d.t.RunnerID != nil {
		id := *d.t.RunnerID
		d.fx.Cleanup = &id
	}
}

// attention moves the task to needs_attention.
func (d *decision) attention(reason, detail string) error {
	if d.t.State != StateActive && d.t.State != StateNew {
		return d.invalid("The task is not on a step")
	}
	d.leaveStep()
	d.setState(StateNeedsAttention)
	d.t.AttentionReason = &reason
	d.t.PassedOnReason = nil
	d.place(nil, reason)
	if detail == "" {
		d.t.AttentionDetail = nil
	} else {
		d.t.AttentionDetail = &detail
	}
	now := d.c.Now
	d.t.AttentionAt = &now
	d.fx.Inbox = true
	body := detail
	if reason == ReasonAgentBlocked {
		body = "" // The comment of the result holds the detail.
	}
	d.system(CodeAttentionPrefix+reason, body)
	return nil
}

// skippedFor reports whether a step is skipped for the tasks of a creator.
func skippedFor(s gen.Step, createdBy string) bool {
	return s.SkipForUserTasks != nil && *s.SkipForUserTasks && skipsAsPerson(createdBy)
}

// skipsAsPerson reports whether the tasks of a creator skip the steps that the
// tasks of a person skip: a task of the server needs no triage either.
func skipsAsPerson(createdBy string) bool {
	return forPerson(createdBy) || createdBy == CreatorSystem
}

// EffectiveNext resolves where an outcome of the step at idx leads, looking
// through the steps that the tasks of this creator skip. The index is -1 for
// done (also past the last step) and -2 for canceled. ok is false for a step
// key the workflow lacks.
func EffectiveNext(steps []gen.Step, idx int, to, createdBy string) (int, bool) {
	return workflow.NextStep(steps, idx, to, skipsAsPerson(createdBy))
}

// enter puts the task on the step at idx. It skips a step that a person's task
// skips, counts the visit, refuses a visit over the limit and sets up what
// the type of the step needs. count is false when the task returns to its step
// without a new visit. Entering a step clears its failure count.
func (d *decision) enter(idx int, count bool) {
	d.enterStep(idx, count, false)
}

// enterStep is enter. byOutcome marks a task that reaches the step through the
// outcome of another step: only then a judging step may keep its approval and
// not run.
func (d *decision) enterStep(idx int, count, byOutcome bool) {
	for {
		if idx >= len(d.steps) {
			d.finish(StateDone)
			return
		}
		s := d.steps[idx]
		if skippedFor(s, d.t.CreatedBy) {
			idx++
			continue
		}

		d.t.StepKey = str(s.Key)
		delete(d.t.Failures, s.Key)
		delete(d.t.Interruptions, s.Key)
		// A step that lets the task pass has one way on during a command, so
		// more entries than steps mean a circle. A kept approval passes too:
		// count before it.
		d.entered++
		if d.entered > len(d.steps) {
			d.setState(StateActive) // so attention accepts it
			_ = d.attention(ReasonVisitLimit, "The steps of the workflow lead in a circle in which none waits. The workflow has to change.")
			return
		}
		if byOutcome && d.t.OpenReturn != "" && judges(s) && !d.settleReturn(s) {
			return
		}
		if byOutcome && d.keepApproval(idx) {
			return
		}
		// The steps a round without visits repeats count none. While a return is
		// open, nobody knows yet that it starts one.
		if count && (!byOutcome || d.t.ConflictRound == "" || d.t.OpenReturn != "") {
			d.t.Visits[s.Key]++
			if s.MaxVisits != nil && d.t.Visits[s.Key] > *s.MaxVisits {
				d.setState(StateActive) // so attention accepts it
				detail := fmt.Sprintf("The step %s was entered more than %d times.", s.Name, *s.MaxVisits)
				if causes := d.returnCauses(); causes != "" {
					detail += " Returns that did not count are not part of it: " + causes + "."
				}
				_ = d.attention(ReasonVisitLimit, detail)
				return
			}
		}
		now := d.c.Now
		d.t.StepEntered = &now
		d.setState(StateActive)
		d.t.AttentionReason, d.t.AttentionDetail, d.t.AttentionAt = nil, nil, nil
		d.t.PassedOnReason, d.t.PersonReason, d.t.AttentionLevel = nil, nil, nil

		switch s.Type {
		case gen.StepTypeAgent:
			d.t.StepStatus = str(StatusWaiting)
			return
		case gen.StepTypeQueue:
			// The gate: a queue step keeps a task with open dependencies, also
			// before a step that is no agent step.
			if len(d.t.Dependencies) > 0 {
				d.t.StepStatus = str(StatusWaiting)
				return
			}
			to := s.Outcomes[0].To
			if next, ok := EffectiveNext(d.steps, idx, to, d.t.CreatedBy); ok && next >= 0 && d.steps[next].Type == gen.StepTypeAgent {
				d.t.StepStatus = str(StatusWaiting)
				return
			}
			// The next step is no agent step: the task leaves at once.
			d.t.StepStatus = nil
			d.follow(idx, to)
			return
		case gen.StepTypeHuman:
			if workflow.SkipsWithoutQuestions(s) && d.t.QuestionCount == 0 {
				d.t.StepStatus = nil
				d.follow(idx, outcomeTo(s, "answered"))
				return
			}
			d.openRequest(s)
			return
		case gen.StepTypeCheck:
			d.openCheck(s)
			return
		}
		return
	}
}

// outcomeTo returns where an outcome of a step points.
func outcomeTo(s gen.Step, key string) string {
	for _, o := range s.Outcomes {
		if o.Key == key {
			return o.To
		}
	}
	return "next"
}

// follow goes where the target of an outcome points.
func (d *decision) follow(idx int, to string) {
	switch next, ok := EffectiveNext(d.steps, idx, to, d.t.CreatedBy); {
	case !ok:
		_ = d.attention(ReasonStepMissing, "The step "+to+" does not exist.")
	case next == -1:
		d.finish(StateDone)
	case next == -2:
		d.finish(StateCanceled)
	default:
		if d.conflictRound(idx, next) {
			d.enterStep(next, true, true)
		}
	}
}

func (d *decision) openRequest(s gen.Step) {
	h := s.Human
	if h == nil {
		_ = d.attention(ReasonStepMissing, "The human step has no settings.")
		return
	}
	req := &RequestOpen{
		ID: d.c.NewID(), StepKey: s.Key, Kind: string(h.Kind), Instruction: h.Instruction,
		WithQuestions: h.Kind == gen.Answers && d.t.QuestionCount > 0,
		PersonOnly:    workflow.PersonOnly(s),
	}
	switch h.Kind {
	case gen.Approval:
		req.Outcomes = []string{"approve", "reject"}
	case gen.Answers:
		req.Outcomes = []string{"answered"}
	case gen.Action:
		fallthrough
	default:
		req.Outcomes = []string{"done"}
	}
	d.fx.OpenRequest = req
	d.t.OpenRequestID = &req.ID
	d.t.StepStatus = str(StatusWaitingForPerson)
	d.place(&s, "")
	d.fx.Inbox = true
}

func (d *decision) openCheck(s gen.Step) {
	switch {
	case d.t.PullRequestURL == nil || *d.t.PullRequestURL == "":
		_ = d.attention(ReasonCheckError, "The task has no pull request.")
	case d.t.RunnerID == nil:
		// The scheduler binds a runner and opens the check.
		d.t.StepStatus = str(StatusChecking)
	default:
		d.openCheckOn(s, *d.t.RunnerID)
	}
}

func (d *decision) openCheckOn(s gen.Step, runner uuid.UUID) {
	timeout := 7200
	action := ""
	if s.Check != nil {
		action = string(s.Check.Action)
		if s.Check.TimeoutSeconds != nil {
			timeout = *s.Check.TimeoutSeconds
		}
	}
	check := &CheckOpen{ID: d.c.NewID(), StepKey: s.Key, Action: action, TimeoutSeconds: timeout, RunnerID: runner}
	d.fx.OpenCheck = check
	d.t.Lease++
	d.t.PendingCheckID = &check.ID
	d.t.StepStatus = str(StatusChecking)
}

// openCheckCommand opens the check of a check step whose task waits for a
// runner. It binds the task to the runner.
func (d *decision) openCheckCommand() error {
	idx, ok := d.currentStep()
	if d.t.State != StateActive || !ok || d.steps[idx].Type != gen.StepTypeCheck || d.t.StepStatus == nil ||
		*d.t.StepStatus != StatusChecking || d.t.PendingCheckID != nil || d.c.RunnerID == nil {
		return nil
	}
	if d.t.RunnerID != nil && *d.t.RunnerID != *d.c.RunnerID {
		return d.invalid("The task is bound to another runner")
	}
	d.t.RunnerID = d.c.RunnerID
	d.openCheckOn(d.steps[idx], *d.c.RunnerID)
	return nil
}

func (d *decision) start() error {
	if err := d.require(StateNew); err != nil {
		return err
	}
	idx := 0
	if d.t.EntryStepKey != nil {
		idx = d.stepIndex(*d.t.EntryStepKey)
		if idx < 0 {
			d.t.StepKey = d.t.EntryStepKey
			return d.attention(ReasonStepMissing, "The entry step "+*d.t.EntryStepKey+" does not exist any more.")
		}
	}
	d.enter(idx, true)
	return nil
}

func (d *decision) deferTask() error {
	if err := d.require(StateNew, StateActive, StateNeedsAttention); err != nil {
		return err
	}
	state, status := d.t.State, d.t.StepStatus
	d.deferred(state, status)
	d.leaveStep()
	d.setState(StateBacklog)
	return nil
}

func (d *decision) deferred(state string, status *string) {
	d.t.DeferredState = &state
	if status != nil {
		s := *status
		d.t.DeferredStepStatus = &s
	} else {
		d.t.DeferredStepStatus = nil
	}
}

func (d *decision) activate() error {
	if err := d.require(StateBacklog); err != nil {
		return err
	}
	from := d.t.DeferredState
	status := d.t.DeferredStepStatus
	d.t.DeferredState, d.t.DeferredStepStatus = nil, nil
	if from == nil {
		d.setState(StateNew)
		return nil
	}
	switch *from {
	case StateNew:
		d.setState(StateNew)
	case StateNeedsAttention:
		d.setState(StateNeedsAttention)
		// The fault begins to wait anew: the mode or the authority may have
		// changed in the backlog.
		d.place(nil, deref(d.t.AttentionReason))
		d.fx.Inbox = true
	case StateActive:
		idx, ok := d.currentStep()
		if !ok {
			d.setState(StateActive)
			return d.attention(ReasonStepMissing, "The step the task stood on does not exist any more.")
		}
		d.restoreActive(idx, status)
	default:
		d.setState(StateNew)
	}
	return nil
}

// compatible reports whether a step status makes sense on a step of this type.
func compatible(status string, t gen.StepType) bool {
	switch status {
	case StatusWaiting:
		return t == gen.StepTypeAgent || t == gen.StepTypeQueue
	case StatusRunning:
		return t == gen.StepTypeAgent
	case StatusWaitingForPerson:
		return t == gen.StepTypeHuman
	case StatusChecking:
		return t == gen.StepTypeCheck
	}
	return false
}

// restoreActive puts the task back on the step it stood on before defer. When
// the type of the step changed in the meantime, the task enters it again.
func (d *decision) restoreActive(idx int, status *string) {
	s := d.steps[idx]
	d.setState(StateActive)
	if status == nil || !compatible(*status, s.Type) {
		d.system(CodeStepChanged, "The step changed while the task was in the backlog. The task entered it again.")
		d.enter(idx, false)
		return
	}
	switch *status {
	case StatusWaitingForPerson:
		// Defer closed the request. The task asks again with a new request.
		d.openRequest(s)
	case StatusChecking:
		d.openCheck(s)
	default:
		// A run that was stopped starts a new one in the same session.
		d.t.StepStatus = str(StatusWaiting)
	}
}

func (d *decision) cancel() error {
	if err := d.require(StateNew, StateBacklog, StateActive, StateNeedsAttention); err != nil {
		return err
	}
	d.setCancelReason(d.c.CancelReason)
	d.finish(StateCanceled)
	return nil
}

// reopen starts a canceled task again like a new one. A task of an agent does
// not enter at the triage, which would close it again: a person decides. So it
// enters the first human step that tasks of a person skip. Without such a step,
// and for a task of a person, it waits in the backlog.
func (d *decision) reopen() error {
	if err := d.require(StateCanceled); err != nil {
		return err
	}
	d.t.Visits, d.t.Failures, d.t.Interruptions = map[string]int{}, map[string]int{}, map[string]int{}
	d.t.Approvals = map[string]Approval{}
	d.t.ConflictReturns, d.t.ConflictRound = map[string]ReturnCounts{}, ""
	d.t.OpenReturn, d.t.Reviewed = "", map[string]Reviewed{}
	d.fx.SetQuestions = &[]gen.Question{}
	d.t.QuestionCount, d.t.Questions = 0, nil
	d.t.RunnerID = nil
	d.t.StepKey, d.t.StepStatus, d.t.StepEntered = nil, nil, nil
	d.system(CodeReopened, d.c.Person)
	idx := slices.IndexFunc(d.steps, func(s gen.Step) bool {
		return s.Type == gen.StepTypeHuman && s.SkipForUserTasks != nil && *s.SkipForUserTasks
	})
	if idx < 0 || skipsAsPerson(d.t.CreatedBy) {
		d.setState(StateBacklog)
		return nil
	}
	d.enter(idx, true)
	return nil
}

func (d *decision) setCancelReason(reason string) {
	if reason != "" {
		d.t.CancelReason = &reason
	}
}

// takeBack puts a task back on the agent step Command.StepKey, with the comment
// of the person: the run or check stops and the counters of the step start
// again.
func (d *decision) takeBack() error {
	if err := d.require(StateActive, StateNeedsAttention); err != nil {
		return err
	}
	idx := d.stepIndex(d.c.StepKey)
	if idx < 0 || d.steps[idx].Type != gen.StepTypeAgent {
		return d.invalid("The step to go back to is no agent step")
	}
	if strings.TrimSpace(d.c.Comment) == "" {
		return problem.Invalid(problem.Field("comment", gen.Required))
	}
	d.leaveStep()
	d.resetCounters(d.c.StepKey)
	clear(d.t.Approvals)
	// The person asks for other work, as with a reject.
	d.t.ConflictRound, d.t.OpenReturn = "", ""
	none := []gen.Question{}
	d.fx.SetQuestions = &none
	d.t.QuestionCount, d.t.Questions = 0, nil
	d.fx.Comments = append(d.fx.Comments, NewComment{
		Kind: "comment", UserID: d.c.UserID, StepKey: str(d.c.StepKey), StepName: str(d.steps[idx].Name), Body: d.c.Comment,
	})
	d.enter(idx, true)
	return nil
}

// resetCounters drops the failure, interruption and visit count of a step, what
// it reviewed and the returns without visits of the task, so a judging step
// reviews the whole change again. It leaves an open round as it is: without it
// the task would stop again at a step whose visits are used up.
func (d *decision) resetCounters(key string) {
	delete(d.t.Visits, key)
	delete(d.t.Failures, key)
	delete(d.t.Interruptions, key)
	delete(d.t.Approvals, key)
	delete(d.t.Reviewed, key)
	clear(d.t.ConflictReturns)
}

func (d *decision) retry() error {
	if err := d.require(StateNeedsAttention); err != nil {
		return err
	}
	idx, ok := d.currentStep()
	if !ok {
		return d.invalid("The step does not exist any more: move the task to another step")
	}
	d.leaveStep()
	d.resetCounters(d.steps[idx].Key)
	d.stepNote(d.steps[idx], CodeRetried, d.actor())
	d.enter(idx, true)
	return nil
}

// actor is who the note of a command names.
func (d *decision) actor() string {
	if d.c.Orchestrator {
		return brief.OrchestratorName
	}
	return d.c.Person
}

func (d *decision) move() error {
	if err := d.require(StateNeedsAttention); err != nil {
		return err
	}
	idx := d.stepIndex(d.c.StepKey)
	if idx < 0 {
		return problem.Invalid(problem.Field("step_key", gen.UnknownStep))
	}
	d.leaveStep()
	d.resetCounters(d.c.StepKey)
	if judges(d.steps[idx]) && d.t.OpenReturn != "" {
		// The person asks for this review before the return is settled: the
		// repair may have changed the code, so what follows counts as usual.
		d.t.ConflictRound, d.t.OpenReturn = "", ""
	}
	d.stepNote(d.steps[idx], CodeMoved, d.actor())
	d.enter(idx, true)
	return nil
}

func (d *decision) rebind() error {
	if !d.t.canLeaveRunner() {
		if err := d.require(StateNeedsAttention); err != nil {
			return err
		}
	}
	d.t.OnPausedRunner, d.t.KeptOnRunner = false, false
	idx, ok := d.currentStep()
	if !ok {
		return d.invalid("The step does not exist any more: move the task to another step")
	}
	d.leaveStep()
	d.fx.EndSessions = true
	if d.t.RunnerID != nil {
		old := *d.t.RunnerID
		d.fx.Cleanup = &old
	}
	// Another person decides here, so the lease rises even when the runner stays.
	d.t.Lease++
	d.t.RunnerID = d.c.RunnerID
	d.enter(idx, false)
	return nil
}

// heldBy reports whether a dependency holds the task on a queue step.
func (t Task) heldBy(steps []gen.Step) bool {
	if t.State != StateActive || t.StepKey == nil || deref(t.StepStatus) != StatusWaiting || len(t.Dependencies) == 0 {
		return false
	}
	i := slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == *t.StepKey })
	return i >= 0 && steps[i].Type == gen.StepTypeQueue
}

// startAnyway waives the open dependencies of a task: of a held one, which goes
// on, and of one that needs attention because a dependency was canceled, which
// also runs its step again.
func (d *decision) startAnyway() error {
	canceled := d.t.State == StateNeedsAttention && deref(d.t.AttentionReason) == ReasonDependencyCanceled
	if !canceled && !d.t.heldBy(d.steps) {
		return d.invalid("No dependency holds the task")
	}
	idx, ok := d.currentStep()
	if !ok {
		return d.invalid("The step does not exist any more: move the task to another step")
	}
	numbers := make([]string, 0, len(d.t.Dependencies))
	for _, dep := range d.t.Dependencies {
		numbers = append(numbers, fmt.Sprintf("#%d", dep.Number))
	}
	d.fx.WaiveDependencies = true
	// No note when no dependency is open: a person may have removed the
	// canceled one before. A system note names no user, so the person is part
	// of its text.
	if len(numbers) > 0 {
		body := strings.Join(numbers, ", ")
		if d.c.Person != "" {
			body += " (" + d.c.Person + ")"
		}
		d.system(CodeStartedAnyway, body)
	}
	d.t.Dependencies = nil
	if canceled {
		d.leaveStep()
		d.resetCounters(d.steps[idx].Key)
		d.enter(idx, true)
		return nil
	}
	d.enter(idx, false)
	return nil
}

// runnerLostHint tells a person what to do with a task of a gone runner.
const runnerLostHint = "The task continues by itself when the runner is back. Or move the task to another runner (`windkraft tasks rebind` or Move to another runner): commits that were not pushed are then lost."

// releaseRunner takes a task from its gone or paused runner, so the
// scheduler chooses another one, which starts from the pushed branch. It counts
// no failure. The task needs attention instead when the runner gave its agents
// no read access, because a release never widens read access, or when finished
// work may be only on the runner.
func (d *decision) releaseRunner() error {
	if err := d.require(StateActive); err != nil {
		return err
	}
	idx, ok := d.currentStep()
	status := deref(d.t.StepStatus)
	if !ok || (d.steps[idx].Agent == nil && d.steps[idx].Type != gen.StepTypeQueue && d.steps[idx].Type != gen.StepTypeCheck) ||
		(status != StatusWaiting && status != StatusChecking) || d.t.RunnerID == nil {
		return d.invalid("The task does not wait with a runner")
	}
	switch {
	case !d.c.ReadAccess:
		return d.attention(ReasonRunnerLost, d.c.Detail+" The runner gives its agents no read access, so the task does not move by itself. "+runnerLostHint)
	case d.t.UnsavedWork:
		return d.attention(ReasonRunnerLost, d.c.Detail+" Work of a finished step is not on the pushed branch. "+runnerLostHint)
	}
	old := *d.t.RunnerID
	if status == StatusChecking {
		// The open check ends. The scheduler binds a runner and opens it again.
		d.leaveStep()
		d.unbindRunner()
		d.enter(idx, false)
	} else {
		d.unbindRunner()
	}
	d.fx.EndSessions = true
	d.fx.Cleanup = &old
	d.system(CodeRunnerReleased, "The runner of the task is gone. The task continues on another runner from the pushed branch.")
	return nil
}

// runnerDeleted takes a deleted runner from a task that is not finished, which
// would otherwise wait for it forever. A task that waits for a run or for a
// person stays where it is when nothing can be lost and the runner had read
// access: a release never widens the read access of its agents. Every other
// active task needs attention. A check needs no clean-up: the runner cannot
// connect to be told.
func (d *decision) runnerDeleted() error {
	if !sameID(d.t.RunnerID, d.c.RunnerID) || d.t.State == StateDone || d.t.State == StateCanceled {
		return nil
	}
	d.unbindRunner()
	status := deref(d.t.StepStatus)
	waits := status == StatusWaiting || status == StatusWaitingForPerson
	if d.t.State != StateActive || (waits && d.c.ReadAccess && !d.c.CommitsAtRisk) {
		d.system(CodeRunnerDeleted, "The runner of the task was deleted. The next run or check uses another runner.")
		return nil
	}
	detail := "The runner of the task was deleted."
	if waits && !d.c.ReadAccess {
		detail += " The runner gave its agents no read access, so the task does not move by itself."
	}
	if d.c.CommitsAtRisk {
		detail += " Its last run ended without a valid result. Commits that were not pushed are lost."
	}
	return d.attention(ReasonRunnerLost, detail+" Retry the step or move the task to another runner.")
}

func (d *decision) respond() error {
	if err := d.require(StateActive); err != nil {
		return err
	}
	if d.t.StepStatus == nil || *d.t.StepStatus != StatusWaitingForPerson || d.t.OpenRequestID == nil {
		return d.invalid("The task does not wait on a human step")
	}
	r := d.c.Response
	if r == nil || r.RequestID != *d.t.OpenRequestID {
		return problem.Conflict("The request is not the pending request of the task")
	}
	idx, ok := d.currentStep()
	if !ok {
		return d.invalid("The step does not exist any more")
	}
	s := d.steps[idx]
	if !hasOutcome(s, r.Outcome) {
		return problem.Invalid(problem.Field("outcome", gen.InvalidFormat))
	}
	if r.Outcome == "reject" && strings.TrimSpace(r.Comment) == "" {
		return problem.Invalid(problem.Field("comment", gen.Required))
	}
	to := outcomeTo(s, r.Outcome)
	if r.CancelReason != "" {
		if next, ok := EffectiveNext(d.steps, idx, to, d.t.CreatedBy); !ok || next != -2 {
			return problem.Invalid(problem.Field("cancel_reason", gen.InvalidFormat))
		}
		d.setCancelReason(r.CancelReason)
	}
	outcome := r.Outcome
	d.fx.CloseRequest = &RequestClose{
		ID: *d.t.OpenRequestID, Resolution: "answered", Outcome: &outcome, UserID: d.c.UserID, ByOrchestrator: d.c.Orchestrator,
	}
	d.t.OpenRequestID = nil
	d.fx.Comments = append(d.fx.Comments, NewComment{
		Kind: "response", UserID: d.c.UserID, StepKey: str(s.Key), StepName: str(s.Name), Outcome: &outcome,
		Body: responseBody(d.t.Questions, r), ByOrchestrator: d.c.Orchestrator,
	})
	if s.Human != nil && s.Human.Kind == gen.Answers {
		// The questions are answered: they are not kept any more.
		none := []gen.Question{}
		d.fx.SetQuestions = &none
		d.t.QuestionCount = 0
		d.t.Questions = nil
	}
	d.leaveStep()
	d.follow(idx, to)
	return nil
}

// responseBody writes the comment and the answers of a person as Markdown.
// maxQuotedQuestion is the longest question body a response comment quotes.
const maxQuotedQuestion = 400

// responseBody writes the comment of a response. Each answer comes after its
// question, so the next agent reads both together.
func responseBody(questions []gen.Question, r *Response) string {
	var b strings.Builder
	b.WriteString(r.Comment)
	for _, a := range r.Answers {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		if i := slices.IndexFunc(questions, func(q gen.Question) bool { return q.Id == a.QuestionId }); i >= 0 {
			q := questions[i]
			b.WriteString("**" + q.Title + "**")
			if body := strings.TrimSpace(q.Body); body != "" && len(body) <= maxQuotedQuestion {
				b.WriteString("\n" + body)
			}
			b.WriteString(answerText(q, a))
			continue
		}
		if a.DecideYourself != nil && *a.DecideYourself {
			b.WriteString("**" + a.QuestionId + "**" + leftToAgent)
			continue
		}
		b.WriteString("**" + a.QuestionId + "**: " + deref(a.Answer) + selectedList(a))
	}
	return b.String()
}

// answerText writes the answer to a question, after the question. A choice
// question shows the chosen labels and, on its own line, the note when there is
// one.
func answerText(q gen.Question, a gen.Answer) string {
	if a.DecideYourself != nil && *a.DecideYourself {
		return leftToAgent + recommendationText(q)
	}
	if q.Kind == nil || *q.Kind == gen.Text {
		return "\n\nAnswer: " + deref(a.Answer)
	}
	selected := []string{}
	if a.Selected != nil {
		selected = *a.Selected
	}
	var b strings.Builder
	switch {
	case *q.Kind == gen.Multiple && len(selected) == 0:
		b.WriteString("\n\nAnswer: none selected")
	case *q.Kind == gen.Multiple:
		b.WriteString("\n\nAnswer:")
		for _, label := range selected {
			b.WriteString("\n- " + label)
		}
	default:
		b.WriteString("\n\nAnswer: " + strings.Join(selected, ", "))
	}
	if note := strings.TrimSpace(deref(a.Answer)); note != "" {
		b.WriteString("\nNote: " + note)
	}
	return b.String()
}

// leftToAgent is the answer of a person who leaves a question to the agent.
// The briefs of the next steps show it as the answer.
const leftToAgent = "\n\nAnswer: The person left this decision to you."

// recommendationText repeats what the agent recommended with the question, so
// that the next agent and the person who reads the comment see which choice is
// meant. It is empty when the question has no recommendation.
func recommendationText(q gen.Question) string {
	var parts []string
	if q.RecommendedOptions != nil && len(*q.RecommendedOptions) > 0 {
		parts = append(parts, strings.Join(*q.RecommendedOptions, ", "))
	}
	if r := strings.TrimSpace(deref(q.Recommended)); r != "" {
		if len(parts) > 0 {
			parts[0] += " (" + r + ")"
		} else {
			parts = append(parts, r)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "\nRecommendation: " + parts[0]
}

// selectedList writes the chosen labels of an answer to a question that is not
// kept any more, after its text.
func selectedList(a gen.Answer) string {
	var list string
	switch {
	case a.NoneSelected != nil && *a.NoneSelected:
		list = "none selected"
	case a.Selected != nil:
		list = strings.Join(*a.Selected, ", ")
	}
	if list != "" && deref(a.Answer) != "" {
		return " (" + list + ")"
	}
	return list
}

// outcome ends the step the task stands on with an outcome of the step, or
// with `blocked` for an agent step. It is accepted only where it belongs: an
// agent step while its run is running, a check step while its check is pending
// and a queue step while it waits. Anywhere else it is stale and changes nothing.
func (d *decision) outcome() error {
	if d.t.State != StateActive {
		return nil
	}
	idx, ok := d.currentStep()
	if !ok {
		return nil
	}
	s := d.steps[idx]
	status := ""
	if d.t.StepStatus != nil {
		status = *d.t.StepStatus
	}
	switch s.Type {
	case gen.StepTypeAgent:
		if status != StatusRunning || !sameID(d.t.CurrentRunID, d.c.RunID) {
			return nil
		}
		// The run that produced the outcome has ended.
		d.t.CurrentRunID = nil
		delete(d.t.Interruptions, s.Key)
	case gen.StepTypeCheck:
		if status != StatusChecking || !sameID(d.t.PendingCheckID, d.c.CheckID) {
			return nil
		}
		// The check has ended: leaving the step must not cancel it.
		d.t.PendingCheckID = nil
	case gen.StepTypeQueue:
		// A dependency added during a pass of the scheduler still holds.
		if status != StatusWaiting || len(d.t.Dependencies) > 0 {
			return nil
		}
	case gen.StepTypeHuman:
		fallthrough
	default:
		return nil
	}

	key := d.c.Outcome
	blocked := s.Type == gen.StepTypeAgent && key == workflow.BlockedOutcome
	if !blocked && !d.c.verifiedEmpty && !hasOutcome(s, key) {
		return d.invalid("The step has no outcome " + key)
	}
	if d.c.PullRequestURL != nil && !blocked {
		d.t.PullRequestURL = d.c.PullRequestURL
	}
	if d.c.Comment != "" || s.Type != gen.StepTypeQueue {
		result := NewComment{
			Kind: "result", StepKey: str(s.Key), StepName: str(s.Name), Outcome: str(key), RunID: d.c.RunID, Body: d.c.Comment,
		}
		if _, back := EarlierTarget(d.steps, s.Key, key); back {
			if s.Type == gen.StepTypeAgent && d.c.ReturnReason != "" {
				result.ReturnReason = str(d.c.ReturnReason)
			}
			why, _ := ReturnReasonOf(d.steps, s.Key, deref(result.ReturnReason), d.c.Comment)
			d.fx.Returned = string(why)
		}
		d.fx.Comments = append(d.fx.Comments, result)
	}
	if blocked {
		delete(d.t.Approvals, s.Key)
		return d.attention(ReasonAgentBlocked, d.c.Comment)
	}
	to := outcomeTo(s, key)
	if d.c.verifiedEmpty {
		to = "done"
	} else if d.c.FollowNext {
		to = "next"
	}
	if s.Type == gen.StepTypeAgent {
		delete(d.t.Failures, s.Key) // The step succeeded.
		if judges(s) {
			d.recordApproval(idx, key)
			d.recordReviewed(idx, to)
		} else if first, ok := d.outdatedApproval(idx, to); ok {
			d.reviewAgain(first, idx)
			return nil
		}
		d.keepQuestions(idx, to)
	}
	d.leaveStep()
	d.follow(idx, to)
	if d.t.State == StateCanceled {
		d.setCancelReason(d.c.CancelReason)
	}
	return nil
}

func sameID(a, b *uuid.UUID) bool { return a != nil && b != nil && *a == *b }

// keepQuestions keeps the questions of an agent result for an answers step
// that follows, and drops them otherwise.
func (d *decision) keepQuestions(idx int, to string) {
	next, ok := EffectiveNext(d.steps, idx, to, d.t.CreatedBy)
	empty := []gen.Question{}
	if ok && next >= 0 && d.steps[next].Type == gen.StepTypeHuman && d.steps[next].Human != nil &&
		d.steps[next].Human.Kind == gen.Answers && len(d.c.Questions) > 0 {
		q := d.c.Questions
		d.fx.SetQuestions = &q
		d.t.QuestionCount = len(q)
		d.t.Questions = q
		return
	}
	d.fx.SetQuestions = &empty
	d.t.QuestionCount = 0
	d.t.Questions = nil
}

func hasOutcome(s gen.Step, key string) bool {
	return slices.ContainsFunc(s.Outcomes, func(o gen.Outcome) bool { return o.Key == key })
}

// runStarting records a run the scheduler starts. It binds an unbound task to
// the runner and refuses another runner.
func (d *decision) runStarting() error {
	if d.t.State != StateActive || d.t.StepStatus == nil || *d.t.StepStatus != StatusWaiting {
		return d.invalid("The task does not wait for a run")
	}
	if d.c.RunnerID == nil {
		return d.invalid("A run needs a runner")
	}
	if d.t.RunnerID != nil && *d.t.RunnerID != *d.c.RunnerID {
		return d.invalid("The task is bound to another runner")
	}
	// Every run gets its own lease, so an earlier run on the same runner cannot
	// push any more.
	d.t.RunnerID = d.c.RunnerID
	d.t.Lease++
	d.t.StepStatus = str(StatusRunning)
	d.t.CurrentRunID = d.c.RunID
	if d.c.LeftRunner != "" {
		d.fx.Comments = append(d.fx.Comments, NewComment{Kind: "system", Code: CodeWorkKept, StepKey: d.t.StepKey, RunID: d.c.RunID, Body: d.c.LeftRunner})
	}
	return nil
}

// currentRun reports whether the command names the run the task waits for.
// Anything else is a stale report.
func (d *decision) currentRun() bool {
	return d.t.State == StateActive && d.t.StepStatus != nil && *d.t.StepStatus == StatusRunning && sameID(d.t.CurrentRunID, d.c.RunID)
}

// runNotStarted puts a task back to waiting when its run could not be sent. It
// counts no failure: the run never started. With a Reason the task needs
// attention instead, so that the scheduler does not try again.
func (d *decision) runNotStarted() error {
	if !d.currentRun() {
		return nil
	}
	d.t.StepStatus = str(StatusWaiting)
	d.t.CurrentRunID = nil
	if d.c.Unbind {
		d.unbindRunner()
		d.t.RunnerID = d.c.RunnerID // The one it moved from, or none.
	}
	if d.c.Reason != "" {
		return d.attention(d.c.Reason, d.c.Detail)
	}
	return nil
}

// runFailed handles a run that ended without a valid result. An interrupted
// run (the runner shut down or restarted) and a lost one (the runner stayed
// away) count as interruptions, and the third in a row moves the task to needs
// attention. Below that an interrupted run repeats, and a lost one waits for the
// runner. A usage limit repeats the run without counting. Otherwise the first
// failure repeats the run and the second moves the task to needs attention.
func (d *decision) runFailed() error {
	if !d.currentRun() {
		return nil
	}
	idx, ok := d.currentStep()
	if !ok {
		d.t.CurrentRunID = nil
		return d.attention(ReasonStepMissing, "The step does not exist any more.")
	}
	key := d.steps[idx].Key
	d.t.CurrentRunID = nil
	if d.c.Interrupted || d.c.Lost {
		return d.interrupted(key)
	}
	delete(d.t.Interruptions, key)
	if d.c.SignedOut {
		d.t.StepStatus = str(StatusWaiting)
		d.system("signed_out", "Codex is signed out on this runner. The step waits for an available account.")
		return nil
	}
	if d.c.UsageLimit {
		d.t.StepStatus = str(StatusWaiting)
		d.system(CodeUsageLimit, "The run stopped at a usage limit. It starts again after the pause.")
		return nil
	}
	d.t.Failures[key]++
	if d.t.Failures[key] >= maxFailures {
		return d.attention(ReasonRunFailed, d.c.Detail)
	}
	d.t.StepStatus = str(StatusWaiting)
	d.system(CodeRunRepeated, d.c.Detail)
	return nil
}

// interrupted counts a run of the step that the runner did not finish.
func (d *decision) interrupted(key string) error {
	d.t.Interruptions[key]++
	// The third one needs a reason that does not continue by itself.
	if n := d.t.Interruptions[key]; n >= maxInterruptions {
		return d.attention(ReasonRunFailed, fmt.Sprintf(
			"The runner interrupted the run of this step %d times in a row. The last time: %s", n, d.c.Detail))
	}
	// A paused runner keeps the task of a run that is lost: it waits for Resume.
	if d.c.Lost && d.t.OnPausedRunner {
		return d.attention(ReasonRunnerLost, strings.TrimSpace(d.c.Detail+" "+runnerLostHint))
	}
	if d.c.Lost {
		d.t.StepStatus = str(StatusWaiting)
		return d.releaseRunner()
	}
	d.t.StepStatus = str(StatusWaiting)
	d.system(CodeRunInterrupted, d.c.Detail)
	return nil
}

// runnerReturned puts a task that waited for its lost runner back on its step.
// Visits, failures and interruptions stay.
func (d *decision) runnerReturned() error {
	if err := d.require(StateNeedsAttention); err != nil {
		return err
	}
	if deref(d.t.AttentionReason) != ReasonRunnerLost || !sameID(d.t.RunnerID, d.c.RunnerID) {
		return d.invalid("The task does not wait for this runner")
	}
	d.t.AttentionReason, d.t.AttentionDetail, d.t.AttentionAt = nil, nil, nil
	d.t.PassedOnReason, d.t.PersonReason, d.t.AttentionLevel = nil, nil, nil
	d.system(CodeRunnerReturned, "The runner of the task is back. The task continues.")
	idx, ok := d.currentStep()
	if !ok {
		d.setState(StateActive)
		return d.attention(ReasonStepMissing, "The step the task stood on does not exist any more.")
	}
	switch d.steps[idx].Type {
	case gen.StepTypeAgent, gen.StepTypeQueue:
		d.restoreActive(idx, str(StatusWaiting))
	case gen.StepTypeCheck:
		d.restoreActive(idx, str(StatusChecking))
	case gen.StepTypeHuman:
		fallthrough
	default:
		d.enter(idx, false)
	}
	return nil
}

// runStopped handles a run a person stopped.
func (d *decision) runStopped() error {
	if !d.currentRun() {
		return nil
	}
	d.t.CurrentRunID = nil
	d.clearInterruptions()
	if d.c.Reason == ReasonLimitReached {
		return d.attention(ReasonLimitReached, d.c.Detail)
	}
	return d.attention(ReasonStopped, "A person stopped the run.")
}

// workflowChanged repairs an active task after its workflow changed. A task
// whose step is gone moves to needs attention. A task whose step changed its
// type under the same key enters the step again.
func (d *decision) workflowChanged() error {
	if d.t.State != StateActive || d.t.StepKey == nil {
		return nil
	}
	idx, ok := d.currentStep()
	if !ok {
		return d.attention(ReasonStepMissing, "The step "+*d.t.StepKey+" does not exist any more.")
	}
	if d.t.StepStatus != nil && !compatible(*d.t.StepStatus, d.steps[idx].Type) {
		d.leaveStep()
		d.system(CodeStepChanged, "The step changed. The task entered it again.")
		d.enter(idx, false)
	}
	return nil
}
