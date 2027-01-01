// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// NotificationKind says what happened that a person should hear about.
//
// The dispatcher sends every kind through every channel, so a
// new kind needs no change to a channel.
type NotificationKind string

// The kinds of a notification.
const (
	// NotifyNeedsPerson: a task waits for a person. Reason says why.
	NotifyNeedsPerson NotificationKind = "needs_person"
	// NotifyDone: a task is done.
	NotifyDone NotificationKind = "done"
	// NotifyRunnerNotReady: the host of a runner cannot prepare runs. It is
	// about no task, Title is the name of the runner and Reason the cause.
	NotifyRunnerNotReady NotificationKind = "runner_not_ready"
	// NotifyUsageReview: a usage review has its report. It is about no task.
	NotifyUsageReview NotificationKind = "usage_review"
	// NotifyRunnerDisconnected: a runner that takes work stays without a connection.
	// It is about no task, Title is the name of the runner and Since its last
	// sight.
	NotifyRunnerDisconnected NotificationKind = "runner_disconnected"
)

// Reasons a task needs a person.
const (
	ReasonHumanStep      = "human_step"
	ReasonNeedsAttention = "needs_attention"
	// ReasonSecretCaught: a runner caught a secret. The person replaces a login.
	// The notification may have no task.
	ReasonSecretCaught = "secret_caught"
	// ReasonDefaultBranchRed: the default branch of a project is red and its
	// merges are held. The notification is about the repair task.
	ReasonDefaultBranchRed = "default_branch_red"
	// ReasonProposal: the orchestrator proposes an action. The notification may
	// have no task.
	ReasonProposal = "proposal"
	// ReasonOrchestratorNotReacting: the orchestrator does not react, and its
	// items went to a person. The notification has no task.
	ReasonOrchestratorNotReacting = "orchestrator_not_reacting"
)

// Level says how urgent an item is that needs a person. It decides when the
// item is pushed. The kinds that need nobody to act have none.
type Level string

// The levels of urgency.
const (
	// LevelNormal waits in the inbox and is not pushed.
	LevelNormal Level = "normal"
	// LevelImportant is pushed after a short wait, unless it is answered by then.
	LevelImportant Level = "important"
	// LevelUrgent is pushed at once.
	LevelUrgent Level = "urgent"
)

// CaughtSecret names a secret a runner caught. It never holds the value.
type CaughtSecret struct {
	Source string `json:"source"`
	// Name is the variable or the kind of token, or empty.
	Name   string `json:"name"`
	Runner string `json:"runner"`
	// RunID is kept to tell a repeated report apart. It is not sent.
	RunID uuid.UUID `json:"run_id"`
}

// Notification is one thing a person is told about.
type Notification struct {
	Kind NotificationKind
	// Reason is ReasonHumanStep, ReasonNeedsAttention, ReasonSecretCaught or
	// ReasonProposal for NotifyNeedsPerson and empty for the other kinds.
	Reason   string
	Audience gen.AttentionAudience
	// Level is set for NotifyNeedsPerson and empty for the other kinds.
	Level Level
	// RunnerID is set for the kinds about a runner only, which have no task and
	// no project.
	RunnerID uuid.UUID
	// Since is set for NotifyRunnerDisconnected: when the runner was seen last.
	Since      *time.Time
	TaskID     uuid.UUID
	ProjectID  uuid.UUID
	TaskNumber int64
	// Title is the title of the task, at most 200 characters.
	Title      string
	OccurredAt time.Time
	// Secret is set for ReasonSecretCaught. TaskID, ProjectID and TaskNumber are
	// then zero when the run had no task.
	Secret *CaughtSecret
	// Orchestrator is set for ReasonOrchestratorNotReacting.
	Orchestrator *NotReacting
	// HeldUntil is the latest time the notification goes out, when it waits for
	// the round of the task. Nil: it goes out at once.
	HeldUntil *time.Time
}

// Notifier tells people about what happens to a task, for example by web push
// or a webhook.
type Notifier interface {
	// Notify stores the notification in the transaction of the change that
	// caused it (the outbox pattern): a notification is never lost between the
	// commit and the send, and a rolled back change sends nothing.
	Notify(ctx context.Context, tx *sqlcgen.Queries, n Notification) error
	// Wake asks the sender to look for new notifications. The engine calls it
	// after the transaction committed. It never waits.
	Wake()
}

// Options are the inputs of a Service.
type Options struct {
	Pool   *pgxpool.Pool
	Bus    events.Bus
	Hub    Hub
	Notify Notifier
	// Release is the version of this server. A run records it. Empty means
	// "dev".
	Release string
	// AppURL is the address of the web app with its path, without a trailing
	// slash. Empty leaves the task URL out of the brief.
	AppURL string
	// Observe receives the events the domain metrics count. Nil does nothing.
	Observe Observer
	// Standing reads what the orchestrator may do. Without it the engine acts
	// as with the orchestrator off.
	Standing StandingSource
	// Alert sends the alarms for an operator. Nil does nothing.
	Alert Alerter
	// AlertWaitThreshold is how long a task may wait for a runner before it
	// raises an alarm. Zero means DefaultAlertWaitThreshold.
	AlertWaitThreshold time.Duration
	// ResumeSessions lets a repeated run continue the agent session on the
	// same runner. Off by default: every run is a fresh process.
	ResumeSessions bool
	Logger         *slog.Logger
	// Now and NewID are injected for tests.
	Now   func() time.Time
	NewID func() uuid.UUID
}

