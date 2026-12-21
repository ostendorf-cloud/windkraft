// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/initiative"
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
	// ProbeInterval is how long a runner is left alone with a condition before
	// the next look at it.
	ProbeInterval = 5 * time.Minute
	// ProbeTimeout is how long a runner may take for one look at a condition.
	ProbeTimeout = 60 * time.Second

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
	// accounts is the provider account per agent type.
	accounts   map[string]string
	readAccess bool
	enabled    bool
	connected  bool
	lastSeen   *time.Time
	// refusedUntil is when the runner may get runs again after it refused one.
	refusedUntil *time.Time
	// types are the agent types the runner reported.
	types map[string]bool
	// features are the optional abilities the runner reported.
	features map[string]bool
	slots    map[string]int
	busy     map[string]int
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
	limits usagestore.Limits
	// hasBudget holds the accounts that have a daily or a monthly budget.
	hasBudget map[string]bool
	// accounts holds the provider accounts by name.
	accounts map[string]AccountInfo
	// independentFamily is the setting of the same name.
	independentFamily bool
	// private caches whether a project is private.
	private map[uuid.UUID]bool
	// writers caches the writer families of a task per step key.
	writers map[uuid.UUID][]stepFamily
	steps   map[uuid.UUID][]gen.Step
	allowed map[uuid.UUID][]uuid.UUID
	types   map[string]string // agent profile name to agent type
	// writing counts the live runs of writing steps per repository (lower case URL).
	writing map[string]int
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
		s: s, now: s.now(), steps: map[uuid.UUID][]gen.Step{}, allowed: map[uuid.UUID][]uuid.UUID{}, types: map[string]string{},
		private: map[uuid.UUID]bool{}, writers: map[uuid.UUID][]stepFamily{},
	}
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
	t.independentFamily = settings.IndependentFamily
	for _, step := range []func(context.Context, *sqlcgen.Queries) error{
		t.startNew, t.conditions, t.sendProbes, t.syncInitiatives, t.placeWaiting, t.openChecks, t.sendChecks, t.alarms,
	} {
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
			id: r.ID, accounts: map[string]string{}, readAccess: r.ReadAccess, enabled: r.Enabled, lastSeen: r.LastSeenAt,
			refusedUntil: r.RefusedUntil,
			types:        map[string]bool{}, features: map[string]bool{}, slots: map[string]int{}, busy: map[string]int{},
		}
		if c, ok := connected[r.ID]; ok {
			rs.connected = true
			for _, ty := range c.AgentTypes {
				rs.types[ty] = true
			}
			for _, f := range c.Features {
				rs.features[f] = true
			}
		}
		t.runners[r.ID] = rs
	}
	for _, sl := range slots {
		if rs := t.runners[sl.ID]; rs != nil {
			rs.slots[sl.AgentType] = int(sl.Slots)
			rs.accounts[sl.AgentType] = sl.Account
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
	writing, err := q.CountLiveWritingRunsByRepository(ctx)
	if err != nil {
		return fmt.Errorf("count writing runs: %w", err)
	}
	t.writing = map[string]int{}
	for _, w := range writing {
		t.writing[w.Repository] = int(w.Running)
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
	t.accounts = make(map[string]AccountInfo, len(accounts))
	for _, a := range accounts {
		t.accounts[a.Name] = accountInfo(a)
	}
	return nil
}

func accountInfo(a sqlcgen.ListProviderAccountsRow) AccountInfo {
	info := AccountInfo{
		Name: a.Name, Family: a.Family, Billing: a.Billing, ReservePercent: int(a.ReservePercent),
		PublicProjects: a.PublicProjects, QuotaObservedAt: a.QuotaObservedAt,
	}
	if a.QuotaLeftPercent != nil {
		q := int(*a.QuotaLeftPercent)
		info.QuotaLeft = &q
	}
	return info
}

// free reports whether the runner has a free slot of the type now. Whether the
// account behind the slot may take the run is a question of eligibility.
func (t *tick) free(r *runnerState, agentType string) bool {
	if r == nil || !r.connected || !r.enabled || !r.types[agentType] {
		return false
	}
	// A runner that refused a run gets none until the hold-off ends.
	if r.refusedUntil != nil && r.refusedUntil.After(t.now) {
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

// placeWaiting walks the waiting tasks in the order of the contract: priority
// first, then the repository that was served least recently, then tasks that
// already ran, then age. It starts runs and releases queues.
func (t *tick) placeWaiting(ctx context.Context, q *sqlcgen.Queries) error {
	var errs []error
	var rows []sqlcgen.ListWaitingTasksRow
	cursor := sqlcgen.ListWaitingTasksParams{
		AfterRank: -1, AfterNotRan: false, AfterCreated: time.Time{}, AfterID: uuid.Nil, PageSize: batch,
	}
	// Read on until the list ends or no runner has a free slot: tasks that
	// cannot be placed now must not hide the ones behind them.
	for range maxPages {
		page, err := q.ListWaitingTasks(ctx, cursor)
		if err != nil {
			return errors.Join(append(errs, fmt.Errorf("list waiting tasks: %w", err))...)
		}
		rows = append(rows, page...)
		if len(page) < batch || !t.anyFree() {
			break
		}
		last := page[len(page)-1]
		rank := int16(0)
		if last.PriorityRank != nil {
			rank = *last.PriorityRank
		}
		cursor.AfterRank, cursor.AfterNotRan, cursor.AfterCreated, cursor.AfterID = rank, last.NotRan, last.CreatedAt, last.ID
	}
	if len(rows) == 0 {
		return nil
	}
	served, err := q.ListRepositoryLastServed(ctx)
	if err != nil {
		return fmt.Errorf("list repositories last served: %w", err)
	}
	lastServed := make(map[string]time.Time, len(served))
	for _, s := range served {
		lastServed[s.Repository] = s.LastServed
	}
	for _, w := range fairOrder(rows, lastServed) {
		if err := t.place(ctx, q, w); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// fairOrder orders the waiting tasks. Priority comes first. Within one priority
// the repositories take turns: the repository served least recently (one never
// served first) goes first, then the next, and so on round after round. Within
// one repository the order is the order of the contract: tasks that already ran,
// then age, then the id.
func fairOrder(rows []sqlcgen.ListWaitingTasksRow, lastServed map[string]time.Time) []sqlcgen.ListWaitingTasksRow {
	rank := func(r sqlcgen.ListWaitingTasksRow) int16 {
		if r.PriorityRank == nil {
			return 0
		}
		return *r.PriorityRank
	}
	sorted := slices.Clone(rows)
	slices.SortStableFunc(sorted, func(a, b sqlcgen.ListWaitingTasksRow) int {
		if c := cmp.Compare(rank(a), rank(b)); c != 0 {
			return c
		}
		if a.NotRan != b.NotRan {
			if !a.NotRan {
				return -1
			}
			return 1
		}
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID.String(), b.ID.String())
	})

	out := make([]sqlcgen.ListWaitingTasksRow, 0, len(sorted))
	for start := 0; start < len(sorted); {
		end := start
		for end < len(sorted) && rank(sorted[end]) == rank(sorted[start]) {
			end++
		}
		group := sorted[start:end]
		start = end

		queues := map[string][]sqlcgen.ListWaitingTasksRow{}
		var repos []string
		for _, r := range group {
			if _, ok := queues[r.Repository]; !ok {
				repos = append(repos, r.Repository)
			}
			queues[r.Repository] = append(queues[r.Repository], r)
		}
		slices.SortFunc(repos, func(a, b string) int {
			if c := lastServed[a].Compare(lastServed[b]); c != 0 {
				return c // A repository that was never served has the zero time.
			}
			return strings.Compare(a, b)
		})
		for len(queues) > 0 {
			for _, repo := range repos {
				if next := queues[repo]; len(next) > 0 {
					out = append(out, next[0])
					queues[repo] = next[1:]
					if len(queues[repo]) == 0 {
						delete(queues, repo)
					}
				}
			}
			repos = slices.DeleteFunc(repos, func(r string) bool { return queues[r] == nil })
		}
	}
	return out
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

// stepFamily is the family of a run and the key of the step it ran in.
type stepFamily struct{ stepKey, family string }

// profileRef is a profile of a step with its agent type.
type profileRef struct{ name, agentType string }

// option is a place where a run could start: a runner, the profile and the
// account behind its capacity.
type option struct {
	r         *runnerState
	profile   string
	rank      int
	agentType string
	account   string
	// quota is the quota left in percent, or -1 when unknown.
	quota int
}

// placement is what the choice for one task at one step needs.
type placement struct {
	refs        []profileRef
	private     bool
	independent bool
	writers     []string
}

// refsOf resolves the profiles of a step in order of preference. A profile
// that does not exist is left out. It returns the name of the first one when
// none exists.
func (t *tick) refsOf(ctx context.Context, q *sqlcgen.Queries, step gen.Step) (refs []profileRef, missing string, err error) {
	for _, name := range workflow.Profiles(step.Agent) {
		ty, ok, err := t.agentTypeOf(ctx, q, name)
		if err != nil {
			return nil, "", err
		}
		if !ok {
			if missing == "" {
				missing = name
			}
			continue
		}
		refs = append(refs, profileRef{name: name, agentType: ty})
	}
	return refs, missing, nil
}

// newPlacement collects what the eligibility of an account depends on besides
// the account itself. It answers nil, after it moved the task to needs
// attention, when the step names no profile that exists.
func (t *tick) newPlacement(ctx context.Context, q *sqlcgen.Queries, w sqlcgen.ListWaitingTasksRow, step gen.Step, steps []gen.Step) (*placement, error) {
	refs, missing, err := t.refsOf(ctx, q, step)
	if err != nil {
		return nil, err
	}
	if len(refs) == 0 {
		return nil, t.s.profileMissing(ctx, w.ID, missing)
	}
	private, ok := t.private[w.ProjectID]
	if !ok {
		if private, err = q.GetProjectPrivate(ctx, w.ProjectID); err != nil {
			return nil, fmt.Errorf("read the project: %w", err)
		}
		t.private[w.ProjectID] = private
	}
	p := &placement{refs: refs, private: private}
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
		list, err := q.ListWriterFamilies(ctx, taskID)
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

// reasonFor returns why the account of a runner cannot take a run of the
// profile now, or the empty reason.
func (t *tick) reasonFor(p *placement, r *runnerState, ref profileRef) Reason {
	account := r.accounts[ref.agentType]
	c := Candidate{
		HasBudget: t.hasBudget[account], BudgetSpent: t.budgetSpent(account), ProjectPrivate: p.private,
		Independent: p.independent, FamilyRule: t.independentFamily, WriterFamilies: p.writers, Now: t.now,
	}
	if a, ok := t.accounts[account]; ok {
		c.Account = &a
	}
	if until, paused := t.pauses[account+"/"+ref.agentType]; paused && until.After(t.now) {
		c.Paused = true
	}
	return Eligible(c)
}

// optionsOn lists the places a run could start on the runners: a free slot and
// an eligible account.
func (t *tick) optionsOn(p *placement, runners []*runnerState) []option {
	var out []option
	for _, r := range runners {
		for rank, ref := range p.refs {
			if !t.free(r, ref.agentType) || t.reasonFor(p, r, ref) != "" {
				continue
			}
			account := r.accounts[ref.agentType]
			quota := -1
			if q := t.accounts[account].Quota(t.now); q != nil {
				quota = *q
			}
			out = append(out, option{r: r, profile: ref.name, rank: rank, agentType: ref.agentType, account: account, quota: quota})
		}
	}
	return out
}

// best picks the option to use: the profile order of the step, then the most
// quota left (unknown last), then the most free slots, then the runner ID.
func (t *tick) best(opts []option) *option {
	if len(opts) == 0 {
		return nil
	}
	free := func(o option) int { return o.r.slots[o.agentType] - o.r.busy[o.agentType] }
	slices.SortFunc(opts, func(a, b option) int {
		return cmp.Or(
			cmp.Compare(a.rank, b.rank),
			cmp.Compare(b.quota, a.quota),
			cmp.Compare(free(b), free(a)),
			cmp.Compare(a.r.id.String(), b.r.id.String()),
		)
	})
	return &opts[0]
}

// shouldMove tells whether a waiting task bound to a runner may go to another
// one: the runner has no eligible account for any profile of the step, and a
// limit, a reserve or a spent budget is among the reasons.
func (t *tick) shouldMove(p *placement, bound *runnerState) bool {
	if bound == nil {
		return false
	}
	moves := false
	for _, ref := range p.refs {
		if _, has := bound.slots[ref.agentType]; !has {
			continue
		}
		reason := t.reasonFor(p, bound, ref)
		if reason == "" {
			return false // An account can take the run: the task waits for a slot.
		}
		moves = moves || reason.movesTask()
	}
	return moves
}

// choose picks where a task at an agent step starts: on its bound runner, or
// on the allowed runner by the order of bestOption. A waiting task whose bound
// runner has no eligible account moves to another allowed runner that reads no
// more than the bound one. It returns nil when nothing can take the run now.
func (t *tick) choose(ctx context.Context, q *sqlcgen.Queries, w sqlcgen.ListWaitingTasksRow, step gen.Step, steps []gen.Step) (*option, error) {
	p, err := t.newPlacement(ctx, q, w, step, steps)
	if err != nil || p == nil {
		return nil, err
	}
	if w.RunnerID != nil {
		bound := t.runners[*w.RunnerID]
		if bound == nil {
			return nil, nil
		}
		if opt := t.best(t.optionsOn(p, []*runnerState{bound})); opt != nil {
			return opt, nil
		}
		if !t.shouldMove(p, bound) {
			return nil, nil
		}
		others, err := t.candidates(ctx, q, w.ProjectID, func(r *runnerState) bool {
			return r.id != bound.id && (!r.readAccess || bound.readAccess)
		})
		if err != nil {
			return nil, err
		}
		opt := t.best(t.optionsOn(p, others))
		if opt == nil {
			return nil, nil
		}
		moved, err := q.UnbindWaitingTask(ctx, sqlcgen.UnbindWaitingTaskParams{ID: w.ID, RunnerID: &bound.id})
		if err != nil {
			return nil, fmt.Errorf("unbind task %d: %w", w.Number, err)
		}
		if moved == 0 {
			return nil, nil
		}
		t.s.logger.InfoContext(ctx, "task moved to another runner", "task_id", w.ID, "from", bound.id, "to", opt.r.id, "account", opt.account)
		return opt, nil
	}
	cands, err := t.candidates(ctx, q, w.ProjectID, nil)
	if err != nil {
		return nil, err
	}
	return t.best(t.optionsOn(p, cands)), nil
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
		// A task that used a limit stops before its next run. This is a step
		// boundary: only a task that waits for a run is checked, a run in flight is never cut.
		if stopped, err := t.limitReached(ctx, w); err != nil || stopped {
			return err
		}
		if t.writeBlocked(step, w.Repository) {
			return nil // One writing run per repository: the task waits its turn.
		}
		opt, err := t.choose(ctx, q, w, step, steps)
		if err != nil || opt == nil {
			return err
		}
		opt.r.busy[opt.agentType]++
		t.reserveWrite(step, w.Repository, 1)
		if err := t.s.startRun(ctx, w.ID, opt.r.id, step, startChoice{profile: opt.profile, account: opt.account, family: t.accounts[opt.account].Family}); err != nil {
			opt.r.busy[opt.agentType]--
			t.reserveWrite(step, w.Repository, -1)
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
	// A task does not leave a queue step while a condition is open.
	open, err := q.ListOpenConditionsOfTask(ctx, w.ID)
	if err != nil {
		return fmt.Errorf("list open conditions of task %d: %w", w.Number, err)
	}
	if len(open) > 0 {
		return nil
	}
	nextIdx, ok := EffectiveNext(steps, idx, step.Outcomes[0].To, taskKind{createdBy: w.CreatedBy, initiative: w.InitiativeID != nil})
	if !ok || nextIdx < 0 || steps[nextIdx].Type != gen.StepTypeAgent || steps[nextIdx].Agent == nil {
		// The entry of the queue step sends the task on at once in this case.
		_, err := t.s.Apply(ctx, w.ID, Command{Kind: CmdOutcome, Outcome: step.Outcomes[0].Key})
		if isInvalidState(err) {
			return nil
		}
		return err
	}
	if t.writeBlocked(steps[nextIdx], w.Repository) {
		return nil
	}
	opt, err := t.choose(ctx, q, w, steps[nextIdx], steps)
	if err != nil || opt == nil {
		return err
	}
	// The slot is reserved for the task that leaves the queue.
	r, agentType := opt.r, opt.agentType
	r.busy[agentType]++
	t.reserveWrite(steps[nextIdx], w.Repository, 1)
	if _, err := t.s.Apply(ctx, w.ID, Command{Kind: CmdOutcome, Outcome: step.Outcomes[0].Key}); err != nil {
		r.busy[agentType]--
		t.reserveWrite(steps[nextIdx], w.Repository, -1)
		if isInvalidState(err) {
			return nil
		}
		return fmt.Errorf("release task %d: %w", w.Number, err)
	}
	return nil
}

// writeBlocked reports whether the step writes and a writing run of the
// repository is live or was placed in this tick.
func (t *tick) writeBlocked(step gen.Step, repository string) bool {
	return stepWrites(step) && t.writing[repository] >= 1
}

// reserveWrite counts a placed writing run, or takes the count back.
func (t *tick) reserveWrite(step gen.Step, repository string, by int) {
	if stepWrites(step) {
		t.writing[repository] += by
	}
}

// conditions settles the conditions of the tasks: it marks the task_done
// conditions whose task is done, fails those whose task was canceled or whose
// deadline passed, and moves the tasks with a failed condition to needs
// attention.
func (t *tick) conditions(ctx context.Context, q *sqlcgen.Queries) error {
	if err := q.SatisfyTaskDoneConditions(ctx); err != nil {
		return fmt.Errorf("settle task_done conditions: %w", err)
	}
	expired, err := q.ListExpiredConditions(ctx, sqlcgen.ListExpiredConditionsParams{Now: t.now, PageSize: batch})
	if err != nil {
		return fmt.Errorf("list expired conditions: %w", err)
	}
	var errs []error
	for _, c := range expired {
		if c.FailedAt != nil {
			continue
		}
		detail := "The condition was not satisfied by its deadline."
		if c.LastDetail != nil && *c.LastDetail != "" {
			detail += " Last answer: " + *c.LastDetail
		}
		if err := q.FailCondition(ctx, sqlcgen.FailConditionParams{ID: c.ID, Detail: &detail}); err != nil {
			errs = append(errs, fmt.Errorf("fail condition %s: %w", c.ID, err))
		}
	}
	failed, err := q.ListFailedConditionTasks(ctx, batch)
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("list failed conditions: %w", err))...)
	}
	for _, f := range failed {
		what := f.Kind
		switch {
		case f.DependsOnNumber != nil:
			what += " #" + strconv.FormatInt(*f.DependsOnNumber, 10)
		case f.Target != nil:
			what += " " + *f.Target
		}
		detail := "The condition " + what + " failed."
		if f.LastDetail != nil && *f.LastDetail != "" {
			detail += " " + *f.LastDetail
		}
		if _, err := t.s.Apply(ctx, f.TaskID, Command{Kind: CmdAttention, Reason: ReasonConditionFailed, Detail: detail}); err != nil && !isInvalidState(err) {
			errs = append(errs, fmt.Errorf("move task %s: %w", f.TaskID, err))
		}
	}
	return errors.Join(errs...)
}

// sendProbes sends the conditions that wait for a look to a connected, enabled
// runner that is allowed for the project and can probe.
func (t *tick) sendProbes(ctx context.Context, q *sqlcgen.Queries) error {
	if t.s.hub == nil {
		return nil
	}
	rows, err := q.ListConditionsToProbe(ctx, sqlcgen.ListConditionsToProbeParams{
		IntervalSeconds: int32(ProbeInterval / time.Second), PageSize: batch,
	})
	if err != nil {
		return fmt.Errorf("list conditions to probe: %w", err)
	}
	var errs []error
	for _, c := range rows {
		allowed, err := t.allowedRunners(ctx, q, c.ProjectID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var pick *runnerState
		for _, r := range t.runners {
			if !r.connected || !r.enabled || !r.features[FeatureProbes] || (len(allowed) > 0 && !slices.Contains(allowed, r.id)) {
				continue
			}
			if pick == nil || r.id.String() < pick.id.String() {
				pick = r
			}
		}
		if pick == nil {
			continue
		}
		probe := ProbeStart{
			ProbeID: c.ID, Kind: c.Kind, Target: deref(c.Target), Expect: deref(c.Expect), JSONField: deref(c.JsonField),
			RepositoryURL: c.RepositoryUrl, TimeoutSeconds: int(ProbeTimeout / time.Second),
		}
		if err := t.s.hub.StartProbe(ctx, pick.id, probe); err != nil {
			if !errors.Is(err, ErrRunnerGone) {
				errs = append(errs, fmt.Errorf("send probe %s: %w", c.ID, err))
			}
			continue
		}
		if err := q.MarkProbeSent(ctx, sqlcgen.MarkProbeSentParams{ID: c.ID, RunnerID: &pick.id}); err != nil {
			errs = append(errs, fmt.Errorf("mark probe sent: %w", err))
		}
	}
	return errors.Join(errs...)
}

// syncInitiatives moves an initiative in building to waiting_for_owner while one
// of its tasks needs the owner, and back to building when none does.
func (t *tick) syncInitiatives(ctx context.Context, q *sqlcgen.Queries) error {
	rows, err := q.ListInitiativesToSync(ctx)
	if err != nil {
		return fmt.Errorf("list initiatives: %w", err)
	}
	var errs []error
	for _, r := range rows {
		to := initiative.Building
		if r.HasWaiting {
			to = initiative.WaitingForOwner
		}
		if initiative.State(r.State) == to {
			continue
		}
		err := t.s.Do(ctx, func(tx *Tx) error {
			row, err := initiative.Lock(ctx, tx.Queries(), r.ID)
			if err != nil {
				return err
			}
			if row.State != r.State {
				return nil // Changed in the meantime.
			}
			if err := initiative.SystemTransition(ctx, tx.Queries(), row, to); err != nil {
				return err
			}
			tx.Publish(events.Event{Kind: events.KindInitiative, ID: r.ID})
			return nil
		})
		if err != nil && !isInvalidState(err) {
			errs = append(errs, fmt.Errorf("move initiative %s: %w", r.ID, err))
		}
	}
	return errors.Join(errs...)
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

// budgetSpent tells whether the account spent its daily or monthly budget.
func (t *tick) budgetSpent(account string) bool {
	_, stopped := t.overBudget[account]
	return stopped
}
