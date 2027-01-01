// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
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
	id uuid.UUID
	// priority is the runner priority: the higher one gets a run first.
	priority int32
	// capacities are the accounts of the runner, each with its slots.
	capacities []*capacityState
	publishing bool
	// further tells that the runner can use accounts with a login of their own.
	further bool
	// reportsRepositories and repositories are the list of a connected runner.
	reportsRepositories bool
	repositories        []string
	readAccess          bool
	// takesWork is false while the runner is paused or outside its hours.
	takesWork bool
	connected bool
	lastSeen  *time.Time
	// resumedAt is when the runner last started to take work again.
	resumedAt *time.Time
	// refusedUntil is when the runner may get runs again after it refused one.
	refusedUntil *time.Time
	// refusedProjects are the projects the runner gets no run of for now.
	refusedProjects map[uuid.UUID]bool
	// notReady says that the host of the runner cannot prepare runs.
	notReady bool
	// checksCleanup says that the runner can check a workspace before it removes it.
	checksCleanup bool
	// types are the agent types the runner reported.
	types map[string]bool
}

// capacityState is what a tick knows about one account of a runner.
type capacityState struct {
	agentType string
	account   string
	// login is the login directory of the account, empty for the default login.
	login string
	slots int
	busy  int
	// signIn is what the runner reported about this login.
	signIn signInReport
}

// signInReport is the sign-in state of one capacity.
type signInReport struct{ state, kind string }

// tick holds what one pass of the scheduler reads once.
type tick struct {
	s       *Service
	now     time.Time
	runners map[uuid.UUID]*runnerState
	pauses  map[string]time.Time // account + "/" + agent type
	// overBudget holds the accounts that spent their daily or monthly budget.
	overBudget map[string]usagestore.Stop
	// limits are the default limits of a task from the settings.
	limits usagestore.Limits
	// hasBudget holds the accounts that have a daily or a monthly budget.
	hasBudget map[string]bool
	// accounts holds the provider accounts by name.
	accounts map[string]AccountInfo
	// independentFamily is the setting of the same name.
	independentFamily bool
	// held are the tasks a dependency holds in this pass.
	held map[uuid.UUID]bool
	// private caches whether a project is private.
	private map[uuid.UUID]bool
	// writers caches the writer families of a task per step key.
	writers map[uuid.UUID][]stepFamily
	steps   map[uuid.UUID][]gen.Step
	allowed map[uuid.UUID][]uuid.UUID
	// defaultRun is the default of the installation, nil when there is none.
	defaultRun *gen.RunChoice
	// settings are the settings as the tick read them. A start compares them again.
	settings sqlcgen.Setting
	// waits is why each waiting task the tick looked at got no run.
	waits map[uuid.UUID]wait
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

	t := &tick{
		s: s, now: s.now(), steps: map[uuid.UUID][]gen.Step{}, allowed: map[uuid.UUID][]uuid.UUID{},
		private: map[uuid.UUID]bool{}, writers: map[uuid.UUID][]stepFamily{}, waits: map[uuid.UUID]wait{},
	}
	q := sqlcgen.New(s.pool)

	var errs []error
	// First, also while the scheduler is paused: everything below asks whether a runner takes work.
	if err := t.hours(ctx, q); err != nil {
		errs = append(errs, err)
	}
	if err := t.repairRunners(ctx, q); err != nil {
		errs = append(errs, err)
	}
	if err := t.repairSteps(ctx, q); err != nil {
		errs = append(errs, err)
	}
	// Before the pause returns: holds end and items are handed over while the
	// scheduler is paused too.
	// checkDisconnected comes before CheckReaction, so a runner that is back or
	// paused is not handed over.
	for _, step := range []func(context.Context) error{s.checkDisconnected, s.EndFinishedHolds, s.Reassign, s.CheckReaction, s.watchOrchestrator} {
		if err := step(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if err := t.load(ctx, q); err != nil {
		return errors.Join(append(errs, err)...)
	}
	if err := t.goneRunners(ctx, q); err != nil {
		errs = append(errs, err)
	}
	if err := t.returnedRunners(ctx, q); err != nil {
		errs = append(errs, err)
	}
	if err := t.deadlines(ctx, q); err != nil {
		errs = append(errs, err)
	}
	// The history never stops the placing of runs: a failure to write it is logged.
	if err := q.RecordSlotChanges(ctx); err != nil {
		s.logger.ErrorContext(ctx, "record the slots", "error", err)
	}

	settings, err := q.GetSettings(ctx)
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("read settings: %w", err))...)
	}
	if settings.SchedulerPaused {
		if err := q.TouchPendingOpinionJobs(ctx, s.now()); err != nil {
			errs = append(errs, fmt.Errorf("hold the waiting of the opinions: %w", err))
		}
		if err := q.TouchWaitingUsageReview(ctx, s.now()); err != nil {
			errs = append(errs, fmt.Errorf("hold the waiting of the usage review: %w", err))
		}
		if err := s.recordPause(ctx); err != nil {
			s.logger.ErrorContext(ctx, "record the pause", "error", err)
		}
		return errors.Join(errs...)
	}
	t.settings = settings
	t.limits = usagestore.Defaults(settings)
	t.independentFamily = settings.IndependentFamily
	if t.defaultRun, err = workflow.ChoiceFromJSON(settings.DefaultRun); err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, step := range []func(context.Context, *sqlcgen.Queries) error{t.startNew, t.holds, t.placeWaiting, t.placeOrchestrator, t.placeOpinions, t.scheduleUsageReview, t.placeUsageReview, t.wakeFreeSlots, t.cancelHeldMerges, t.openChecks, t.sendChecks, t.alarms} {
		if err := step(ctx, q); err != nil {
			errs = append(errs, err)
		}
	}
	if err := s.recordWaits(ctx, t.waits); err != nil {
		s.logger.ErrorContext(ctx, "record the waits", "error", err)
	}
	// After the waits: a task the tick reached has its new reason by now.
	if err := s.endPause(ctx); err != nil {
		s.logger.ErrorContext(ctx, "end the pause", "error", err)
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
			id: r.ID, priority: r.Priority, readAccess: r.ReadAccess, takesWork: r.TakesWork, lastSeen: r.LastSeenAt, resumedAt: r.ResumedAt,
			refusedUntil: r.RefusedUntil, notReady: r.NotReadySince != nil,
			types: map[string]bool{},
		}
		if c, ok := connected[r.ID]; ok {
			rs.connected = true
			rs.further = c.Accounts
			rs.checksCleanup = c.ChecksCleanup
			rs.reportsRepositories, rs.repositories = c.ReportsRepositories, c.Repositories
			for _, ty := range c.AgentTypes {
				rs.types[ty] = true
			}
		}
		t.runners[r.ID] = rs
	}
	refusals, err := q.ListRunnerProjectRefusals(ctx, t.now)
	if err != nil {
		return fmt.Errorf("list refused projects: %w", err)
	}
	for _, f := range refusals {
		if rs := t.runners[f.RunnerID]; rs != nil {
			if rs.refusedProjects == nil {
				rs.refusedProjects = map[uuid.UUID]bool{}
			}
			rs.refusedProjects[f.ProjectID] = true
		}
	}
	for _, sl := range slots {
		if rs := t.runners[sl.ID]; rs != nil {
			c := &capacityState{agentType: sl.AgentType, account: deref(sl.Account), login: sl.Login, slots: int(sl.Slots), signIn: signInReport{state: sl.SignInState}}
			if sl.SignInKind != nil {
				c.signIn.kind = *sl.SignInKind
			}
			rs.capacities = append(rs.capacities, c)
		}
	}
	for _, b := range busy {
		if rs := t.runners[b.RunnerID]; rs != nil {
			if b.AgentType == wire.Publication {
				rs.publishing = true
				continue
			}
			if c := rs.capacity(b.AgentType, b.Account); c != nil {
				c.busy = int(b.Running)
			}
		}
	}
	t.pauses = map[string]time.Time{}
	for _, p := range pauses {
		t.pauses[p.Account+"/"+p.AgentType] = p.PausedUntil
	}
	budgets, err := usagestore.New(t.s.pool).Budgets(ctx, t.now)
	if err != nil {
		return fmt.Errorf("check the budgets: %w", err)
	}
	t.overBudget, t.hasBudget = map[string]usagestore.Stop{}, map[string]bool{}
	for _, b := range budgets {
		t.hasBudget[b.Account] = b.MonthlyMicros != nil || b.DailyMicros != nil
		if stop, stopped := b.Stop(t.now); stopped {
			t.overBudget[b.Account] = stop
		}
	}
	accounts, err := q.ListProviderAccounts(ctx)
	if err != nil {
		return fmt.Errorf("list provider accounts: %w", err)
	}
	limits, err := q.ListProviderLimits(ctx)
	if err != nil {
		return fmt.Errorf("list provider limits: %w", err)
	}
	t.accounts = make(map[string]AccountInfo, len(accounts))
	for _, a := range accounts {
		t.accounts[a.Name] = accountInfo(a)
	}
	for _, l := range limits {
		info, ok := t.accounts[l.Account]
		if !ok {
			continue
		}
		reading := LimitReading{Window: l.Window, ResetsAt: l.ResetsAt, ObservedAt: l.ObservedAt}
		if l.LeftPercent != nil {
			v := int(*l.LeftPercent)
			reading.LeftPercent = &v
		}
		info.Limits = append(info.Limits, reading)
		t.accounts[l.Account] = info
	}
	return nil
}