// Service runs the transitions of tasks. Everything that changes a task goes
// through Service.Do and Tx.Transition.
type Service struct {
	pool   *pgxpool.Pool
	bus    events.Bus
	hub    Hub
	notify Notifier
	// observer and alerter are nil when nobody listens.
	observer Observer
	alerter  Alerter
	// waitThreshold is how long a task may wait before it raises an alarm.
	waitThreshold time.Duration
	logger        *slog.Logger
	// resumeSessions lets a repeated run continue its agent session.
	resumeSessions bool
	release        string
	appURL         string
	now            func() time.Time
	newID          func() uuid.UUID
	wake           chan struct{}
	// merged is called after a merge of a project. It may be nil.
	merged func(projectID uuid.UUID)
	// alarms is the in-memory state of the threshold alarms of the scheduler.
	alarms alarmState
	// startedAt is when this process built the service.
	startedAt time.Time
	// standingSource reads what the orchestrator may do, or is nil.
	standingSource StandingSource
	// turns builds, stores and performs the turns of the built-in orchestrator.
	turns Turns
	// usageInput computes the numbers of a usage review.
	usageInput UsageInput
	// watched is when the checks of the orchestrator ran last.
	watched time.Time
}

// SetHub sets the hub after the service was built, because the hub needs the
// reports of the service. Call it once, before the scheduler runs.
func (s *Service) SetHub(h Hub) { s.hub = h }

// SetMergeListener sets who hears of a merge the server sees. It never blocks.
// Call it before the service is used.
func (s *Service) SetMergeListener(f func(projectID uuid.UUID)) { s.merged = f }

// NewService returns a service. A missing hub, bus or notifier is replaced by
// one that does nothing.
func NewService(o Options) *Service {
	if o.Release == "" {
		o.Release = "dev"
	}
	s := &Service{
		release: o.Release,
		appURL:  o.AppURL,
		pool:    o.Pool, bus: o.Bus, hub: o.Hub, notify: o.Notify, logger: o.Logger,
		now: o.Now, newID: o.NewID, wake: make(chan struct{}, 1),
		standingSource: o.Standing,
		observer:       o.Observe, alerter: o.Alert, waitThreshold: o.AlertWaitThreshold, resumeSessions: o.ResumeSessions,
	}
	if s.waitThreshold <= 0 {
		s.waitThreshold = DefaultAlertWaitThreshold
	}
	if s.bus == nil {
		s.bus = events.Discard{}
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	if s.now == nil {
		s.now = time.Now
	}
	s.startedAt = s.now()
	if s.newID == nil {
		s.newID = func() uuid.UUID {
			id, err := uuid.NewV7()
			if err != nil {
				return uuid.New()
			}
			return id
		}
	}
	return s
}

// Release is the version of this server.
func (s *Service) Release() string { return s.release }

// Pool returns the database pool.
func (s *Service) Pool() *pgxpool.Pool { return s.pool }

// Bus returns the event bus.
func (s *Service) Bus() events.Bus { return s.bus }

// Now returns the time of the service.
func (s *Service) Now() time.Time { return s.now() }

// Wake asks the scheduler to look at the tasks now, without waiting for its tick.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// afterCommitTimeout bounds the work that follows a commit: frames, push, events.
const afterCommitTimeout = 30 * time.Second

// Tx is one transaction of the service. The effects that reach beyond the
// database (events, frames to the hub, push) run after the commit.
type Tx struct {
	s     *Service
	q     *sqlcgen.Queries
	after []func(context.Context)
}

// Queries returns the queries of the transaction.
func (t *Tx) Queries() *sqlcgen.Queries { return t.q }

// Service returns the service of the transaction.
func (t *Tx) Service() *Service { return t.s }

// After queues work for after the commit. It does not run when the
// transaction rolls back.
func (t *Tx) After(f func(context.Context)) { t.after = append(t.after, f) }

// Publish queues an event for after the commit.
func (t *Tx) Publish(e events.Event) { t.After(func(context.Context) { t.s.bus.Publish(e) }) }

// Do runs fn in one transaction and then the queued work.
func (s *Service) Do(ctx context.Context, fn func(tx *Tx) error) error {
	tx := &Tx{s: s}
	err := db.InTx(ctx, s.pool, func(q *sqlcgen.Queries) error {
		tx.q = q
		return fn(tx)
	})
	if err != nil {
		return err
	}
	// The work after the commit must not stop because the request ended.
	afterCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), afterCommitTimeout)
	defer cancel()
	for _, f := range tx.after {
		f(afterCtx)
	}
	return nil
}

// Apply runs one command on one task in its own transaction and returns the
// task after it.
func (s *Service) Apply(ctx context.Context, taskID uuid.UUID, cmd Command) (sqlcgen.Task, error) {
	var out sqlcgen.Task
	err := s.Do(ctx, func(tx *Tx) error {
		change, err := tx.Transition(ctx, taskID, cmd)
		if err != nil {
			return err
		}
		out, err = tx.q.GetTask(ctx, change.Task.ID)
		return err
	})
	return out, err
}

