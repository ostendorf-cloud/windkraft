// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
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
)

// Who created a task.
const (
	CreatorUser  = "user"
	CreatorAgent = "agent"
)

// maxFailures is how many failed runs of one step end the repeat: the first
// failure repeats the run, the second moves the task to needs attention.
const maxFailures = 2

// Task is the part of a task the decision needs. The decision never touches
// the database: it reads this snapshot and returns the new one.
type Task struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	Number    int64
	Priority  string
	CreatedBy string

	State        string
	StepKey      *string
	StepStatus   *string
	EntryStepKey *string
	StepEntered  *time.Time

	RunnerID       *uuid.UUID
	PullRequestURL *string
	CurrentRunID   *uuid.UUID

	AttentionReason *string
	AttentionDetail *string
	AttentionAt     *time.Time

	DeferredState      *string
	DeferredStepStatus *string

	// Visits and Failures count per step key.
	Visits   map[string]int
	Failures map[string]int
	// QuestionCount is how many questions the last agent step kept.
	QuestionCount int
	// OpenRequestID is the pending request for a person, if any.
	OpenRequestID *uuid.UUID
	// PendingCheckID is the check that waits for the runner, if any.
	PendingCheckID *uuid.UUID
}

// Clone returns a copy whose maps can change without touching the original.
func (t Task) Clone() Task {
	t.Visits = maps0(t.Visits)
	t.Failures = maps0(t.Failures)
	return t
}

func maps0(m map[string]int) map[string]int {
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
	CmdRespond         CommandKind = "respond"          // the answer of a person
	CmdOutcome         CommandKind = "outcome"          // a step ended with an outcome
	CmdRunStarting     CommandKind = "run_starting"     // the scheduler starts a run
	CmdRunFailed       CommandKind = "run_failed"       // a run failed
	CmdAttention       CommandKind = "attention"        // needs attention for a given reason
	CmdWorkflowChanged CommandKind = "workflow_changed" // the steps of the workflow changed
)

// Command is the input of the transition function.
type Command struct {
	Kind CommandKind
	Now  time.Time
	// NewID makes the IDs of requests and checks the command creates.
	NewID func() uuid.UUID
	// UserID is the person behind the command, if any.
	UserID *uuid.UUID

	// StepKey: the step to move to.
	StepKey string
	// RunnerID: the runner of a rebind. Nil lets the scheduler choose.
	RunnerID *uuid.UUID
	// Response: the answer of a person.
	Response *Response

	// Outcome, Comment and RunID: how a step ended. Questions and
	// PullRequestURL come from the result of an agent step.
	Outcome        string
	Comment        string
	RunID          *uuid.UUID
	Questions      []gen.Question
	PullRequestURL *string

	// Reason and Detail: why a task needs attention, or why a run failed.
	Reason string
	Detail string
	// UsageLimit marks a failed run that stopped at a usage limit. It does not
	// count as a failure.
	UsageLimit bool
	// Lost marks a run lost without a repeat, for example after the runner
	// stayed away.
	Lost bool
}

// Response is what a person answers on a human step.
type Response struct {
	RequestID uuid.UUID
	Outcome   string
	Comment   string
	Answers   []gen.Answer
}

// Change is the result of the transition function: the new task and what has
// to happen besides saving it.
type Change struct {
	Task    Task
	Effects Effects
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
	// SetQuestions replaces the kept questions. Nil leaves them, an empty
	// list drops them.
	SetQuestions *[]gen.Question
	// Comments are written on the task, in order.
	Comments []NewComment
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
}

// RequestClose closes a request.
type RequestClose struct {
	ID         uuid.UUID
	Resolution string // answered or canceled
	Outcome    *string
	UserID     *uuid.UUID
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
	Kind     string // comment, result, response or system
	UserID   *uuid.UUID
	StepKey  *string
	StepName *string
	Outcome  *string
	RunID    *uuid.UUID
	Body     string
}

