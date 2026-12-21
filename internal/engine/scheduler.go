// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// Scheduler constants.
const (
	// DefaultTick is how often the scheduler looks at the tasks without a wake-up.
	DefaultTick = 5 * time.Second
	// RunnerGoneAfter is how long a runner may stay away before its runs are
	// lost and its tasks need attention.
	RunnerGoneAfter = 15 * time.Minute
	// DefaultLimitPause is how long an agent type pauses after a usage limit
	// when the agent names no reset time.
	DefaultLimitPause = time.Hour

	// MaxLimitPause caps a pause after a usage limit.
	MaxLimitPause = 7 * 24 * time.Hour
	// StartingTimeout is how long a run may stay in starting before it is lost.
	// The runner clones, checks its host and runs mise install in this time.
	StartingTimeout = 10 * time.Minute
	// CheckMargin is added to the timeout of a check before the server gives up on it.
	CheckMargin = 2 * time.Minute

	// tickLockKey is the advisory lock that lets one tick run at a time, over
	// every server process that shares the database.
	tickLockKey = 0x57494e44

	terminalCols = 200
	terminalRows = 50
	batch        = 500
)

// RunScheduler runs the scheduler until ctx ends: a tick every interval, and a
// tick after every Wake. It never lets one failed tick stop the loop.
func (s *Service) RunScheduler(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultTick
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
			s.logger.ErrorContext(ctx, "scheduler tick", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

// runnerState is what a tick knows about a runner.
type runnerState struct {
	id        uuid.UUID
	account   string
	enabled   bool
	connected bool
	lastSeen  *time.Time
	// refusedUntil is when the runner may get runs again after it refused one.
	refusedUntil *time.Time
	// types are the agent types the runner reported.
	types map[string]bool
	slots map[string]int
	busy  map[string]int
}

// tick holds what one pass of the scheduler reads once.
type tick struct {
	s       *Service
	now     time.Time
	runners map[uuid.UUID]*runnerState
	pauses  map[string]time.Time // account + "/" + agent type
	// overBudget holds the accounts that spent their daily or monthly budget.
	overBudget map[string]usagestore.Stop
	// limits are the default limits of a task from the settings.
	limits  usagestore.Limits
	steps   map[uuid.UUID][]gen.Step
	allowed map[uuid.UUID][]uuid.UUID
	types   map[string]string // agent profile name to agent type
}

// Tick makes one pass: it repairs tasks on removed steps, deals with runners
// that are gone and, unless the scheduler is paused, starts tasks, runs and
// checks and looks at the alarms.
func (s *Service) Tick(ctx context.Context) error {
	// One tick at a time: a second server process or an overlapping call skips.
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire a connection for the tick: %w", err)
	}
	defer conn.Release()
	var locked bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", int64(tickLockKey)).Scan(&locked); err != nil {
		return fmt.Errorf("lock the tick: %w", err)
	}
	if !locked {
		return nil
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", int64(tickLockKey))
	}()

	t := &tick{s: s, now: s.now(), steps: map[uuid.UUID][]gen.Step{}, allowed: map[uuid.UUID][]uuid.UUID{}, types: map[string]string{}}
	q := sqlcgen.New(s.pool)

	var errs []error
	if err := t.repairSteps(ctx, q); err != nil {
		errs = append(errs, err)
	}
	if err := t.load(ctx, q); err != nil {
		return errors.Join(append(errs, err)...)
	}
	if err := t.goneRunners(ctx, q); err != nil {
		errs = append(errs, err)
	}
	if err := t.deadlines(ctx, q); err != nil {
		errs = append(errs, err)
	}

	settings, err := q.GetSettings(ctx)
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("read settings: %w", err))...)
	}
	if settings.SchedulerPaused {
		return errors.Join(errs...)
	}
	t.limits = limitsOfSettings(settings)
	for _, step := range []func(context.Context, *sqlcgen.Queries) error{t.startNew, t.placeWaiting, t.openChecks, t.sendChecks, t.alarms} {
		if err := step(ctx, q); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// repairSteps moves active tasks on a step their workflow lacks to needs
// attention. A replaced workflow does it at once. This pass repeats it, so a
// crash between the replace and the move loses nothing.
func (t *tick) repairSteps(ctx context.Context, q *sqlcgen.Queries) error {
	ids, err := q.ListTasksOnMissingSteps(ctx, batch)
	if err != nil {
		return fmt.Errorf("list tasks on missing steps: %w", err)
	}
	return t.s.checkSteps(ctx, ids)
}

// load reads the runners, their slots and the pauses.
func (t *tick) load(ctx context.Context, q *sqlcgen.Queries) error {
	runners, err := q.ListRunnersForScheduling(ctx)
	if err != nil {
		return fmt.Errorf("list runners: %w", err)
	}
	slots, err := q.ListRunnerSlots(ctx)
	if err != nil {
		return fmt.Errorf("list slots: %w", err)
	}
	busy, err := q.CountLiveRunsByRunner(ctx)
	if err != nil {
		return fmt.Errorf("count live runs: %w", err)
	}
	pauses, err := q.ListActiveLimitPauses(ctx, t.now)
	if err != nil {
		return fmt.Errorf("list pauses: %w", err)
	}

	connected := map[uuid.UUID]ConnectedRunner{}
	if t.s.hub != nil {
		for _, c := range t.s.hub.Connected() {
			connected[c.ID] = c
		}
	}
	t.runners = map[uuid.UUID]*runnerState{}
	for _, r := range runners {
		rs := &runnerState{
			id: r.ID, account: r.Account, enabled: r.Enabled, lastSeen: r.LastSeenAt, refusedUntil: r.RefusedUntil,
			types: map[string]bool{}, slots: map[string]int{}, busy: map[string]int{},
		}
		if c, ok := connected[r.ID]; ok {
			rs.connected = true
			for _, ty := range c.AgentTypes {
				rs.types[ty] = true
			}
		}
		t.runners[r.ID] = rs
	}
	for _, sl := range slots {
		if rs := t.runners[sl.ID]; rs != nil {
			rs.slots[sl.AgentType] = int(sl.Slots)
		}
	}
	for _, b := range busy {
		if rs := t.runners[b.RunnerID]; rs != nil {
			rs.busy[b.AgentType] = int(b.Running)
		}
	}
	t.pauses = map[string]time.Time{}
	for _, p := range pauses {
		t.pauses[p.Account+"/"+p.AgentType] = p.PausedUntil
	}
	t.overBudget, err = usagestore.New(t.s.pool).OverBudget(ctx, t.now)
	if err != nil {
		return fmt.Errorf("check the budgets: %w", err)
	}
	return nil
}

// free reports whether the runner can take a run of the type now.
func (t *tick) free(r *runnerState, agentType string) bool {
	if r == nil || !r.connected || !r.enabled || !r.types[agentType] {
		return false
	}
	// A runner that refused a run gets none until the hold-off ends.
	if r.refusedUntil != nil && r.refusedUntil.After(t.now) {
		return false
	}
	if until, paused := t.pauses[r.account+"/"+agentType]; paused && until.After(t.now) {
		return false
	}
	// An account over its budget starts nothing until the day or the month ends.
	if _, stopped := t.overBudget[r.account]; stopped {
		return false
	}
	return r.slots[agentType]-r.busy[agentType] > 0
}

// stepsOf returns the steps of a workflow, cached for the tick.
func (t *tick) stepsOf(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) ([]gen.Step, error) {
	if steps, ok := t.steps[id]; ok {
		return steps, nil
	}
	wf, err := q.GetWorkflow(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load workflow: %w", err)
	}
	steps, err := workflow.Load(wf.Document)
	if err != nil {
		return nil, fmt.Errorf("load workflow %s: %w", id, err)
	}
	t.steps[id] = steps
	return steps, nil
}

// goneRunners deals with runners that stayed away for 15 minutes and with
// runners that are disabled.
func (t *tick) goneRunners(ctx context.Context, q *sqlcgen.Queries) error {
	// The absence counts from the later of the last sight and the start of this
	// process, so a long outage of the server loses no run on the first tick.
	gone := func(r *runnerState) bool {
		if r.connected || r.lastSeen == nil {
			return false
		}
		since := *r.lastSeen
		if t.s.startedAt.After(since) {
			since = t.s.startedAt
		}
		return t.now.Sub(since) >= RunnerGoneAfter
	}
	var errs []error

	live, err := q.ListLiveRuns(ctx)
	if err != nil {
		return fmt.Errorf("list live runs: %w", err)
	}
	for _, run := range live {
		if r := t.runners[run.RunnerID]; r != nil && gone(r) {
			if err := t.s.LoseRun(ctx, run.ID, "The runner was away for too long.", true); err != nil {
				errs = append(errs, err)
			}
		}
	}
	for _, r := range t.runners {
		if !r.enabled || gone(r) {
			ids, err := q.ListBoundTasksOfRunner(ctx, &r.id)
			if err != nil {
				errs = append(errs, fmt.Errorf("list bound tasks: %w", err))
				continue
			}
			for _, id := range ids {
				detail := "The runner of the task is disabled."
				if gone(r) {
					detail = "The runner of the task was away for too long."
				}
				if _, err := t.s.Apply(ctx, id, Command{Kind: CmdAttention, Reason: ReasonRunnerLost, Detail: detail}); err != nil && !isInvalidState(err) {
					errs = append(errs, fmt.Errorf("move task %s: %w", id, err))
				}
			}
		}
	}
	return errors.Join(errs...)
}

// deadlines ends what the runners did not answer in time: a run that stayed in
// starting counts as a failed run, and a check that passed its timeout with a
// margin ends as timed out.
func (t *tick) deadlines(ctx context.Context, q *sqlcgen.Queries) error {
	var errs []error
	runs, err := q.ListStaleStartingRuns(ctx, sqlcgen.ListStaleStartingRunsParams{TimeoutSeconds: int32(StartingTimeout / time.Second), PageSize: batch})
	if err != nil {
		return fmt.Errorf("list stale runs: %w", err)
	}
	for _, id := range runs {
		if err := t.s.LoseRun(ctx, id, "The runner did not start the run in time.", false); err != nil {
			errs = append(errs, err)
		}
	}
	checks, err := q.ListOverdueChecks(ctx, sqlcgen.ListOverdueChecksParams{MarginSeconds: int32(CheckMargin / time.Second), PageSize: batch})
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("list overdue checks: %w", err))...)
	}
	for _, id := range checks {
		if err := t.s.Reports().CheckFinished(ctx, id, "timeout", "The runner did not answer the check in time."); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func isInvalidState(err error) bool {
	var pe *problem.Error
	return errors.As(err, &pe) && pe.Code == gen.InvalidState
}

// LoseRun marks a live run as lost. When noRepeat is true the task needs
// attention with the reason runner_lost. Otherwise the loss counts as a failed
// run, which repeats once.
func (s *Service) LoseRun(ctx context.Context, runID uuid.UUID, detail string, noRepeat bool) error {
	return s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		run, err := q.GetRunForUpdate(ctx, runID)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock run: %w", err)
		}
		if run.State != "starting" && run.State != "running" {
			return nil
		}
		d := detail
		if err := tx.endRun(ctx, sqlcgen.EndRunParams{ID: runID, State: "lost", FailureDetail: &d}); err != nil {
			return err
		}
		tx.Publish(events.Event{Kind: events.KindRun, ID: runID, TaskID: &run.TaskID})
		row, snap, steps, err := tx.Snapshot(ctx, run.TaskID, true)
		if err != nil {
			return err
		}
		if snap.CurrentRunID == nil || *snap.CurrentRunID != runID {
			return nil
		}
		_, err = tx.TransitionFrom(ctx, row, snap, steps, Command{Kind: CmdRunFailed, RunID: &runID, Detail: detail, Lost: noRepeat})
		if isInvalidState(err) {
			return nil
		}
		return err
	})
}