// Snapshot loads what the decision needs for a task and its workflow. The task
// row is locked when lock is true.
func (t *Tx) Snapshot(ctx context.Context, taskID uuid.UUID, lock bool) (sqlcgen.Task, Task, []gen.Step, error) {
	var row sqlcgen.Task
	var err error
	if lock {
		row, err = t.q.GetTaskForUpdate(ctx, taskID)
	} else {
		row, err = t.q.GetTask(ctx, taskID)
	}
	if db.IsNoRows(err) {
		return row, Task{}, nil, problem.ErrNotFound
	}
	if err != nil {
		return row, Task{}, nil, fmt.Errorf("load task: %w", err)
	}
	project, err := t.q.GetProject(ctx, row.ProjectID)
	if err != nil {
		return row, Task{}, nil, fmt.Errorf("load project: %w", err)
	}
	version, err := workflow.OfTask(ctx, t.q, row.WorkflowRevisionID, row.WorkflowID, project.WorkflowID)
	if err != nil {
		return row, Task{}, nil, err
	}
	steps := version.Steps

	counters, err := t.q.ListCounters(ctx, taskID)
	if err != nil {
		return row, Task{}, nil, fmt.Errorf("load counters: %w", err)
	}
	snap := fromRow(row)
	for _, c := range counters {
		snap.Visits[c.StepKey] = int(c.Visits)
		snap.Failures[c.StepKey] = int(c.Failures)
		snap.Interruptions[c.StepKey] = int(c.Interruptions)
		if c.ConflictReturns > 0 || c.OutdatedReturns > 0 || c.UnchangedReturns > 0 {
			snap.ConflictReturns[c.StepKey] = ReturnCounts{Conflict: int(c.ConflictReturns), Outdated: int(c.OutdatedReturns), Unchanged: int(c.UnchangedReturns)}
		}
		if c.ReturnOpen {
			snap.OpenReturn = c.StepKey
		}
		if c.ReviewedCommit != nil {
			snap.Reviewed[c.StepKey] = Reviewed{Commit: *c.ReviewedCommit, Change: deref(c.ReviewedChange)}
		}
		if c.ConflictRound {
			snap.ConflictRound = c.StepKey
		}
		if c.ApprovalIdentity != nil && c.ApprovalOutcome != nil {
			snap.Approvals[c.StepKey] = Approval{Identity: *c.ApprovalIdentity, Outcome: *c.ApprovalOutcome}
		}
	}
	if req, err := t.q.GetOpenRequest(ctx, taskID); err == nil {
		snap.OpenRequestID = &req.ID
	} else if !db.IsNoRows(err) {
		return row, Task{}, nil, fmt.Errorf("load request: %w", err)
	}
	if snap.UnsavedWork, err = t.unsavedWork(ctx, row, steps); err != nil {
		return row, Task{}, nil, err
	}
	if id, err := t.q.GetPendingCheckID(ctx, taskID); err == nil {
		snap.PendingCheckID = &id
	} else if !db.IsNoRows(err) {
		return row, Task{}, nil, fmt.Errorf("load check: %w", err)
	}
	if snap.OnPausedRunner, err = t.q.TaskCanLeavePausedRunner(ctx, taskID); err != nil {
		return row, Task{}, nil, fmt.Errorf("read whether the task can leave a paused runner: %w", err)
	}
	if _, err := t.q.TaskKeptOnRunner(ctx, taskID); err == nil {
		snap.KeptOnRunner = true
	} else if !db.IsNoRows(err) {
		return row, Task{}, nil, fmt.Errorf("read whether the task is kept on its runner: %w", err)
	}
	open, err := t.q.ListOpenDependencies(ctx, taskID)
	if err != nil {
		return row, Task{}, nil, fmt.Errorf("load dependencies: %w", err)
	}
	for _, d := range open {
		snap.Dependencies = append(snap.Dependencies, Dependency{ID: d.ID, Number: d.Number, State: d.State})
	}
	return row, snap, steps, nil
}

// unsavedWork reports Task.UnsavedWork.
func (t *Tx) unsavedWork(ctx context.Context, row sqlcgen.Task, steps []gen.Step) (bool, error) {
	if row.BranchPushed {
		return false, nil
	}
	state, err := t.q.NewestJudgedRunStateOfTask(ctx, &row.ID)
	if db.IsNoRows(err) || (err == nil && state == "succeeded") {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load the newest judged run: %w", err)
	}
	keys, err := t.q.ListSucceededStepKeysOfTask(ctx, &row.ID)
	if err != nil {
		return false, fmt.Errorf("load finished steps: %w", err)
	}
	for _, key := range keys {
		// A step that is gone from the workflow may have pushed: it counts.
		if step, ok := stepByKey(steps, key); !ok || step.Agent == nil || step.Agent.Push == nil || *step.Agent.Push {
			return true, nil
		}
	}
	return false, nil
}

