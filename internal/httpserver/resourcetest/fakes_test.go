// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/provider"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
)

// fakeHub is the runner hub of the tests. It records what the engine sends.
type fakeHub struct {
	compare   func(gen.RunnerPreReview) (gen.RunnerPreReviewFinished, bool)
	mu        sync.Mutex
	connected map[uuid.UUID][]string
	// outdated holds the runners that cannot use further accounts.
	outdated map[uuid.UUID]bool
	// repositories holds the list of a runner. A runner without one here reports an empty list.
	repositories map[uuid.UUID][]string
	// unreported holds the runners that do not report a list.
	unreported map[uuid.UUID]bool
	// failStart makes StartRun fail with this error.
	failStart error
	// onStart runs first in StartRun, without the lock.
	onStart func()
	// onCheck runs after StartCheck took a check, without the lock.
	onCheck func()
	// onConnected runs once, first in Connected, without the lock. The
	// scheduler calls Connected after it has read the runners.
	onConnected func()

	starts   []engine.RunStart
	stops    []uuid.UUID
	checks   []engine.CheckStart
	cancels  []uuid.UUID
	cleanups []uuid.UUID
	// checkedCleanups are the clean-ups that ask the runner to check first. They
	// are not in cleanups and cleanedOn.
	checkedCleanups []cleanedWorkspace
	// cannotCheck holds the runners that cannot check a workspace.
	cannotCheck map[uuid.UUID]bool
	// cleanedOn is the runner and the task of each cleanup.
	cleanedOn []cleanedWorkspace
	// cleanupBranches is the branch each cleanup named.
	cleanupBranches map[uuid.UUID]string
	// oldRunners report no sign-in state, so they cannot be asked for it.
	oldRunners bool
	// signInAsked are the runners asked for their sign-in, checking those that did not answer.
	signInAsked []uuid.UUID
	// calls is the order of what a runner is told about its accounts.
	calls    []string
	checking map[uuid.UUID]bool
}

func newFakeHub() *fakeHub {
	return &fakeHub{
		connected: map[uuid.UUID][]string{}, checking: map[uuid.UUID]bool{}, outdated: map[uuid.UUID]bool{},
		repositories: map[uuid.UUID][]string{}, unreported: map[uuid.UUID]bool{},
	}
}

func (h *fakeHub) RequestSignInCheck(id uuid.UUID) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.connected[id]; !ok {
		return engine.ErrRunnerGone
	}
	if h.oldRunners {
		return runnerhub.ErrSignInUnsupported
	}
	h.signInAsked = append(h.signInAsked, id)
	h.calls = append(h.calls, "check")
	h.checking[id] = true
	return nil
}

func (h *fakeHub) SignInChecking(id uuid.UUID) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.checking[id]
}

// takeSignInAsked returns the runners asked for their sign-in since the last call, and answers
// every check.
func (h *fakeHub) takeSignInAsked() []uuid.UUID {
	h.mu.Lock()
	defer h.mu.Unlock()
	asked := h.signInAsked
	h.signInAsked, h.checking = nil, map[uuid.UUID]bool{}
	return asked
}

func (h *fakeHub) connect(id uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.connected[id] = []string{"claude"}
}

// connectTypes connects a runner that reports these agent types.
func (h *fakeHub) connectTypes(id uuid.UUID, types ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.connected[id] = types
}

// allow sets the list of repositories a runner reports.
func (h *fakeHub) allow(id uuid.UUID, repositories ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.repositories[id] = repositories
}

// reportsNoList makes the runner one of an earlier release.
func (h *fakeHub) reportsNoList(id uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.unreported[id] = true
}

func (h *fakeHub) disconnect(id uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.connected, id)
}