// Decide is the one transition function of a task. It applies the rules of
// "Life of a task" and "Steps" in the contract to a snapshot and returns the
// new snapshot with the effects. It has no side effects. A command that is not
// valid in the state of the task returns an error of package problem.
func Decide(t Task, steps []gen.Step, c Command) (Change, error) {
	d := &decision{t: t.Clone(), steps: steps, c: c}
	if err := d.run(); err != nil {
		return Change{}, err
	}
	return Change{Task: d.t, Effects: d.fx}, nil
}

type decision struct {
	t     Task
	steps []gen.Step
	c     Command
	fx    Effects
}

func (d *decision) run() error {
	switch d.c.Kind {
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
	case CmdRespond:
		return d.respond()
	case CmdOutcome:
		return d.outcome()
	case CmdRunStarting:
		return d.runStarting()
	case CmdRunFailed:
		return d.runFailed()
	case CmdAttention:
		return d.attention(d.c.Reason, d.c.Detail)
	case CmdWorkflowChanged:
		return d.workflowChanged()
	}
	return fmt.Errorf("unknown command %q", d.c.Kind)
}

// Actions lists the actions valid now, in the order of the contract.
func Actions(t Task) []gen.TaskAction {
	switch t.State {
	case StateNew:
		return []gen.TaskAction{gen.Defer, gen.Cancel}
	case StateBacklog:
		return []gen.TaskAction{gen.Activate, gen.Cancel}
	case StateActive:
		a := []gen.TaskAction{gen.Defer, gen.Cancel}
		if t.StepStatus != nil && *t.StepStatus == StatusWaitingForPerson {
			a = append([]gen.TaskAction{gen.Respond}, a...)
		}
		return a
	case StateNeedsAttention:
		return []gen.TaskAction{gen.Retry, gen.Move, gen.Rebind, gen.Defer, gen.Cancel}
	}
	return []gen.TaskAction{}
}

// InitialState is the state of a new task. A task of a person starts in the
// state it asks for. A task that no person created starts in the backlog
// unless the workflow has a triage approval: a human step that is skipped
// for the tasks of a person. So no such task runs unseen.
func InitialState(createdBy, requested string, steps []gen.Step) string {
	if createdBy == CreatorUser {
		if requested == StateBacklog {
			return StateBacklog
		}
		return StateNew
	}
	for _, s := range steps {
		if s.Type == gen.StepTypeHuman && s.SkipForUserTasks != nil && *s.SkipForUserTasks {
			return StateNew
		}
	}
	return StateBacklog
}

func (d *decision) invalid(title string) error { return problem.InvalidState(title) }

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

func (d *decision) system(body string) {
	d.fx.Comments = append(d.fx.Comments, NewComment{Kind: "system", StepKey: d.t.StepKey, Body: body})
}

// leaveStep ends everything that belongs to the step the task stands on:
// the run, the check and the open request. A run that has ended already is not
// in CurrentRunID any more, so the caller clears it first.
func (d *decision) leaveStep(requestResolution string) {
	if d.t.CurrentRunID != nil {
		id := *d.t.CurrentRunID
		d.fx.StopRun = &id
		d.t.CurrentRunID = nil
	}
	if d.t.PendingCheckID != nil {
		id := *d.t.PendingCheckID
		d.fx.CancelCheck = &id
		d.t.PendingCheckID = nil
	}
	if d.t.OpenRequestID != nil {
		d.fx.CloseRequest = &RequestClose{ID: *d.t.OpenRequestID, Resolution: requestResolution}
		d.t.OpenRequestID = nil
	}
	d.t.StepStatus = nil
}

func (d *decision) setState(state string) { d.t.State = state }