func fromRow(r sqlcgen.Task) Task {
	t := Task{
		ID: r.ID, ProjectID: r.ProjectID, Number: r.Number, Branch: r.Branch, Priority: r.Priority, CreatedBy: r.CreatedBy,
		BacklogByOrchestrator: r.BacklogByOrchestrator,
		State:                 r.State, StepKey: r.StepKey, StepStatus: r.StepStatus, EntryStepKey: r.EntryStepKey,
		StepEntered: r.StepEnteredAt, RunnerID: r.RunnerID, Lease: r.Lease, PullRequestURL: r.PullRequestUrl,
		CurrentRunID: r.CurrentRunID, AttentionReason: r.AttentionReason, AttentionDetail: r.AttentionDetail,
		AttentionAt: r.AttentionAt, DeferredState: r.DeferredState, DeferredStepStatus: r.DeferredStepStatus,
		AttentionAudience: gen.AttentionAudience(r.AttentionAudience), PassedOnReason: r.PassedOnReason,
		PersonReason: (*gen.PersonReason)(r.PersonReason), NoReactionSince: r.NoReactionSince,
		AttentionLevel: (*Level)(r.AttentionLevel),
		CancelReason:   r.CancelReason,
		Visits:         map[string]int{}, Failures: map[string]int{}, Interruptions: map[string]int{}, Approvals: map[string]Approval{},
		ConflictReturns: map[string]ReturnCounts{}, Reviewed: map[string]Reviewed{},
	}
	var q []gen.Question
	if err := json.Unmarshal(r.KeptQuestions, &q); err == nil {
		t.QuestionCount = len(q)
		if len(q) > 0 {
			t.Questions = q
		}
	}
	return t
}

// Transition applies a command to a task inside the transaction: it locks the
// task, decides, saves and queues the effects.
func (t *Tx) Transition(ctx context.Context, taskID uuid.UUID, cmd Command) (Change, error) {
	row, snap, steps, err := t.Snapshot(ctx, taskID, true)
	if err != nil {
		return Change{}, err
	}
	return t.TransitionFrom(ctx, row, snap, steps, cmd)
}

// TransitionFrom is Transition for a caller that loaded the snapshot itself,
// for example to change it first. The task must be locked.
func (t *Tx) TransitionFrom(ctx context.Context, row sqlcgen.Task, snap Task, steps []gen.Step, cmd Command) (Change, error) {
	if cmd.Now.IsZero() {
		cmd.Now = t.s.now()
	}
	if cmd.NewID == nil {
		cmd.NewID = t.s.newID
	}
	standing, err := t.standing(ctx)
	if err != nil {
		return Change{}, err
	}
	cmd.Standing = standing
	change, err := Decide(snap, steps, cmd)
	if err != nil {
		return Change{}, err
	}
	if !change.Changed {
		return change, nil // Nothing to write and nothing to publish.
	}
	if cmd.Kind == CmdRespond && cmd.Response != nil && cmd.Response.Outcome == workflow.ApproveOutcome && !cmd.Orchestrator && cmd.UserID != nil {
		step, _ := stepByKey(steps, deref(row.StepKey))
		_, opens := stepByKey(steps, "open_pr")
		_, named := stepByKey(steps, "plan_approval")
		if opens && (!named || step.Key == "plan_approval") && step.Human != nil && step.Human.Kind == gen.Approval {
			if err := approvePublication(ctx, t.q, row, cmd.Response.Comment); err != nil {
				return Change{}, err
			}
		}
	}
	if cmd.Kind == CmdOutcome && cmd.Outcome == "opened" && deref(row.StepKey) == "open_pr" && row.PullRequestUrl == nil && change.Task.PullRequestURL != nil && cmd.RunID != nil {
		p, err := evidence(ctx, t.q, row.ID)
		if err != nil {
			return Change{}, err
		}
		if p.AgentReason != "" && p.AgentRun == *cmd.RunID {
			change.Effects.Comments = append(change.Effects.Comments, NewComment{Kind: "system", Code: p.AgentReason, Body: publicationReasons[p.AgentReason], RunID: cmd.RunID, StepKey: row.StepKey})
		}
	}
	round, err := t.save(ctx, row, change)
	if err != nil {
		return Change{}, err
	}
	if err := t.publishChange(ctx, row.Title, snap, change, round); err != nil {
		return Change{}, err
	}
	if err := t.wakeForChange(ctx, snap, cmd, change); err != nil {
		return Change{}, err
	}
	return change, nil
}