func accountInfo(a sqlcgen.ListProviderAccountsRow) AccountInfo {
	return AccountInfo{
		Name: a.Name, Family: a.Family, Billing: a.Billing, ReservePercent: int(a.ReservePercent),
		PublicProjects: a.PublicProjects,
	}
}

// capacity returns the account of an agent type on the runner, or nil.
func (r *runnerState) capacity(agentType, account string) *capacityState {
	for _, c := range r.capacities {
		if c.agentType == agentType && c.account == account {
			return c
		}
	}
	return nil
}

// reaches reports whether the runner can run anything on the account now, whether or not a
// slot is free. An account with a login of its own needs a runner that can use one.
func (t *tick) reaches(r *runnerState, c *capacityState) bool {
	if r == nil || !r.connected || !r.takesWork || r.notReady || !r.types[c.agentType] || (c.login != "" && !r.further) {
		return false
	}
	// A runner that refused a run gets none until the hold-off ends.
	return r.refusedUntil == nil || !r.refusedUntil.After(t.now)
}

// Publication uses one host slot without taking a provider login. Leave the
// remaining slots available to any eligible account.
func (r *runnerState) spareSlots() int {
	n := 0
	for _, c := range r.capacities {
		n += max(0, c.slots-c.busy)
	}
	if r.publishing {
		n--
	}
	return n
}

// free reports whether the account on the runner has a free slot now. Whether it
// may take the run is a question of eligibility.
func (t *tick) free(r *runnerState, c *capacityState) bool {
	return t.reaches(r, c) && c.slots-c.busy > 0 && (!r.publishing || r.spareSlots() > 0)
}

// stepsOf returns the steps of a revision, cached for the tick.
func (t *tick) stepsOf(ctx context.Context, q *sqlcgen.Queries, revision uuid.UUID) ([]gen.Step, error) {
	if steps, ok := t.steps[revision]; ok {
		return steps, nil
	}
	version, err := workflow.ByRevision(ctx, q, revision)
	if err != nil {
		return nil, err
	}
	t.steps[revision] = version.Steps
	return version.Steps, nil
}