// startNew starts the tasks in new.
func (t *tick) startNew(ctx context.Context, q *sqlcgen.Queries) error {
	ids, err := q.ListNewTaskIDs(ctx, batch)
	if err != nil {
		return fmt.Errorf("list new tasks: %w", err)
	}
	var errs []error
	for _, id := range ids {
		if _, err := t.s.Apply(ctx, id, Command{Kind: CmdStart}); err != nil && !isInvalidState(err) {
			errs = append(errs, fmt.Errorf("start task %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

// placeWaiting walks the waiting tasks in the order of the contract: priority,
// then tasks that already ran, then age. It starts runs and releases queues.
func (t *tick) placeWaiting(ctx context.Context, q *sqlcgen.Queries) error {
	var errs []error
	cursor := sqlcgen.ListWaitingTasksParams{
		AfterRank: -1, AfterNotRan: false, AfterCreated: time.Time{}, AfterID: uuid.Nil, PageSize: batch,
	}
	// Page on until the list ends or no runner has a free slot: tasks that
	// cannot be placed now must not hide the ones behind them.
	for range maxPages {
		rows, err := q.ListWaitingTasks(ctx, cursor)
		if err != nil {
			return errors.Join(append(errs, fmt.Errorf("list waiting tasks: %w", err))...)
		}
		for _, w := range rows {
			if err := t.place(ctx, q, w); err != nil {
				errs = append(errs, err)
			}
		}
		if len(rows) < batch || !t.anyFree() {
			break
		}
		last := rows[len(rows)-1]
		rank := int16(0)
		if last.PriorityRank != nil {
			rank = *last.PriorityRank
		}
		cursor.AfterRank, cursor.AfterNotRan, cursor.AfterCreated, cursor.AfterID = rank, last.NotRan, last.CreatedAt, last.ID
	}
	return errors.Join(errs...)
}

// maxPages bounds the pages of the waiting list one tick reads.
const maxPages = 20

// anyFree reports whether any runner has a free slot of any type now.
func (t *tick) anyFree() bool {
	for _, r := range t.runners {
		for ty := range r.slots {
			if t.free(r, ty) {
				return true
			}
		}
	}
	return false
}

func (t *tick) allowedRunners(ctx context.Context, q *sqlcgen.Queries, project uuid.UUID) ([]uuid.UUID, error) {
	if ids, ok := t.allowed[project]; ok {
		return ids, nil
	}
	rows, err := q.ListProjectRunners(ctx, []uuid.UUID{project})
	if err != nil {
		return nil, fmt.Errorf("list project runners: %w", err)
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.RunnerID)
	}
	t.allowed[project] = ids
	return ids, nil
}

// choose picks the runner for a task at an agent step: its bound runner, or
// the allowed runner with the most free slots. It returns nil when none is
// free now.
func (t *tick) choose(ctx context.Context, q *sqlcgen.Queries, w sqlcgen.ListWaitingTasksRow, agentType string) (*runnerState, error) {
	if w.RunnerID != nil {
		if r := t.runners[*w.RunnerID]; t.free(r, agentType) {
			return r, nil
		}
		return nil, nil
	}
	allowed, err := t.allowedRunners(ctx, q, w.ProjectID)
	if err != nil {
		return nil, err
	}
	var best *runnerState
	for _, r := range t.runners {
		if len(allowed) > 0 && !slices.Contains(allowed, r.id) {
			continue
		}
		if !t.free(r, agentType) {
			continue
		}
		if best == nil || r.slots[agentType]-r.busy[agentType] > best.slots[agentType]-best.busy[agentType] ||
			(r.slots[agentType]-r.busy[agentType] == best.slots[agentType]-best.busy[agentType] && r.id.String() < best.id.String()) {
			best = r
		}
	}
	return best, nil
}

// agentTypeOf returns the agent type of a profile, cached for the tick.
func (t *tick) agentTypeOf(ctx context.Context, q *sqlcgen.Queries, profile string) (string, bool, error) {
	if ty, ok := t.types[profile]; ok {
		return ty, true, nil
	}
	p, err := q.GetAgentProfileByName(ctx, profile)
	if db.IsNoRows(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("load agent profile: %w", err)
	}
	t.types[profile] = p.AgentType
	return p.AgentType, true, nil
}

func (t *tick) place(ctx context.Context, q *sqlcgen.Queries, w sqlcgen.ListWaitingTasksRow) error {
	if w.StepKey == nil {
		return nil
	}
	steps, err := t.stepsOf(ctx, q, w.WorkflowID)
	if err != nil {
		return err
	}
	idx := slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == *w.StepKey })
	if idx < 0 {
		return nil // repairSteps moves the task.
	}
	step := steps[idx]

	switch step.Type {
	case gen.StepTypeAgent:
		if step.Agent == nil {
			return nil
		}
		agentType, ok, err := t.agentTypeOf(ctx, q, step.Agent.AgentProfile)
		if err != nil {
			return err
		}
		if !ok {
			return t.s.profileMissing(ctx, w.ID, step.Agent.AgentProfile)
		}
		// A task that used a limit stops before its next run. This is a step
		// boundary: only a task that waits for a run is checked, a run in flight is never cut.
		if stopped, err := t.limitReached(ctx, w); err != nil || stopped {
			return err
		}
		r, err := t.choose(ctx, q, w, agentType)
		if err != nil || r == nil {
			return err
		}
		r.busy[agentType]++
		if err := t.s.startRun(ctx, w.ID, r.id, step); err != nil {
			r.busy[agentType]--
			return fmt.Errorf("start run of task %d: %w", w.Number, err)
		}
	case gen.StepTypeQueue:
		return t.release(ctx, q, w, steps, idx)
	case gen.StepTypeCheck, gen.StepTypeHuman:
		// The engine opens these steps, the scheduler binds nothing for them.
	}
	return nil
}

// release lets a task leave a queue step when a slot for the next agent step
// is free on its runner, or on any allowed runner while it is unbound.
func (t *tick) release(ctx context.Context, q *sqlcgen.Queries, w sqlcgen.ListWaitingTasksRow, steps []gen.Step, idx int) error {
	step := steps[idx]
	nextIdx, ok := EffectiveNext(steps, idx, step.Outcomes[0].To, w.CreatedBy)
	if !ok || nextIdx < 0 || steps[nextIdx].Type != gen.StepTypeAgent || steps[nextIdx].Agent == nil {
		// The entry of the queue step sends the task on at once in this case.
		_, err := t.s.Apply(ctx, w.ID, Command{Kind: CmdOutcome, Outcome: step.Outcomes[0].Key})
		if isInvalidState(err) {
			return nil
		}
		return err
	}
	agentType, ok, err := t.agentTypeOf(ctx, q, steps[nextIdx].Agent.AgentProfile)
	if err != nil {
		return err
	}
	if !ok {
		// The task would enter a step it cannot run: it needs attention now.
		return t.s.profileMissing(ctx, w.ID, steps[nextIdx].Agent.AgentProfile)
	}
	r, err := t.choose(ctx, q, w, agentType)
	if err != nil || r == nil {
		return err
	}
	// The slot is reserved for the task that leaves the queue.
	r.busy[agentType]++
	if _, err := t.s.Apply(ctx, w.ID, Command{Kind: CmdOutcome, Outcome: step.Outcomes[0].Key}); err != nil {
		r.busy[agentType]--
		if isInvalidState(err) {
			return nil
		}
		return fmt.Errorf("release task %d: %w", w.Number, err)
	}
	return nil
}

// sendChecks sends the pending checks the runner has not got yet.
func (t *tick) sendChecks(ctx context.Context, q *sqlcgen.Queries) error {
	if t.s.hub == nil {
		return nil
	}
	rows, err := q.ListPendingChecksToSend(ctx)
	if err != nil {
		return fmt.Errorf("list pending checks: %w", err)
	}
	var errs []error
	for _, c := range rows {
		if r := t.runners[c.RunnerID]; r == nil || !r.connected || !r.enabled {
			continue // A disabled runner takes no new check.
		}
		start := CheckStart{
			CheckID: c.ID, TaskID: c.TaskID, Action: c.Action, RepositoryURL: c.RepositoryUrl,
			PullRequestURL: deref(c.PullRequestUrl), TimeoutSeconds: int(c.TimeoutSeconds),
		}
		if err := t.s.hub.StartCheck(ctx, c.RunnerID, start); err != nil {
			if !errors.Is(err, ErrRunnerGone) {
				errs = append(errs, fmt.Errorf("send check %s: %w", c.ID, err))
			}
			continue
		}
		if err := q.MarkCheckSent(ctx, c.ID); err != nil {
			errs = append(errs, fmt.Errorf("mark check sent: %w", err))
		}
	}
	return errors.Join(errs...)
}

// profileMissing moves a task whose step names an agent profile that does not
// exist to needs attention, with the name as the detail.
func (s *Service) profileMissing(ctx context.Context, taskID uuid.UUID, profile string) error {
	_, err := s.Apply(ctx, taskID, Command{
		Kind: CmdAttention, Reason: ReasonStepMissing, Detail: fmt.Sprintf("The agent profile %q does not exist.", profile),
	})
	if err != nil && !isInvalidState(err) {
		return fmt.Errorf("move task %s: %w", taskID, err)
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// openChecks binds a runner to the tasks that wait on a check step without a
// check, after a rebind without a named runner, and opens their check. A check
// takes no slot, so any connected, enabled and allowed runner will do.
func (t *tick) openChecks(ctx context.Context, q *sqlcgen.Queries) error {
	rows, err := q.ListCheckingTasksWithoutCheck(ctx, batch)
	if err != nil {
		return fmt.Errorf("list tasks without a check: %w", err)
	}
	var errs []error
	for _, w := range rows {
		allowed, err := t.allowedRunners(ctx, q, w.ProjectID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var pick *runnerState
		for _, r := range t.runners {
			if !r.connected || !r.enabled || (len(allowed) > 0 && !slices.Contains(allowed, r.id)) {
				continue
			}
			if w.RunnerID != nil && *w.RunnerID != r.id {
				continue
			}
			if pick == nil || r.id.String() < pick.id.String() {
				pick = r
			}
		}
		if pick == nil {
			continue
		}
		if _, err := t.s.Apply(ctx, w.ID, Command{Kind: CmdOpenCheck, RunnerID: &pick.id}); err != nil && !isInvalidState(err) {
			errs = append(errs, fmt.Errorf("open check of task %s: %w", w.ID, err))
		}
	}
	return errors.Join(errs...)
}