// save writes a change. It reports whether a round of opinions started for the
// approval the change opened.
func (t *Tx) save(ctx context.Context, row sqlcgen.Task, c Change) (bool, error) {
	task, fx := c.Task, c.Effects
	kept := row.KeptQuestions
	if fx.SetQuestions != nil {
		raw, err := json.Marshal(*fx.SetQuestions)
		if err != nil {
			return false, fmt.Errorf("encode questions: %w", err)
		}
		kept = raw
	}
	if task.PersonReason == nil || !missedReaction(*task.PersonReason) {
		task.NoReactionSince = nil
	}
	// The setting is locked before any round, as a rename of an account does.
	approval := fx.OpenRequest != nil && fx.OpenRequest.PersonOnly
	var opinionRuns []byte
	if approval {
		var err error
		if opinionRuns, err = t.q.GetOpinionRunsForShare(ctx); err != nil {
			return false, fmt.Errorf("read the setting opinion_runs: %w", err)
		}
	}
	if err := t.endHoldWithItem(ctx, row, c); err != nil {
		return false, err
	}
	if err := t.q.SaveTask(ctx, sqlcgen.SaveTaskParams{
		ID: task.ID, State: task.State, StepKey: task.StepKey, StepStatus: task.StepStatus,
		StepEnteredAt: task.StepEntered, PullRequestUrl: task.PullRequestURL,
		AttentionReason: task.AttentionReason, AttentionDetail: task.AttentionDetail, AttentionAt: task.AttentionAt,
		AttentionAudience: string(task.AttentionAudience), PassedOnReason: task.PassedOnReason,
		PersonReason: (*string)(task.PersonReason), NoReactionSince: task.NoReactionSince, AttentionLevel: (*string)(task.AttentionLevel),
		RunnerID: task.RunnerID, Lease: task.Lease, DeferredState: task.DeferredState, DeferredStepStatus: task.DeferredStepStatus,
		CurrentRunID: task.CurrentRunID, KeptQuestions: kept, CancelReason: task.CancelReason,
		BacklogByOrchestrator: task.BacklogByOrchestrator,
	}); err != nil {
		return false, fmt.Errorf("save task: %w", err)
	}
	if err := t.RecordStay(ctx, task.ID); err != nil {
		return false, err
	}
	if err := t.saveCounters(ctx, task); err != nil {
		return false, err
	}

	if fx.CloseRequest != nil {
		closed, err := t.q.CloseRequest(ctx, sqlcgen.CloseRequestParams{
			ID: fx.CloseRequest.ID, Resolution: &fx.CloseRequest.Resolution, Outcome: fx.CloseRequest.Outcome,
			UserID: fx.CloseRequest.UserID, ByOrchestrator: fx.CloseRequest.ByOrchestrator,
		})
		switch {
		case db.IsNoRows(err):
			// The request was closed already: nothing to observe.
		case err != nil:
			return false, fmt.Errorf("close request: %w", err)
		case t.s.observer != nil && closed.ClosedAt != nil && closed.Resolution != nil:
			if err := t.observePersonWait(ctx, task.ID, *closed.Resolution, closed.CreatedAt, *closed.ClosedAt); err != nil {
				return false, err
			}
		}
		if err := t.s.endApprovalRound(ctx, t, task.ID); err != nil {
			return false, err
		}
	}
	if obs, ok := t.s.observer.(ReturnObserver); ok && fx.Returned != "" {
		reason := fx.Returned
		t.After(func(context.Context) { obs.TaskReturned(reason) })
	}
	if fx.WaiveDependencies {
		if err := t.q.WaiveDependencies(ctx, task.ID); err != nil {
			return false, fmt.Errorf("waive dependencies: %w", err)
		}
	}
	if fx.CancelCheck != nil {
		if err := t.q.CancelCheck(ctx, *fx.CancelCheck); err != nil {
			return false, fmt.Errorf("cancel check: %w", err)
		}
	}
	if fx.OpenRequest != nil {
		if err := t.openRequest(ctx, task, fx.OpenRequest, kept); err != nil {
			return false, err
		}
	}
	if fx.OpenCheck != nil {
		if err := t.q.InsertCheck(ctx, sqlcgen.InsertCheckParams{
			ID: fx.OpenCheck.ID, TaskID: task.ID, RunnerID: fx.OpenCheck.RunnerID, StepKey: fx.OpenCheck.StepKey,
			Action: fx.OpenCheck.Action, TimeoutSeconds: int32(fx.OpenCheck.TimeoutSeconds), //nolint:gosec // The schema limits the timeout to a week.
		}); err != nil {
			return false, fmt.Errorf("insert check: %w", err)
		}
		t.s.Wake()
	}
	if fx.EndSessions {
		if err := t.q.EndSessionsOfTask(ctx, &task.ID); err != nil {
			return false, fmt.Errorf("end sessions: %w", err)
		}
	}
	for _, c := range fx.Comments {
		var code *string
		if c.Code != "" {
			code = &c.Code
		}
		id, err := t.q.InsertComment(ctx, sqlcgen.InsertCommentParams{
			TaskID: task.ID, Kind: c.Kind, Code: code, UserID: c.UserID, StepKey: c.StepKey, StepName: c.StepName,
			Outcome: c.Outcome, RunID: c.RunID, Body: c.Body, ReturnReason: c.ReturnReason, ByOrchestrator: c.ByOrchestrator,
		})
		if err != nil {
			return false, fmt.Errorf("insert comment: %w", err)
		}
		pid, tid := task.ProjectID, task.ID
		t.Publish(events.Event{Kind: events.KindComment, ID: id.ID, TaskID: &tid, ProjectID: &pid})
	}
	keepers, err := t.saveKeptWorkspaces(ctx, task.ID, fx)
	if err != nil {
		return false, err
	}
	if err := t.hubEffects(ctx, task, fx, keepers); err != nil {
		return false, err
	}
	// After the comments: the models read the one of the step that just ended.
	if approval {
		return t.s.startApprovalRound(ctx, t, task.ID, opinionRuns)
	}
	return false, nil
}

// observePersonWait queues the observation of the time a closed request waited
// for a person. A request that only waited for the orchestrator has none.
// RecordStay wrote the stays in this transaction.
func (t *Tx) observePersonWait(ctx context.Context, taskID uuid.UUID, resolution string, opened, closed time.Time) error {
	wait, err := t.q.SumPersonStays(ctx, sqlcgen.SumPersonStaysParams{TaskID: taskID, OpenedAt: opened, ClosedAt: closed})
	if err != nil {
		return fmt.Errorf("sum the wait for a person: %w", err)
	}
	if wait.Stays == 0 {
		return nil
	}
	d := max(time.Duration(wait.Seconds*float64(time.Second)), 0)
	obs := t.s.observer
	t.After(func(context.Context) { obs.PersonWaitEnded(resolution, d) })
	return nil
}