// awayTooLong reports whether a runner that was last seen then is gone. The
// absence counts from the later of the last sight and the start of this process,
// so a long outage of the server loses no run on the first tick.
func (s *Service) awayTooLong(lastSeen *time.Time, now time.Time) bool {
	if lastSeen == nil {
		return false
	}
	since := *lastSeen
	if s.startedAt.After(since) {
		since = s.startedAt
	}
	return now.Sub(since) >= RunnerGoneAfter
}

// goneRunners deals with runners that stayed away for 15 minutes and with
// runners that take no work: paused (disabled) or outside their hours. Such a
// runner, connected or not, gives away what can be handed over safely and keeps
// every other task until it takes work again. The live runs of a runner that
// stays away are lost, whether it takes work or not.
func (t *tick) goneRunners(ctx context.Context, q *sqlcgen.Queries) error {
	gone := func(r *runnerState) bool { return !r.connected && t.s.awayTooLong(r.lastSeen, t.now) }
	// Tasks count from when the runner last started to take work: a machine that was off outside
	// its hours, or paused, gets the whole time to start. A live run does not wait for that.
	goneForTasks := func(r *runnerState) bool {
		since := r.lastSeen
		if since != nil && r.resumedAt != nil && r.resumedAt.After(*since) {
			since = r.resumedAt
		}
		return !r.connected && t.s.awayTooLong(since, t.now)
	}
	var errs []error

	live, err := q.ListLiveRuns(ctx)
	if err != nil {
		return fmt.Errorf("list live runs: %w", err)
	}
	for _, run := range live {
		if r := t.runners[run.RunnerID]; r != nil && gone(r) {
			if err := t.s.LoseRun(ctx, run.ID, "The runner was away for too long.", LossRunnerAway); err != nil {
				errs = append(errs, err)
			}
		}
	}
	for _, r := range t.runners {
		if !r.takesWork || goneForTasks(r) {
			ids, err := q.ListBoundTasksOfRunner(ctx, &r.id)
			if err != nil {
				errs = append(errs, fmt.Errorf("list bound tasks: %w", err))
				continue
			}
			handle := t.releaseOrLose
			if !r.takesWork {
				handle = t.releasePaused
			}
			for _, bt := range ids {
				if err := handle(ctx, q, r, bt); err != nil {
					errs = append(errs, err)
				}
			}
		}
	}
	return errors.Join(errs...)
}

// returnedRunners puts the tasks that wait for a lost runner back on their step
// once that runner is connected, takes work and is ready. It looks at the stored tasks, so it
// also finds them after a crash of the server.
func (t *tick) returnedRunners(ctx context.Context, q *sqlcgen.Queries) error {
	var back []uuid.UUID
	for id, r := range t.runners {
		if r.connected && r.takesWork && !r.notReady {
			back = append(back, id)
		}
	}
	if len(back) == 0 {
		return nil
	}
	rows, err := q.ListRunnerLostTasks(ctx, sqlcgen.ListRunnerLostTasksParams{RunnerIds: back, PageSize: batch})
	if err != nil {
		return fmt.Errorf("list tasks of returned runners: %w", err)
	}
	var errs []error
	for _, row := range rows {
		if err := t.s.returnRunner(ctx, row.ID, *row.RunnerID); err != nil && !isInvalidState(err) {
			errs = append(errs, fmt.Errorf("continue task %s: %w", row.ID, err))
		}
	}
	return errors.Join(errs...)
}

// returnRunner tells a task that its runner is back. Holding the runner keeps a
// delete away while a check of it opens.
func (s *Service) returnRunner(ctx context.Context, taskID, runnerID uuid.UUID) error {
	err := s.Do(ctx, func(tx *Tx) error {
		if err := holdRunner(ctx, tx.q, runnerID); err != nil {
			return err
		}
		_, err := tx.Transition(ctx, taskID, Command{Kind: CmdRunnerReturned, RunnerID: &runnerID})
		return err
	})
	if errors.Is(err, errSkip) {
		return nil
	}
	return err
}

// releasable reports whether a bound task may leave its runner with nothing
// lost: it waits and its newest run succeeded (the runner pushes before it
// reports a valid result) or it has no run. Like every move of a bound task, a
// release never widens the read access of its agents: only a runner with read
// access on can hand a task over.
func releasable(ctx context.Context, q *sqlcgen.Queries, r *runnerState, bt sqlcgen.ListBoundTasksOfRunnerRow) (bool, error) {
	if !r.readAccess || bt.StepStatus == nil || *bt.StepStatus != StatusWaiting {
		return false, nil
	}
	state, err := q.LastRunStateOfTask(ctx, &bt.ID)
	if db.IsNoRows(err) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("last run of task %s: %w", bt.ID, err)
	}
	return state == "succeeded", nil
}

// releaseRunner frees a bound task of its runner.
func (t *tick) releaseRunner(ctx context.Context, id uuid.UUID) error {
	if _, err := t.s.Apply(ctx, id, Command{Kind: CmdReleaseRunner, ReadAccess: true}); err != nil && !isInvalidState(err) {
		return fmt.Errorf("release task %s: %w", id, err)
	}
	return nil
}

// releasePaused frees a task of a runner that takes no work when nothing can be
// lost. Every other task stays as it is and goes on once the runner takes work.
func (t *tick) releasePaused(ctx context.Context, q *sqlcgen.Queries, r *runnerState, bt sqlcgen.ListBoundTasksOfRunnerRow) error {
	ok, err := releasable(ctx, q, r, bt)
	if err != nil || !ok {
		return err
	}
	return t.releaseRunner(ctx, bt.ID)
}