func (h *fakeHub) Connected() []engine.ConnectedRunner {
	if hook := h.onConnected; hook != nil {
		h.onConnected = nil
		hook()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []engine.ConnectedRunner
	for id, types := range h.connected {
		out = append(out, engine.ConnectedRunner{
			ID: id, AgentTypes: types, Accounts: !h.outdated[id], ChecksCleanup: !h.cannotCheck[id],
			ReportsRepositories: !h.unreported[id], Repositories: h.repositories[id],
		})
	}
	return out
}

func (h *fakeHub) StartRun(_ context.Context, runner uuid.UUID, start engine.RunStart) error {
	if h.onStart != nil {
		h.onStart()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.failStart != nil {
		return h.failStart
	}
	if _, ok := h.connected[runner]; !ok {
		return engine.ErrRunnerGone
	}
	h.starts = append(h.starts, start)
	return nil
}

func (h *fakeHub) StopRun(_ context.Context, runner, run uuid.UUID) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.connected[runner]; !ok {
		return engine.ErrRunnerGone
	}
	h.stops = append(h.stops, run)
	return nil
}

func (h *fakeHub) StartCheck(_ context.Context, runner uuid.UUID, c engine.CheckStart) error {
	h.mu.Lock()
	_, ok := h.connected[runner]
	if ok {
		h.checks = append(h.checks, c)
	}
	h.mu.Unlock()
	if !ok {
		return engine.ErrRunnerGone
	}
	if h.onCheck != nil {
		h.onCheck()
	}
	return nil
}

func (h *fakeHub) CancelCheck(_ context.Context, _, check uuid.UUID) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cancels = append(h.cancels, check)
	return nil
}

func (h *fakeHub) Cleanup(_ context.Context, runner, task uuid.UUID, _ int64, branch string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cleanups = append(h.cleanups, task)
	h.cleanedOn = append(h.cleanedOn, cleanedWorkspace{runner: runner, task: task})
	if h.cleanupBranches == nil {
		h.cleanupBranches = map[uuid.UUID]string{}
	}
	h.cleanupBranches[task] = branch
	return nil
}

func (h *fakeHub) CleanupIfPushed(_ context.Context, runner, task uuid.UUID, _ int64, _ string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.checkedCleanups = append(h.checkedCleanups, cleanedWorkspace{runner: runner, task: task})
	return nil
}

// cleanedWorkspace is a cleanup the hub got.
type cleanedWorkspace struct{ runner, task uuid.UUID }

// started returns the task numbers of the runs started so far, in order.
func (h *fakeHub) started() []int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]int64, 0, len(h.starts))
	for _, s := range h.starts {
		out = append(out, s.TaskNumber)
	}
	return out
}

func (h *fakeHub) lastStart(t *testing.T) engine.RunStart {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.starts) == 0 {
		t.Fatal("no run was started")
	}
	return h.starts[len(h.starts)-1]
}

// startOf returns the newest run of a task.
func (h *fakeHub) startOf(t *testing.T, task uuid.UUID) engine.RunStart {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range slices.Backward(h.starts) {
		if s.TaskID == task {
			return s
		}
	}
	t.Fatalf("no run of task %s started", task)
	return engine.RunStart{}
}

// clock is a clock the tests move.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: time.Now().UTC()} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func (h *fakeHub) SyncAccounts(context.Context, uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, "accounts")
}

// schedEnv is a server with a fake hub and a clock.
type schedEnv struct {
	nextStart int
	*env
	hub   *fakeHub
	clock *clock
}

func newSchedEnv(t *testing.T) *schedEnv {
	t.Helper()
	hub, clk := newFakeHub(), newClock()
	return &schedEnv{env: newEnvWith(t, hub, clk.Now), hub: hub, clock: clk}
}

// putAccount makes the account when there is none and puts it on the capacity of a runner.
func (e *env) putAccount(runner uuid.UUID, agentType, account string) {
	e.t.Helper()
	e.exec("INSERT INTO provider_accounts (name, family) VALUES ($1, $2) ON CONFLICT (name) DO NOTHING", account, provider.DefaultFamily(agentType))
	e.exec("UPDATE runner_capacities SET account = $3 WHERE runner_id = $1 AND agent_type = $2", runner, agentType, account)
}

// runnerOf creates a runner with the given slots and account and connects it.
func (e *schedEnv) runnerOf(name, account string, slots int, connected bool) uuid.UUID {
	e.t.Helper()
	body := map[string]any{
		"name": name, "enabled": true, "read_access": true,
		"capacity": []map[string]any{{"agent_type": "claude", "slots": slots}},
	}
	id := decode[gen.RunnerWithToken](e.t, e.do(http.MethodPost, "/runners", body), http.StatusCreated).Runner.Id
	e.exec("UPDATE runners SET last_seen_at = $1, agent_types = '{claude}' WHERE id = $2", e.clock.Now(), id)
	e.putAccount(id, "claude", account)
	// The scheduler parks an account whose billing is unknown.
	e.exec("UPDATE provider_accounts SET billing = 'subscription' WHERE name = $1", account)
	if connected {
		e.hub.connect(id)
	}
	return id
}