func (t *Tx) saveCounters(ctx context.Context, task Task) error {
	keys := make([]string, 0, len(task.Visits)+len(task.Failures))
	seen := map[string]bool{}
	for k := range task.Visits {
		keys, seen[k] = append(keys, k), true
	}
	for k := range task.Failures {
		if !seen[k] {
			keys, seen[k] = append(keys, k), true
		}
	}
	for k := range task.Interruptions {
		if !seen[k] {
			keys, seen[k] = append(keys, k), true
		}
	}
	for k := range task.Approvals {
		if !seen[k] {
			keys, seen[k] = append(keys, k), true
		}
	}
	for k := range task.ConflictReturns {
		if !seen[k] {
			keys, seen[k] = append(keys, k), true
		}
	}
	for k := range task.Reviewed {
		if !seen[k] {
			keys, seen[k] = append(keys, k), true
		}
	}
	for _, k := range []string{task.ConflictRound, task.OpenReturn} {
		if k != "" && !seen[k] {
			keys, seen[k] = append(keys, k), true
		}
	}
	visits := make([]int32, len(keys))
	failures := make([]int32, len(keys))
	interruptions := make([]int32, len(keys))
	identities := make([]string, len(keys))
	outcomes := make([]string, len(keys))
	returns := make([]int32, len(keys))
	rounds := make([]bool, len(keys))
	outdated := make([]int32, len(keys))
	unchanged := make([]int32, len(keys))
	open := make([]bool, len(keys))
	commits := make([]string, len(keys))
	changes := make([]string, len(keys))
	for i, k := range keys {
		identities[i], outcomes[i] = task.Approvals[k].Identity, task.Approvals[k].Outcome
		visits[i], failures[i] = int32(task.Visits[k]), int32(task.Failures[k]) //nolint:gosec // The counts stay small.
		interruptions[i] = int32(task.Interruptions[k])                         //nolint:gosec // The counts stay small.
		n := task.ConflictReturns[k]
		returns[i], outdated[i], unchanged[i] = int32(n.Conflict), int32(n.Outdated), int32(n.Unchanged) //nolint:gosec // The counts stay small.
		rounds[i], open[i] = k == task.ConflictRound, k == task.OpenReturn
		commits[i], changes[i] = task.Reviewed[k].Commit, task.Reviewed[k].Change
	}
	if err := t.q.DeleteCountersExcept(ctx, sqlcgen.DeleteCountersExceptParams{TaskID: task.ID, StepKeys: keys}); err != nil {
		return fmt.Errorf("delete counters: %w", err)
	}
	if len(keys) == 0 {
		return nil
	}
	if err := t.q.UpsertCounters(ctx, sqlcgen.UpsertCountersParams{
		TaskID: task.ID, StepKeys: keys, Visits: visits, Failures: failures, Interruptions: interruptions,
		ApprovalIdentities: identities, ApprovalOutcomes: outcomes,
		ConflictReturns: returns, ConflictRounds: rounds,
		OutdatedReturns: outdated, UnchangedReturns: unchanged, ReturnOpens: open,
		ReviewedCommits: commits, ReviewedChanges: changes,
	}); err != nil {
		return fmt.Errorf("save counters: %w", err)
	}
	return nil
}

func (t *Tx) openRequest(ctx context.Context, task Task, r *RequestOpen, kept json.RawMessage) error {
	if err := t.q.InsertRequest(ctx, sqlcgen.InsertRequestParams{
		ID: r.ID, TaskID: task.ID, StepKey: r.StepKey, Kind: r.Kind, Instruction: r.Instruction, Outcomes: r.Outcomes,
	}); err != nil {
		return fmt.Errorf("insert request: %w", err)
	}
	if !r.WithQuestions {
		return nil
	}
	var questions []gen.Question
	if err := json.Unmarshal(kept, &questions); err != nil {
		return fmt.Errorf("read kept questions: %w", err)
	}
	p := sqlcgen.InsertRequestQuestionsParams{RequestID: r.ID}
	for i, q := range questions {
		p.QuestionIds = append(p.QuestionIds, q.Id)
		p.Positions = append(p.Positions, int32(i)) //nolint:gosec // At most 20 questions.
		p.Titles = append(p.Titles, q.Title)
		p.Bodies = append(p.Bodies, q.Body)
		rec := ""
		if q.Recommended != nil {
			rec = *q.Recommended
		}
		p.Recommended = append(p.Recommended, rec)
		kind := gen.Text
		if q.Kind != nil {
			kind = *q.Kind
		}
		options := []gen.QuestionOption{}
		if q.Options != nil {
			options = *q.Options
		}
		raw, err := json.Marshal(options)
		if err != nil {
			return fmt.Errorf("write options: %w", err)
		}
		recommended := []string{}
		if q.RecommendedOptions != nil {
			recommended = *q.RecommendedOptions
		}
		rawRecommended, err := json.Marshal(recommended)
		if err != nil {
			return fmt.Errorf("write recommended options: %w", err)
		}
		p.Kinds = append(p.Kinds, string(kind))
		p.Options = append(p.Options, raw)
		p.RecommendedOptions = append(p.RecommendedOptions, rawRecommended)
	}
	if err := t.q.InsertRequestQuestions(ctx, p); err != nil {
		return fmt.Errorf("insert request questions: %w", err)
	}
	return nil
}