// releaseOrLose frees a task of a runner that stayed away when nothing can be
// lost: its branch is pushed, or no step that may push finished yet. Every other
// task needs attention.
func (t *tick) releaseOrLose(ctx context.Context, _ *sqlcgen.Queries, r *runnerState, bt sqlcgen.ListBoundTasksOfRunnerRow) error {
	c := Command{Kind: CmdReleaseRunner, ReadAccess: r.readAccess, Detail: "The runner of the task was away for too long."}
	if _, err := t.s.Apply(ctx, bt.ID, c); err != nil && !isInvalidState(err) {
		return fmt.Errorf("move task %s: %w", bt.ID, err)
	}
	return nil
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
		if err := t.s.LoseRun(ctx, id, "The runner did not start the run in time.", LossNotStarted); err != nil {
			errs = append(errs, err)
		}
	}
	checks, err := q.ListOverdueChecks(ctx, sqlcgen.ListOverdueChecksParams{MarginSeconds: int32(CheckMargin / time.Second), PageSize: batch})
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("list overdue checks: %w", err))...)
	}
	for _, id := range checks {
		if err := t.s.Reports().checkFinished(ctx, id, nil, "timeout", "The runner did not answer the check in time.", false, nil); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func isInvalidState(err error) bool {
	var pe *problem.Error
	return errors.As(err, &pe) && pe.Code == gen.InvalidState
}

// Loss says why a live run is lost.
type Loss int

// The kinds of a lost run.
const (
	// LossNotReported is a run the runner did not list when it connected.
	LossNotReported Loss = iota
	// LossRunnerAway is a run of a runner that stayed away too long.
	LossRunnerAway
	// LossNotStarted is a run that stayed in starting too long.
	LossNotStarted
)

// LoseRun marks a live run as lost. For a task, a run the runner does not list
// is an interruption and repeats. A task of a run of a runner that stayed away
// moves to another runner when nothing can be lost, and else waits for it with
// the reason runner_lost. A run that never started counts as a failed run. A
// turn of the orchestrator, a run of an opinion round and a run of a usage
// review fail when the runner stayed away. A run the runner does not list is an
// interruption for them too, and a run that never started repeats once.
func (s *Service) LoseRun(ctx context.Context, runID uuid.UUID, detail string, loss Loss) error {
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
		// The tick chose the run before the lock: the run may have started and the
		// runner may be back.
		switch loss {
		case LossNotStarted:
			if run.State != "starting" {
				return nil
			}
		case LossRunnerAway:
			seen, err := q.ShareRunnerLastSeen(ctx, run.RunnerID)
			if err != nil {
				return fmt.Errorf("hold runner: %w", err)
			}
			if !s.awayTooLong(seen, s.now()) {
				return nil
			}
		case LossNotReported:
		}
		if run.OrchestratorTurnID != nil {
			return s.loseOrchestratorRun(ctx, tx, run, detail, loss)
		}
		if run.MessageID != nil || run.InitiativeID != nil {
			return tx.endOldRun(ctx, run, "lost", detail)
		}
		if run.OpinionJobID != nil {
			return s.loseOpinionRun(ctx, tx, run, detail, loss)
		}
		if run.UsageReviewID != nil {
			return s.loseUsageReviewRun(ctx, tx, run, detail, loss)
		}
		if run.TaskID == nil {
			return nil
		}
		taskID := *run.TaskID
		d := detail
		if err := tx.endRun(ctx, sqlcgen.EndRunParams{ID: runID, State: "lost", FailureDetail: &d}); err != nil {
			return err
		}
		tx.Publish(events.Event{Kind: events.KindRun, ID: runID, TaskID: &taskID})
		row, snap, steps, err := tx.Snapshot(ctx, taskID, true)
		if err != nil {
			return err
		}
		if snap.CurrentRunID == nil || *snap.CurrentRunID != runID {
			return nil
		}
		cmd := Command{Kind: CmdRunFailed, RunID: &runID, Detail: detail, Lost: loss == LossRunnerAway, Interrupted: loss == LossNotReported}
		if cmd.Lost {
			if cmd.ReadAccess, err = q.GetRunnerReadAccess(ctx, run.RunnerID); err != nil {
				return fmt.Errorf("load read access of the runner: %w", err)
			}
		}
		_, err = tx.TransitionFrom(ctx, row, snap, steps, cmd)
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

// placeWaiting walks the waiting tasks in the order of the contract: the place
// from the priority group of the project and the priority of the task, then
// tasks that already ran, then age. It starts runs and releases queues.
func (t *tick) placeWaiting(ctx context.Context, q *sqlcgen.Queries) error {
	var errs []error
	cursor := sqlcgen.ListWaitingTasksParams{
		AfterPlace: -2, AfterNotRan: false, AfterCreated: time.Time{}, AfterID: uuid.Nil, PageSize: batch,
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
		cursor.AfterPlace, cursor.AfterNotRan, cursor.AfterCreated, cursor.AfterID = last.Place, last.NotRan, last.CreatedAt, last.ID
	}
	return errors.Join(errs...)
}

// maxPages bounds the pages of the waiting list one tick reads.
const maxPages = 20

// allRows reads a list page by page until it ends, so rows that wait never hide the
// ones behind them. next moves the cursor behind the last row of a page.
func allRows[R any](read func() ([]R, error), next func(last R)) ([]R, error) {
	var all []R
	for {
		page, err := read()
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < batch {
			return all, nil
		}
		next(page[len(page)-1])
	}
}

// anyFree reports whether any runner has a free slot of any type now.
func (t *tick) anyFree() bool {
	for _, r := range t.runners {
		for _, c := range r.capacities {
			if t.free(r, c) {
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

// stepFamily is the family of a run and the key of the step it ran in.
type stepFamily struct{ stepKey, family string }

// choiceRef is one choice of a step: the agent type that runs it, the account
// it names (empty for any account of the type), the model and the thinking
// level (both empty for the default of the program).
type choiceRef struct {
	agentType, account, model, thinking string
	// rank is the place of the choice in the order of preference. The refs of
	// one step that have the same rank compete by quota alone.
	rank int
}

// option is a place where a run could start: a runner, the choice and the
// account behind its capacity.
type option struct {
	r *runnerState
	c *capacityState
	// resumes is true for the account of the living session of the step.
	resumes   bool
	model     string
	thinking  string
	rank      int
	agentType string
	account   string
	// quota is the quota left in percent, or -1 when unknown.
	quota int
	// from is the bound runner a task leaves with this option, nil when it moves from none.
	from *uuid.UUID
	// removes says that the runner the task leaves checks its workspace and removes it.
	removes bool
}

// placement is what the choice for one task at one step needs.
type placement struct {
	// project is nil for work without one, such as a turn of the orchestrator.
	project     uuid.UUID
	refs        []choiceRef
	private     bool
	independent bool
	writers     []string
	// session is the living session of the task at the step, nil when there is none.
	session *liveSession
}

// liveSession is what the choice needs of a session that can go on.
type liveSession struct {
	runnerID                                   uuid.UUID
	agentType, account, login, model, thinking string
}

// continues reports whether a run of the choice on this account of the runner goes on with the
// session.
func (s *liveSession) continues(r *runnerState, c *capacityState, ref choiceRef) bool {
	return s != nil && s.runnerID == r.id && s.agentType == c.agentType && s.account == c.account && s.login == c.login &&
		s.model == ref.model && s.thinking == ref.thinking
}

// anyProvider are the agent types a step without a choice may run on.
var anyProvider = []string{"claude", "codex", "antigravity", "opencode"}

// refsOf resolves the choices of a step in order of preference: the run of the
// step or the default of the installation, then the fallbacks. Without both,
// every provider, any account, the default model of the program, and then the
// fallbacks. A choice that
// names an account that does not exist is left out. It returns the name of the
// first such account when none is left.
func (t *tick) refsOf(step gen.Step) (refs []choiceRef, missing string) {
	var choices []gen.RunChoice
	hasFirst := true
	switch {
	case step.Agent != nil && step.Agent.Run != nil:
		choices = append(choices, *step.Agent.Run)
	case t.defaultRun != nil:
		choices = append(choices, *t.defaultRun)
	default:
		hasFirst = false
	}
	var fallbacks []gen.RunChoice
	if step.Agent != nil && step.Agent.Fallbacks != nil {
		fallbacks = *step.Agent.Fallbacks
	}
	if hasFirst || len(fallbacks) == 0 {
		return t.refsOfChoices(append(choices, fallbacks...))
	}
	// No run and no default: any signed-in provider comes first, then the
	// fallbacks in their order.
	refs, _ = t.refsOfChoices(nil)
	rest, missing := t.refsOfChoices(fallbacks)
	for _, r := range rest {
		r.rank++
		refs = append(refs, r)
	}
	return refs, missing
}

// refsOfChoices turns choices into refs. An empty list is every provider.
func (t *tick) refsOfChoices(choices []gen.RunChoice) (refs []choiceRef, missing string) {
	if len(choices) == 0 {
		for _, ty := range anyProvider {
			refs = append(refs, choiceRef{agentType: ty})
		}
		return refs, ""
	}
	for rank, c := range choices {
		ref := choiceRef{agentType: string(c.Provider), rank: rank}
		if c.Account != nil {
			if _, ok := t.accounts[*c.Account]; !ok {
				if missing == "" {
					missing = *c.Account
				}
				continue
			}
			ref.account = *c.Account
		}
		if c.Model != nil {
			ref.model = *c.Model
		}
		if c.Thinking != nil {
			ref.thinking = string(*c.Thinking)
		}
		refs = append(refs, ref)
	}
	return refs, missing
}

// newPlacement collects what the eligibility of an account depends on besides
// the account itself. It answers nil, after it moved the task to needs
// attention, when the step names no account that exists.
func (t *tick) newPlacement(ctx context.Context, q *sqlcgen.Queries, w sqlcgen.ListWaitingTasksRow, step gen.Step, steps []gen.Step) (*placement, error) {
	refs, missing := t.refsOf(step)
	if len(refs) == 0 {
		return nil, t.s.accountMissing(ctx, w.ID, missing)
	}
	var err error
	private, ok := t.private[w.ProjectID]
	if !ok {
		if private, err = q.GetProjectPrivate(ctx, w.ProjectID); err != nil {
			return nil, fmt.Errorf("read the project: %w", err)
		}
		t.private[w.ProjectID] = private
	}
	p := &placement{project: w.ProjectID, refs: refs, private: private}
	p.independent = step.Agent != nil && step.Agent.Independent != nil && *step.Agent.Independent
	if p.independent && t.independentFamily {
		if p.writers, err = t.writerFamilies(ctx, q, w.ID, steps); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// writerFamilies returns the families of the runs of the task in steps that
// are not independent. A step the workflow lacks counts as not independent.
func (t *tick) writerFamilies(ctx context.Context, q *sqlcgen.Queries, taskID uuid.UUID, steps []gen.Step) ([]string, error) {
	rows, ok := t.writers[taskID]
	if !ok {
		list, err := q.ListWriterFamilies(ctx, &taskID)
		if err != nil {
			return nil, fmt.Errorf("list writer families: %w", err)
		}
		for _, r := range list {
			if r.Family != nil {
				rows = append(rows, stepFamily{stepKey: r.StepKey, family: *r.Family})
			}
		}
		t.writers[taskID] = rows
	}
	var out []string
	for _, r := range rows {
		if i := slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == r.stepKey }); i >= 0 &&
			steps[i].Agent != nil && steps[i].Agent.Independent != nil && *steps[i].Agent.Independent {
			continue
		}
		if !slices.Contains(out, r.family) {
			out = append(out, r.family)
		}
	}
	return out, nil
}

// reasonFor returns why the account on a runner cannot take a run of the model now, or the
// empty reason.
func (t *tick) reasonFor(p *placement, c *capacityState, model string) Reason {
	cand := Candidate{
		HasBudget: t.hasBudget[c.account], BudgetSpent: t.budgetSpent(c.account), ProjectPrivate: p.private,
		Independent: p.independent, FamilyRule: t.independentFamily, WriterFamilies: p.writers, Model: model, Now: t.now,
		SignInState: c.signIn.state, SignInKind: c.signIn.kind,
	}
	if a, ok := t.accounts[c.account]; ok {
		cand.Account = &a
	}
	if until, paused := t.pauses[c.account+"/"+c.agentType]; paused && until.After(t.now) {
		cand.Paused = true
	}
	return Eligible(cand)
}

// optionsOn lists the places a run could start on the runners: a free slot and
// an eligible account. A session keeps its account: when that account may run but
// has no free slot, no other account of the same choice is an option.
func (t *tick) optionsOn(p *placement, runners []*runnerState) []option {
	var out []option
	waits := map[int]bool{} // The ranks whose choice waits for the account of the session.
	for _, r := range runners {
		for _, ref := range p.refs {
			for _, c := range r.capacities {
				if c.account == "" || c.agentType != ref.agentType || !ref.takes(c.account) || !t.reaches(r, c) || r.refusedProjects[p.project] || t.reasonFor(p, c, ref.model) != "" {
					continue
				}
				resumes := p.session.continues(r, c, ref)
				if c.slots-c.busy <= 0 || r.publishing && r.spareSlots() <= 0 {
					// An account without slots is off and nothing waits for it.
					if resumes && c.slots > 0 {
						waits[ref.rank] = true
					}
					continue
				}
				quota := -1
				if q := t.accounts[c.account].Quota(t.now, ref.model); q != nil {
					quota = *q
				}
				out = append(out, option{r: r, c: c, resumes: resumes, model: ref.model, thinking: ref.thinking, rank: ref.rank, agentType: ref.agentType, account: c.account, quota: quota})
			}
		}
	}
	return slices.DeleteFunc(out, func(o option) bool { return waits[o.rank] })
}

// takes reports whether the account on a capacity may run the choice: the
// choice names no account, or this one.
func (ref choiceRef) takes(account string) bool { return ref.account == "" || ref.account == account }

// best picks the option to use: the order of the choices of the step, then the
// account of the living session of the step, then the highest runner priority,
// then the most quota left (unknown last), then the name of the account, then the
// most free slots, then the runner ID.
func (t *tick) best(opts []option) *option {
	if len(opts) == 0 {
		return nil
	}
	free := func(o option) int { return o.c.slots - o.c.busy }
	last := func(o option) int {
		if o.resumes {
			return 0
		}
		return 1
	}
	slices.SortFunc(opts, func(a, b option) int {
		return cmp.Or(
			cmp.Compare(a.rank, b.rank),
			cmp.Compare(last(a), last(b)),
			cmp.Compare(b.r.priority, a.r.priority),
			cmp.Compare(b.quota, a.quota),
			cmp.Compare(a.account, b.account),
			cmp.Compare(free(b), free(a)),
			cmp.Compare(a.r.id.String(), b.r.id.String()),
		)
	})
	return &opts[0]
}

// shouldMove tells whether a waiting task bound to a runner may go to another
// one: the runner has no eligible account for any choice of the step, and
// among the reasons is that it has no account for the program or another one
// than the choice names, or one that Reason.movesTask names, such as a
// limit, a reserve or a spent budget. A runner that is only full does not count
// here: see full.
func (t *tick) shouldMove(p *placement, bound *runnerState) bool {
	if bound == nil {
		return false
	}
	moves := false
	for _, ref := range p.refs {
		for _, c := range bound.capacities {
			if c.agentType != ref.agentType {
				continue
			}
			// The capacity has no account, another one than the choice names, or one the runner is too old for.
			if c.account == "" || !ref.takes(c.account) || (bound.connected && c.login != "" && !bound.further) {
				moves = true
				continue
			}
			reason := t.reasonFor(p, c, ref.model)
			if reason == "" {
				return false // An account can take the run: the task waits for a slot.
			}
			moves = moves || reason.movesTask()
		}
	}
	return moves
}

// full reports whether the bound runner can take the run but for a free slot: it
// is connected, takes work, is ready, is not held off and serves the repository,
// at least one of its accounts may run the step, and none of those has a free
// slot. An account without slots has none. The caller checks the repository.
func (t *tick) full(p *placement, r *runnerState) bool {
	if r.refusedProjects[p.project] {
		return false
	}
	may := false
	for _, ref := range p.refs {
		for _, c := range r.capacities {
			if c.account == "" || c.agentType != ref.agentType || !ref.takes(c.account) || !t.reaches(r, c) || t.reasonFor(p, c, ref.model) != "" {
				continue
			}
			if c.slots-c.busy > 0 {
				return false
			}
			may = true
		}
	}
	return may
}

// allPushed reports whether nothing of the task lives only on its runner: it has
// no started run, or the last one succeeded, and the runner pushes before it
// reports a valid result.
func allPushed(ctx context.Context, q *sqlcgen.Queries, w sqlcgen.ListWaitingTasksRow) (bool, error) {
	state, err := q.LastStartedRunStateOfTask(ctx, &w.ID)
	if db.IsNoRows(err) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("last started run of task %d: %w", w.Number, err)
	}
	return state == "succeeded", nil
}

// choose picks where a task at an agent step starts: on its bound runner, or
// on the allowed runner by the order of bestOption. A waiting task moves to
// another allowed runner that reads no more than the bound one when the bound
// one has no eligible account (see shouldMove), and, when all its work is pushed,
// when the bound one is not ready, lacks the repository or is full. The option
// names the runner it leaves, and startRun moves the task. It returns nil when
// nothing can take the run now, and notes why.
func (t *tick) choose(ctx context.Context, q *sqlcgen.Queries, w sqlcgen.ListWaitingTasksRow, step gen.Step, steps []gen.Step) (*option, error) {
	p, err := t.newPlacement(ctx, q, w, step, steps)
	if err != nil || p == nil {
		return nil, err
	}
	switch session, err := q.GetAliveSession(ctx, sqlcgen.GetAliveSessionParams{TaskID: &w.ID, StepKey: step.Key}); {
	case err == nil:
		p.session = &liveSession{
			runnerID: session.RunnerID, agentType: session.AgentType, account: session.Account, login: session.Login,
			model: session.Model, thinking: session.Thinking,
		}
	case !db.IsNoRows(err):
		return nil, fmt.Errorf("load the session of task %d: %w", w.Number, err)
	}
	if w.RunnerID != nil {
		bound := t.runners[*w.RunnerID]
		if bound == nil {
			t.noteWait(w, waitNoRunner)
			return nil, nil
		}
		own := servingRepository([]*runnerState{bound}, w.RepositoryUrl)
		if opt := t.best(t.optionsOn(p, own)); opt != nil {
			return opt, nil
		}
		// A runner that takes no work hands over only what goneRunners released. The task waits for it.
		if !bound.takesWork {
			t.noteWait(w, t.waitReason(p, own))
			return nil, nil
		}
		unusable := bound.notReady || len(own) == 0
		full := !unusable && !t.shouldMove(p, bound)
		if full && !t.full(p, bound) {
			t.noteWait(w, t.waitReason(p, own))
			return nil, nil
		}
		if unusable || full {
			// The task leaves only when nothing of it can be lost.
			pushed, err := allPushed(ctx, q, w)
			if err != nil {
				return nil, err
			}
			if !pushed {
				t.noteWait(w, t.waitReason(p, own))
				return nil, nil
			}
		}
		// A full runner that keeps an older workspace of the task is no target: the
		// branch may have been rebased since, and the run there would fail.
		var keepers []uuid.UUID
		if full {
			if keepers, err = q.ListRunnersKeepingTask(ctx, w.ID); err != nil {
				return nil, fmt.Errorf("list the runners that keep task %d: %w", w.Number, err)
			}
		}
		others, err := t.candidates(ctx, q, w.ProjectID, func(r *runnerState) bool {
			return r.id != bound.id && (!r.readAccess || bound.readAccess) && !slices.Contains(keepers, r.id)
		})
		if err != nil {
			return nil, err
		}
		others = servingRepository(others, w.RepositoryUrl)
		opt := t.best(t.optionsOn(p, others))
		if opt == nil {
			t.noteWait(w, t.waitReason(p, append(others, own...)))
			return nil, nil
		}
		opt.from = &bound.id
		opt.removes = full && bound.checksCleanup
		return opt, nil
	}
	cands, err := t.candidates(ctx, q, w.ProjectID, nil)
	if err != nil {
		return nil, err
	}
	cands = servingRepository(cands, w.RepositoryUrl)
	opt := t.best(t.optionsOn(p, cands))
	if opt == nil {
		t.noteWait(w, t.waitReason(p, cands))
	}
	return opt, nil
}

// servingRepository leaves out the runners whose list of repositories lacks the
// repository: they would refuse the run or the check. A runner that is away, or of
// an earlier release, reports no list and stays: it compares by itself.
func servingRepository(runners []*runnerState, repositoryURL string) []*runnerState {
	repo, err := wire.ParseRepository(repositoryURL)
	var out []*runnerState
	for _, r := range runners {
		if len(r.repositories) == 0 || (err == nil && wire.Policy{Repositories: r.repositories}.RepositoryAllowed(repo)) {
			out = append(out, r)
		}
	}
	return out
}

// noteWait keeps why a task got no run, for the history.
func (t *tick) noteWait(w sqlcgen.ListWaitingTasksRow, reason Reason) {
	if w.StepKey != nil {
		t.waits[w.ID] = wait{stepKey: *w.StepKey, reason: reason}
	}
}

// candidates lists the runners the project allows that pass the filter.
func (t *tick) candidates(ctx context.Context, q *sqlcgen.Queries, project uuid.UUID, keep func(*runnerState) bool) ([]*runnerState, error) {
	allowed, err := t.allowedRunners(ctx, q, project)
	if err != nil {
		return nil, err
	}
	var out []*runnerState
	for _, r := range t.runners {
		if (len(allowed) > 0 && !slices.Contains(allowed, r.id)) || (keep != nil && !keep(r)) {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

func (t *tick) place(ctx context.Context, q *sqlcgen.Queries, w sqlcgen.ListWaitingTasksRow) error {
	if w.StepKey == nil {
		return nil
	}
	if t.held[w.ID] {
		t.noteWait(w, waitDependency)
		return nil
	}
	if w.RevisionID == nil {
		return nil
	}
	steps, err := t.stepsOf(ctx, q, *w.RevisionID)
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
		// A task that used a limit stops before its next run. This is a step
		// boundary: only a task that waits for a run is checked, a run in flight is never cut.
		if stopped, err := t.limitReached(ctx, w, step); err != nil || stopped {
			return err
		}
		publish := false
		if step.Key == "open_pr" {
			v, err := workflow.ByRevision(ctx, q, *w.RevisionID)
			if err != nil {
				return err
			}
			publish = publicationStep(v.Steps, v.Builtin != nil)
		}
		if publish {
			if placed, err := t.placePublication(ctx, q, w, step, nil); placed || err != nil {
				return err
			}
		}
		opt, err := t.choose(ctx, q, w, step, steps)
		if err != nil || opt == nil {
			return err
		}
		if publish && opt.from != nil {
			if placed, err := t.placePublication(ctx, q, w, step, opt); placed || err != nil {
				return err
			}
		}
		opt.c.busy++
		if err := t.s.startRun(ctx, w.ID, departure{from: opt.from, checked: opt.removes}, opt.r.id, step, t.startChoiceOf(opt), t.settings); err != nil {
			opt.c.busy--
			if errors.Is(err, errComparing) {
				return nil
			}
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
	opt, err := t.choose(ctx, q, w, steps[nextIdx], steps)
	if err != nil || opt == nil {
		return err
	}
	// The slot is reserved for the task that leaves the queue. A task that has to
	// move keeps its runner until the run of the agent step starts.
	c := opt.c
	c.busy++
	if _, err := t.s.Apply(ctx, w.ID, Command{Kind: CmdOutcome, Outcome: step.Outcomes[0].Key}); err != nil {
		c.busy--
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
		if r := t.runners[c.RunnerID]; r == nil || !r.connected || !r.takesWork {
			continue // A runner that takes no work gets no new check.
		}
		start := CheckStart{
			CheckID: c.ID, TaskID: c.TaskID, Action: c.Action, RepositoryURL: c.RepositoryUrl,
			PullRequestURL: deref(c.PullRequestUrl), TimeoutSeconds: int(c.TimeoutSeconds), Lease: c.Lease,
		}
		if err := t.s.sendCheck(ctx, c.RunnerID, start); err != nil && !errors.Is(err, ErrRunnerGone) {
			errs = append(errs, fmt.Errorf("send check %s: %w", c.ID, err))
		}
	}
	return errors.Join(errs...)
}

// sendCheck sends a check for the first time. The hub only queues the frame, so the
// locks are short: a pause of the runner or of the scheduler that answered holds.
func (s *Service) sendCheck(ctx context.Context, runnerID uuid.UUID, start CheckStart) error {
	err := s.Do(ctx, func(tx *Tx) error {
		runner, err := tx.q.ShareRunner(ctx, runnerID)
		if db.IsNoRows(err) || (err == nil && !runner.TakesWork) {
			return errSkip
		}
		if err != nil {
			return fmt.Errorf("hold runner: %w", err)
		}
		if _, err := holdUnpaused(ctx, tx.q); err != nil {
			return err
		}
		if err := s.hub.StartCheck(ctx, runnerID, start); err != nil {
			return err
		}
		if err := tx.q.MarkCheckSent(ctx, start.CheckID); err != nil {
			return fmt.Errorf("mark check sent: %w", err)
		}
		return nil
	})
	if errors.Is(err, errSkip) {
		return nil
	}
	return err
}

// accountMissing moves a task whose step names a provider account that does
// not exist to needs attention, with the name as the detail.
func (s *Service) accountMissing(ctx context.Context, taskID uuid.UUID, account string) error {
	_, err := s.Apply(ctx, taskID, Command{
		Kind: CmdAttention, Reason: ReasonStepMissing, Detail: fmt.Sprintf("The provider account %q does not exist.", account),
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
// takes no slot, so any connected, allowed runner that takes work will do: the one
// with the highest runner priority, then the lowest ID.
func (t *tick) openChecks(ctx context.Context, q *sqlcgen.Queries) error {
	cursor := sqlcgen.ListCheckingTasksWithoutCheckParams{PageSize: batch}
	rows, err := allRows(func() ([]sqlcgen.ListCheckingTasksWithoutCheckRow, error) {
		return q.ListCheckingTasksWithoutCheck(ctx, cursor)
	},
		func(last sqlcgen.ListCheckingTasksWithoutCheckRow) { cursor.AfterID = last.ID })
	if err != nil {
		return fmt.Errorf("list tasks without a check: %w", err)
	}
	var errs []error
	for _, w := range rows {
		if w.MergeHeld {
			held, err := t.atMergeStep(ctx, q, w)
			if err != nil {
				errs = append(errs, err)
			}
			if held || err != nil {
				continue // The task waits for the default branch.
			}
		}
		allowed, err := t.allowedRunners(ctx, q, w.ProjectID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		runners := slices.Collect(maps.Values(t.runners))
		if w.RunnerID == nil {
			runners = servingRepository(runners, w.RepositoryUrl)
		}
		var pick *runnerState
		for _, r := range runners {
			if !r.connected || !r.takesWork || r.notReady || (len(allowed) > 0 && !slices.Contains(allowed, r.id)) {
				continue
			}
			if w.RunnerID != nil && *w.RunnerID != r.id {
				continue
			}
			if pick == nil || cmp.Or(cmp.Compare(pick.priority, r.priority), cmp.Compare(r.id.String(), pick.id.String())) < 0 {
				pick = r
			}
		}
		if pick == nil {
			continue
		}
		if err := t.s.openCheck(ctx, w.ID, w.ProjectID, pick.id); err != nil && !isInvalidState(err) {
			errs = append(errs, fmt.Errorf("open check of task %s: %w", w.ID, err))
		}
	}
	return errors.Join(errs...)
}

// openCheck binds the runner to a task on a check step and opens the check.
func (s *Service) openCheck(ctx context.Context, taskID, projectID, runnerID uuid.UUID) error {
	err := s.Do(ctx, func(tx *Tx) error {
		if err := holdRunner(ctx, tx.q, runnerID); err != nil {
			return err
		}
		if err := holdAllowed(ctx, tx.q, projectID, runnerID); err != nil {
			return err
		}
		_, err := tx.Transition(ctx, taskID, Command{Kind: CmdOpenCheck, RunnerID: &runnerID})
		return err
	})
	if errors.Is(err, errSkip) {
		return nil
	}
	return err
}

// budgetSpent tells whether the account spent its daily or monthly budget.
func (t *tick) budgetSpent(account string) bool {
	_, stopped := t.overBudget[account]
	return stopped
}