// finish ends the task as done or canceled.
func (d *decision) finish(state string) {
	d.leaveStep("canceled")
	d.setState(state)
	d.t.AttentionReason, d.t.AttentionDetail, d.t.AttentionAt = nil, nil, nil
	d.t.DeferredState, d.t.DeferredStepStatus = nil, nil
	d.fx.EndSessions = true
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
	d.leaveStep("canceled")
	d.setState(StateNeedsAttention)
	d.t.AttentionReason = &reason
	if detail == "" {
		d.t.AttentionDetail = nil
	} else {
		d.t.AttentionDetail = &detail
	}
	now := d.c.Now
	d.t.AttentionAt = &now
	d.fx.Inbox = true
	body := "The task needs attention: " + strings.ReplaceAll(reason, "_", " ") + "."
	if detail != "" && reason != ReasonAgentBlocked {
		body += " " + detail
	}
	d.system(body)
	return nil
}

// enter puts the task on the step at idx. It skips a step that a person's task
// skips, counts the visit, refuses a visit over the limit and sets up what
// the type of the step needs. count is false when the task returns to its step
// without a new visit.
func (d *decision) enter(idx int, count bool) {
	for {
		if idx >= len(d.steps) {
			d.finish(StateDone)
			return
		}
		s := d.steps[idx]
		if s.SkipForUserTasks != nil && *s.SkipForUserTasks && d.t.CreatedBy == CreatorUser {
			idx++
			continue
		}

		d.t.StepKey = str(s.Key)
		if count {
			d.t.Visits[s.Key]++
			if s.MaxVisits != nil && d.t.Visits[s.Key] > *s.MaxVisits {
				d.setState(StateActive) // so attention accepts it
				_ = d.attention(ReasonVisitLimit, fmt.Sprintf("The step %s was entered more than %d times.", s.Name, *s.MaxVisits))
				return
			}
		}
		now := d.c.Now
		d.t.StepEntered = &now
		d.setState(StateActive)
		d.t.AttentionReason, d.t.AttentionDetail, d.t.AttentionAt = nil, nil, nil

		switch s.Type {
		case gen.StepTypeAgent:
			d.t.StepStatus = str(StatusWaiting)
			return
		case gen.StepTypeQueue:
			to := s.Outcomes[0].To
			if next, ok := d.target(idx, to); ok && next >= 0 && d.steps[next].Type == gen.StepTypeAgent {
				d.t.StepStatus = str(StatusWaiting)
				return
			}
			// The next step is no agent step: the task leaves at once.
			d.t.StepStatus = nil
			d.follow(idx, to)
			return
		case gen.StepTypeHuman:
			if s.Human != nil && s.Human.Kind == gen.Answers && s.Human.SkipWithoutQuestions != nil &&
				*s.Human.SkipWithoutQuestions && d.t.QuestionCount == 0 {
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

// target resolves a target of an outcome of the step at idx. ok is false for
// a step key the workflow lacks. The index is -1 for done and -2 for canceled.
func (d *decision) target(idx int, to string) (int, bool) {
	switch to {
	case "next":
		if idx+1 >= len(d.steps) {
			return -1, true
		}
		return idx + 1, true
	case "done":
		return -1, true
	case "canceled":
		return -2, true
	}
	i := d.stepIndex(to)
	return i, i >= 0
}

// follow goes where the target of an outcome points.
func (d *decision) follow(idx int, to string) {
	next, ok := d.target(idx, to)
	switch {
	case !ok:
		_ = d.attention(ReasonStepMissing, "The step "+to+" does not exist.")
	case next == -1:
		d.finish(StateDone)
	case next == -2:
		d.finish(StateCanceled)
	default:
		d.enter(next, true)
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
	}
	switch h.Kind {
	case gen.Approval:
		req.Outcomes = []string{"approve", "reject"}
	case gen.Answers:
		req.Outcomes = []string{"answered"}
	default:
		req.Outcomes = []string{"done"}
	}
	d.fx.OpenRequest = req
	d.t.OpenRequestID = &req.ID
	d.t.StepStatus = str(StatusWaitingForPerson)
	d.fx.Inbox = true
}

func (d *decision) openCheck(s gen.Step) {
	switch {
	case d.t.PullRequestURL == nil || *d.t.PullRequestURL == "":
		_ = d.attention(ReasonCheckError, "The task has no pull request.")
	case d.t.RunnerID == nil:
		_ = d.attention(ReasonCheckError, "The task is bound to no runner.")
	default:
		timeout := 7200
		if s.Check != nil && s.Check.TimeoutSeconds != nil {
			timeout = *s.Check.TimeoutSeconds
		}
		action := ""
		if s.Check != nil {
			action = string(s.Check.Action)
		}
		check := &CheckOpen{ID: d.c.NewID(), StepKey: s.Key, Action: action, TimeoutSeconds: timeout, RunnerID: *d.t.RunnerID}
		d.fx.OpenCheck = check
		d.t.PendingCheckID = &check.ID
		d.t.StepStatus = str(StatusChecking)
	}
}

func (d *decision) start() error {
	if err := d.require(StateNew); err != nil {
		return err
	}
	idx := 0
	if d.t.EntryStepKey != nil {
		if i := d.stepIndex(*d.t.EntryStepKey); i >= 0 {
			idx = i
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
	d.leaveStep("canceled")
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

// restoreActive puts the task back on the step it stood on before defer.
func (d *decision) restoreActive(idx int, status *string) {
	s := d.steps[idx]
	d.setState(StateActive)
	switch {
	case status != nil && *status == StatusWaitingForPerson:
		// Defer closed the request. The task asks again with a new request.
		d.openRequest(s)
	case status != nil && *status == StatusChecking:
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
	d.finish(StateCanceled)
	return nil
}

// resetCounters drops the failure and visit count of a step.
func (d *decision) resetCounters(key string) {
	delete(d.t.Visits, key)
	delete(d.t.Failures, key)
}

func (d *decision) retry() error {
	if err := d.require(StateNeedsAttention); err != nil {
		return err
	}
	idx, ok := d.currentStep()
	if !ok {
		return d.invalid("The step does not exist any more: move the task to another step")
	}
	d.leaveStep("canceled")
	d.resetCounters(d.steps[idx].Key)
	d.enter(idx, true)
	return nil
}

func (d *decision) move() error {
	if err := d.require(StateNeedsAttention); err != nil {
		return err
	}
	idx := d.stepIndex(d.c.StepKey)
	if idx < 0 {
		return problem.Invalid(problem.Field("step_key", gen.UnknownStep))
	}
	d.leaveStep("canceled")
	d.resetCounters(d.c.StepKey)
	d.enter(idx, true)
	return nil
}

func (d *decision) rebind() error {
	if err := d.require(StateNeedsAttention); err != nil {
		return err
	}
	idx, ok := d.currentStep()
	if !ok {
		return d.invalid("The step does not exist any more: move the task to another step")
	}
	d.leaveStep("canceled")
	d.fx.EndSessions = true
	if d.t.RunnerID != nil {
		old := *d.t.RunnerID
		d.fx.Cleanup = &old
	}
	d.t.RunnerID = d.c.RunnerID
	delete(d.t.Failures, d.steps[idx].Key)
	d.enter(idx, false)
	return nil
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
	to := outcomeTo(s, r.Outcome)
	outcome := r.Outcome
	d.fx.CloseRequest = &RequestClose{ID: *d.t.OpenRequestID, Resolution: "answered", Outcome: &outcome, UserID: d.c.UserID}
	d.t.OpenRequestID = nil
	d.fx.Comments = append(d.fx.Comments, NewComment{
		Kind: "response", UserID: d.c.UserID, StepKey: str(s.Key), StepName: str(s.Name), Outcome: &outcome,
		Body: responseBody(r),
	})
	d.leaveStep("canceled")
	d.follow(idx, to)
	return nil
}

// responseBody writes the comment and the answers of a person as Markdown.
func responseBody(r *Response) string {
	var b strings.Builder
	b.WriteString(r.Comment)
	for _, a := range r.Answers {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString("**" + a.QuestionId + "**: " + a.Answer)
	}
	return b.String()
}

// outcome ends the step the task stands on with an outcome of the step, or
// with `blocked` for an agent step.
func (d *decision) outcome() error {
	if err := d.require(StateActive); err != nil {
		return err
	}
	idx, ok := d.currentStep()
	if !ok {
		return d.attention(ReasonStepMissing, "The step does not exist any more.")
	}
	s := d.steps[idx]
	key := d.c.Outcome
	blocked := s.Type == gen.StepTypeAgent && key == workflow.BlockedOutcome
	if !blocked && !hasOutcome(s, key) {
		return d.invalid("The step has no outcome " + key)
	}
	if d.c.PullRequestURL != nil {
		d.t.PullRequestURL = d.c.PullRequestURL
	}
	// The run that produced the outcome has ended.
	d.t.CurrentRunID = nil
	if d.c.Comment != "" || s.Type != gen.StepTypeQueue {
		d.fx.Comments = append(d.fx.Comments, NewComment{
			Kind: "result", StepKey: str(s.Key), StepName: str(s.Name), Outcome: str(key), RunID: d.c.RunID, Body: d.c.Comment,
		})
	}
	if blocked {
		return d.attention(ReasonAgentBlocked, d.c.Comment)
	}
	if s.Type == gen.StepTypeAgent {
		d.keepQuestions(idx, outcomeTo(s, key))
	}
	d.leaveStep("canceled")
	d.follow(idx, outcomeTo(s, key))
	return nil
}

// keepQuestions keeps the questions of an agent result for an answers step
// that follows, and drops them otherwise.
func (d *decision) keepQuestions(idx int, to string) {
	next, ok := d.target(idx, to)
	empty := []gen.Question{}
	if ok && next >= 0 && d.steps[next].Type == gen.StepTypeHuman && d.steps[next].Human != nil &&
		d.steps[next].Human.Kind == gen.Answers && len(d.c.Questions) > 0 {
		q := d.c.Questions
		d.fx.SetQuestions = &q
		d.t.QuestionCount = len(q)
		return
	}
	d.fx.SetQuestions = &empty
	d.t.QuestionCount = 0
}

func hasOutcome(s gen.Step, key string) bool {
	return slices.ContainsFunc(s.Outcomes, func(o gen.Outcome) bool { return o.Key == key })
}

func (d *decision) runStarting() error {
	if d.t.State != StateActive || d.t.StepStatus == nil || *d.t.StepStatus != StatusWaiting {
		return d.invalid("The task does not wait for a run")
	}
	d.t.StepStatus = str(StatusRunning)
	d.t.CurrentRunID = d.c.RunID
	return nil
}

// runFailed handles a run that ended without a valid result. A usage limit
// repeats the run without counting. A lost run (the runner stayed away) is not
// repeated. Otherwise the first failure repeats the run and the second moves
// the task to needs attention.
func (d *decision) runFailed() error {
	if err := d.require(StateActive); err != nil {
		return err
	}
	idx, ok := d.currentStep()
	if !ok {
		return d.attention(ReasonStepMissing, "The step does not exist any more.")
	}
	key := d.steps[idx].Key
	d.t.CurrentRunID = nil
	switch {
	case d.c.Lost:
		return d.attention(ReasonRunnerLost, d.c.Detail)
	case d.c.UsageLimit:
		d.t.StepStatus = str(StatusWaiting)
		d.system("The run stopped at a usage limit. It starts again after the pause.")
		return nil
	}
	d.t.Failures[key]++
	if d.t.Failures[key] >= maxFailures {
		return d.attention(ReasonRunFailed, d.c.Detail)
	}
	d.t.StepStatus = str(StatusWaiting)
	body := "The run failed and is repeated once."
	if d.c.Detail != "" {
		body += " " + d.c.Detail
	}
	d.system(body)
	return nil
}

// workflowChanged moves an active task whose step the new workflow lacks to
// needs attention.
func (d *decision) workflowChanged() error {
	if d.t.State != StateActive || d.t.StepKey == nil {
		return nil
	}
	if _, ok := d.currentStep(); ok {
		return nil
	}
	return d.attention(ReasonStepMissing, "The step "+*d.t.StepKey+" does not exist any more.")
}