// saveKeptWorkspaces forgets the kept workspaces a change ends. It returns the
// runners that kept one and now have to remove it.
func (t *Tx) saveKeptWorkspaces(ctx context.Context, taskID uuid.UUID, fx Effects) ([]uuid.UUID, error) {
	// A runner that is told to clean up keeps nothing.
	if fx.Cleanup != nil {
		if err := t.q.ForgetKeptWorkspace(ctx, sqlcgen.ForgetKeptWorkspaceParams{TaskID: taskID, RunnerID: *fx.Cleanup}); err != nil {
			return nil, fmt.Errorf("forget the kept workspace: %w", err)
		}
	}
	if !fx.CleanupKept {
		return nil, nil
	}
	runners, err := t.q.TakeKeptWorkspaces(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("take the kept workspaces: %w", err)
	}
	return runners, nil
}

// hubEffects queues the frames the effects need after the commit. kept are the
// runners that have to remove a workspace they kept.
func (t *Tx) hubEffects(ctx context.Context, task Task, fx Effects, kept []uuid.UUID) error {
	hub := t.s.hub
	if hub == nil {
		return nil
	}
	if fx.StopRun != nil {
		run, err := t.q.GetRunRunner(ctx, *fx.StopRun)
		if err == nil {
			t.After(func(ctx context.Context) {
				if err := hub.StopRun(ctx, run.RunnerID, run.RunID); err != nil {
					t.s.logger.WarnContext(ctx, "stop run", "run_id", run.RunID, "error", err)
				}
			})
		} else if !db.IsNoRows(err) {
			return fmt.Errorf("find the runner of the run: %w", err)
		}
	}
	if fx.CancelCheck != nil && task.RunnerID != nil {
		id, runner := *fx.CancelCheck, *task.RunnerID
		t.After(func(ctx context.Context) {
			if err := hub.CancelCheck(ctx, runner, id); err != nil {
				t.s.logger.WarnContext(ctx, "cancel check", "check_id", id, "error", err)
			}
		})
	}
	cleanups := kept
	if fx.Cleanup != nil {
		cleanups = append(cleanups, *fx.Cleanup)
	}
	for _, runner := range cleanups {
		id, number, branch := task.ID, task.Number, task.Branch
		t.After(func(ctx context.Context) {
			if err := hub.Cleanup(ctx, runner, id, number, branch); err != nil {
				t.s.logger.WarnContext(ctx, "ask for cleanup", "task_id", id, "error", err)
			}
		})
	}
	return nil
}

// inInbox reports whether a task shows in the inbox.
func inInbox(t Task) bool {
	return t.State == StateNeedsAttention ||
		(t.State == StateActive && t.StepStatus != nil && *t.StepStatus == StatusWaitingForPerson)
}

func (t *Tx) publishChange(ctx context.Context, title string, before Task, c Change, round bool) error {
	pid, tid := c.Task.ProjectID, c.Task.ID
	t.Publish(events.Event{Kind: events.KindTask, ID: tid, TaskID: &tid, ProjectID: &pid})
	done := before.State != StateDone && c.Task.State == StateDone
	// A finished task joins the section "Done" of the inbox.
	if inInbox(before) || inInbox(c.Task) || done {
		t.Publish(events.Event{Kind: events.KindInbox, ID: tid, TaskID: &tid, ProjectID: &pid})
	}
	if before.State != c.Task.State {
		if err := t.publishDependents(ctx, tid); err != nil {
			return err
		}
		if done || c.Task.State == StateCanceled {
			t.After(func(ctx context.Context) {
				if err := t.s.EndFinishedHolds(ctx); err != nil {
					t.s.logger.ErrorContext(ctx, "end the holds that waited for a task", "task_id", tid, "error", err)
				}
			})
		}
	}
	if err := t.notifyChange(ctx, title, c, done, round); err != nil {
		return err
	}
	if t.s.alerter != nil && before.State != StateNeedsAttention && c.Task.State == StateNeedsAttention {
		t.queueAttentionAlert(before, c.Task)
	}
	// A transition can free a slot or start a task: the scheduler looks again.
	t.After(func(context.Context) { t.s.Wake() })
	return nil
}