func (e *schedEnv) tick() {
	e.t.Helper()
	if err := e.svc.Tick(e.t.Context()); err != nil {
		e.t.Fatalf("Tick: %v", err)
	}
	e.startedFrames()
}

// Keep the full start history for lease lookups, but report each start only once.
func (e *schedEnv) startedFrames() {
	e.t.Helper()
	e.hub.mu.Lock()
	starts := slices.Clone(e.hub.starts[e.nextStart:])
	e.nextStart = len(e.hub.starts)
	e.hub.mu.Unlock()
	for _, s := range starts {
		if err := e.svc.Reports().RunStarted(e.t.Context(), s.RunID, s.Lease); err != nil {
			e.t.Fatalf("RunStarted: %v", err)
		}
	}
}

// leaseOfRun is the lease the runner of a run holds: the one of its start frame.
func (e *schedEnv) leaseOfRun(run uuid.UUID) int64 {
	e.t.Helper()
	e.hub.mu.Lock()
	for _, s := range e.hub.starts {
		if s.RunID == run {
			e.hub.mu.Unlock()
			return s.Lease
		}
	}
	e.hub.mu.Unlock()
	var lease int64
	err := e.pool.QueryRow(e.t.Context(), `SELECT t.lease FROM runs r JOIN sessions s ON s.id = r.session_id JOIN tasks t ON t.id = s.task_id WHERE r.id = $1`, run).Scan(&lease)
	if err != nil {
		return 0 // An unknown run: any lease will do.
	}
	return lease
}

// leaseOfCheck is the lease of the task of a check, as the check frame carries it.
func (e *schedEnv) leaseOfCheck(check uuid.UUID) int64 {
	e.t.Helper()
	var lease int64
	if err := e.pool.QueryRow(e.t.Context(), `SELECT t.lease FROM checks c JOIN tasks t ON t.id = c.task_id WHERE c.id = $1`, check).Scan(&lease); err != nil {
		return 0 // An unknown check: any lease will do.
	}
	return lease
}

// checkFinished sends the check_finished frame of a check with the lease it was sent with.
func (e *schedEnv) checkFinished(check uuid.UUID, outcome, detail string) error {
	e.t.Helper()
	return e.svc.Reports().CheckFinished(e.t.Context(), check, e.leaseOfCheck(check), outcome, detail, false, nil)
}

// taskOfPriority creates a task of the person with a priority.
func (e *schedEnv) taskOfPriority(project uuid.UUID, title, priority string) gen.Task {
	e.t.Helper()
	return decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project, "title": title, "priority": priority}), http.StatusCreated)
}

// oldestFirst sets the creation times of the tasks a minute apart, the first
// one the oldest. The times of the database do not follow the order of the
// inserts when its clock steps back.
func (e *schedEnv) oldestFirst(tasks ...gen.Task) {
	e.t.Helper()
	ids := make([]uuid.UUID, 0, len(tasks))
	for _, task := range tasks {
		ids = append(ids, task.Id)
	}
	e.exec(`UPDATE tasks SET created_at = now() - make_interval(mins => cardinality($1::uuid[]) - o.n::int)
		FROM unnest($1::uuid[]) WITH ORDINALITY AS o(id, n) WHERE tasks.id = o.id`, ids)
}

func (e *schedEnv) state(id uuid.UUID) (string, string) {
	e.t.Helper()
	task := e.getTask(id)
	status := ""
	if task.StepStatus != nil {
		status = string(*task.StepStatus)
	}
	return string(task.State), status
}

func has(list []int64, n int64) bool { return slices.Contains(list, n) }

func TestStartedFramesReportsEachRunOnce(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	dispatch := func() uuid.UUID {
		t.Helper()
		task := e.started(project.Id)
		if err := e.svc.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}
		return e.hub.startOf(t, task.Id).RunID
	}
	report := func(want ...uuid.UUID) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		stream := e.bus.Subscribe(ctx)
		e.startedFrames()
		var got []uuid.UUID
		for {
			select {
			case event := <-stream:
				if event.Kind == events.KindRun {
					got = append(got, event.ID)
				}
			default:
				if !slices.Equal(got, want) {
					t.Fatalf("run events = %v, want %v", got, want)
				}
				return
			}
		}
	}
	report(dispatch())
	report()
	report(dispatch())
}