// notifyChange stores the notification of a change in the transaction: a new
// inbox item needs a person, and a task that is done says so. With a round that
// started for the approval, the message about the item waits for it.
func (t *Tx) notifyChange(ctx context.Context, title string, c Change, done, round bool) error {
	if t.s.notify == nil || (!c.Effects.Inbox && !done) {
		return nil
	}
	n := Notification{
		TaskID: c.Task.ID, ProjectID: c.Task.ProjectID, TaskNumber: c.Task.Number,
		Title: cutTitle(title), OccurredAt: t.s.now(),
	}
	if c.Effects.Inbox {
		n.Audience = c.Task.AttentionAudience
		n.Kind, n.Reason, n.Level = NotifyNeedsPerson, ReasonHumanStep, LevelImportant
		switch {
		case c.Task.State == StateNeedsAttention:
			n.Reason = ReasonNeedsAttention
		case round:
			until := n.OccurredAt.Add(opinionHold)
			n.HeldUntil = &until
		default:
			// A further message about an item whose first one still waits for
			// the round, for example after a new level, waits as long.
			until, err := t.q.GetHeldUntil(ctx, sqlcgen.GetHeldUntilParams{TaskID: c.Task.ID, At: n.OccurredAt})
			if err != nil && !db.IsNoRows(err) {
				return fmt.Errorf("look up the held notification: %w", err)
			}
			n.HeldUntil = until
		}
		if c.Task.AttentionLevel != nil && inInbox(c.Task) {
			n.Level = *c.Task.AttentionLevel
		}
		// The released push of an older urgent item is tried again without
		// another look, so it ends here.
		if err := t.q.SkipUrgentPushes(ctx, c.Task.ID); err != nil {
			return fmt.Errorf("skip the older urgent pushes: %w", err)
		}
		if err := t.s.notify.Notify(ctx, t.q, n); err != nil {
			return fmt.Errorf("store the notification: %w", err)
		}
	}
	if done {
		n.Kind, n.Reason, n.Level, n.HeldUntil = NotifyDone, "", "", nil
		if err := t.s.notify.Notify(ctx, t.q, n); err != nil {
			return fmt.Errorf("store the notification: %w", err)
		}
	}
	notifier := t.s.notify
	t.After(func(context.Context) { notifier.Wake() })
	return nil
}

// Notify stores a notification in the transaction and wakes the sender after
// the commit.
func (t *Tx) Notify(ctx context.Context, n Notification) error {
	notifier := t.s.notify
	if notifier == nil {
		return nil
	}
	n.Title, n.OccurredAt = cutTitle(n.Title), t.s.now()
	if err := notifier.Notify(ctx, t.q, n); err != nil {
		return fmt.Errorf("store the notification: %w", err)
	}
	t.After(func(context.Context) { notifier.Wake() })
	return nil
}

// maxTitle is the longest title a notification carries.
const maxTitle = 200

// cutTitle cuts the title of a task to what a notification holds.
func cutTitle(t string) string {
	r := []rune(t)
	if len(r) > maxTitle {
		return string(r[:maxTitle])
	}
	return t
}

// queueAttentionAlert queues the alert for a task that entered needs
// attention. It fires once for each transition, on the process that made it.
func (t *Tx) queueAttentionAlert(before, task Task) {
	reason := deref(task.AttentionReason)
	msg := fmt.Sprintf("Task #%d needs attention: %s", task.Number, reason)
	if d := deref(task.AttentionDetail); d != "" {
		msg += " (" + d + ")"
	}
	id, pid, runID := task.ID, task.ProjectID, task.CurrentRunID
	if runID == nil {
		// The decision clears the current run before it moves a task to needs
		// attention: the run that led there is the one the task had before.
		runID = before.CurrentRunID
	}
	a := Alert{
		Event: AlertTaskNeedsAttention, Status: AlertFiring, Severity: SeverityWarning, Message: msg,
		TaskID: &id, TaskNumber: task.Number, ProjectID: &pid, RunID: runID, Reason: reason, OccurredAt: t.s.now(),
	}
	alerter := t.s.alerter
	t.After(func(ctx context.Context) { alerter.Alert(ctx, a) })
}

// CreateTask inserts a task and publishes it. The scheduler starts a task in new.
func (s *Service) CreateTask(ctx context.Context, p sqlcgen.InsertTaskParams) (sqlcgen.Task, error) {
	var out sqlcgen.Task
	err := s.Do(ctx, func(tx *Tx) error {
		var err error
		out, err = tx.q.InsertTask(ctx, p)
		if err != nil {
			return fmt.Errorf("insert task: %w", err)
		}
		if err := tx.RecordStay(ctx, out.ID); err != nil {
			return err
		}
		pid, tid := out.ProjectID, out.ID
		tx.Publish(events.Event{Kind: events.KindTask, ID: tid, TaskID: &tid, ProjectID: &pid})
		tx.After(func(context.Context) { s.Wake() })
		return nil
	})
	return out, err
}

// SystemComment writes a note of the server on a task and announces it.
func (t *Tx) SystemComment(ctx context.Context, taskID, projectID uuid.UUID, code, body string) error {
	c, err := t.q.InsertComment(ctx, sqlcgen.InsertCommentParams{TaskID: taskID, Kind: "system", Code: &code, Body: body})
	if err != nil {
		return fmt.Errorf("insert comment: %w", err)
	}
	t.Publish(events.Event{Kind: events.KindComment, ID: c.ID, TaskID: &taskID, ProjectID: &projectID})
	return nil
}

// TaskCreated publishes a new task and wakes the scheduler after the commit.
func (t *Tx) TaskCreated(row sqlcgen.Task) {
	t.TaskChanged(row)
	t.After(func(context.Context) { t.s.Wake() })
}

// TaskChanged publishes a task after the commit.
func (t *Tx) TaskChanged(row sqlcgen.Task) {
	pid, tid := row.ProjectID, row.ID
	t.Publish(events.Event{Kind: events.KindTask, ID: tid, TaskID: &tid, ProjectID: &pid})
}
