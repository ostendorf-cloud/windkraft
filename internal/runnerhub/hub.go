// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// Defaults of the connection.
const (
	// DefaultHeartbeatInterval is the interval the welcome tells the runner.
	DefaultHeartbeatInterval = 15 * time.Second
	// DefaultHeartbeatTimeout is how long a connection may be silent: the
	// contract disconnects a runner without a heartbeat for 45 seconds.
	DefaultHeartbeatTimeout = 45 * time.Second
	// DefaultFrameTimeout bounds the handling of one frame.
	DefaultFrameTimeout = 2 * time.Minute
	// maxAcked bounds the memory of acknowledged runs.
	maxAcked = 50000
	// DefaultRetention is how long a recording is kept.
	DefaultRetention = 30 * 24 * time.Hour
	// DefaultUsageRetention is how long the single requests of a run are kept.
	DefaultUsageRetention = 365 * 24 * time.Hour

	// helloTimeout is how long a runner may take to send its hello. It dials
	// first and may need half a minute to build the hello.
	helloTimeout     = 60 * time.Second
	writeTimeout     = 10 * time.Second
	sendQueue        = 256
	runEventInterval = time.Second
	// failedAuthLimit is how many failed token checks one client address may
	// make per minute.
	failedAuthLimit = 10
	// pageOfExpired is how many recordings the retention job deletes per round.
	pageOfExpired = 100
)

// Clock is the time of the hub. Tests replace it.
type Clock interface {
	Now() time.Time
	// AfterFunc calls f after d unless the returned function stops it first.
	AfterFunc(d time.Duration, f func()) (stop func() bool)
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now().UTC() }

func (realClock) AfterFunc(d time.Duration, f func()) func() bool {
	return time.AfterFunc(d, f).Stop
}

// Options are the inputs of a Hub.
type Options struct {
	Pool    *pgxpool.Pool
	Reports engine.Reports
	Store   *Store
	// Bus gets the events of runners and runs. The default drops them.
	Bus    events.Bus
	Logger *slog.Logger
	Clock  Clock
	// HeartbeatInterval and HeartbeatTimeout default to 15 and 45 seconds.
	HeartbeatInterval time.Duration
	HeartbeatTimeout  time.Duration
	// Retention is how long a recording is kept. The default is 30 days.
	Retention time.Duration
	// UsageRetention is how long the single requests of runs are kept. The
	// sums at the runs stay. The default is 365 days.
	UsageRetention time.Duration
	// FailedAuth limits failed token checks per client address. The default
	// allows 10 a minute.
	FailedAuth *auth.Limiter
	// ClientIPHeader is the header of a trusted proxy, like the setting of the same name.
	ClientIPHeader string
	// Shutdown is closed when the server begins to shut down. Connections end then.
	Shutdown <-chan struct{}
	// FrameHandled is called after a frame of a runner was handled and the
	// watchdog was armed again. It is a hook for tests and may be nil.
	FrameHandled func(runnerID uuid.UUID)
	// FrameTimeout bounds the handling of one frame, the call to the engine
	// included. The default is 2 minutes. At the end the connection closes with
	// an internal error and the runner sends the frame again.
	FrameTimeout time.Duration
}

// Hub holds the connections of the runners.
type Hub struct {
	comparisons  sync.Map // task ID to *comparison, owned by one connection
	pool         *pgxpool.Pool
	q            *sqlcgen.Queries
	reports      engine.Reports
	store        *Store
	bus          events.Bus
	log          *slog.Logger
	clock        Clock
	interval     time.Duration
	timeout      time.Duration
	retention    time.Duration
	usageKeep    time.Duration
	usage        *usagestore.Store
	failedAuth   *auth.Limiter
	hosts        Hosts
	ipHeader     string
	shutdown     <-chan struct{}
	handled      func(uuid.UUID)
	frameTimeout time.Duration

	// conns2 counts the connection handlers that run, for Wait.
	conns2 sync.WaitGroup

	mu    sync.Mutex
	conns map[uuid.UUID]*conn
	// acked holds the runs whose finished frame the hub acknowledged. Output of
	// such a run is dropped.
	acked map[uuid.UUID]struct{}
	// locks order the arrival and the departure of the connections of a runner.
	locks map[uuid.UUID]*sync.Mutex
	// cleanups are the clean-ups a runner has not confirmed, per runner.
	cleanups map[uuid.UUID]map[uuid.UUID]cleanupRef
	// metrics is the latest sample of each connected runner.
	metrics map[uuid.UUID]RunnerMetrics
	// refused counts the refused runs per runner, in this process.
	refused map[uuid.UUID]refusedCount
	// signIns holds the sign-ins started from the app and the sign-in state runners reported. The
	// API runs as one pod, so memory is the right place: a link or a code never reaches the database.
	signIns signInStore
}

var _ engine.Hub = (*Hub)(nil)

// New builds a Hub.
func New(o Options) (*Hub, error) {
	if o.Pool == nil || o.Reports == nil || o.Store == nil {
		return nil, errors.New("runnerhub: Pool, Reports and Store are required")
	}
	h := &Hub{
		pool: o.Pool, q: sqlcgen.New(o.Pool), reports: o.Reports, store: o.Store, bus: o.Bus,
		log: o.Logger, clock: o.Clock, interval: o.HeartbeatInterval, timeout: o.HeartbeatTimeout,
		retention: o.Retention, usageKeep: o.UsageRetention, usage: usagestore.New(o.Pool), failedAuth: o.FailedAuth, ipHeader: o.ClientIPHeader, shutdown: o.Shutdown,
		handled: o.FrameHandled, frameTimeout: o.FrameTimeout, acked: map[uuid.UUID]struct{}{}, locks: map[uuid.UUID]*sync.Mutex{}, conns: map[uuid.UUID]*conn{}, cleanups: map[uuid.UUID]map[uuid.UUID]cleanupRef{}, metrics: map[uuid.UUID]RunnerMetrics{},
	}
	h.signIns.init()
	if h.bus == nil {
		h.bus = events.Discard{}
	}
	if h.log == nil {
		h.log = slog.New(slog.DiscardHandler)
	}
	if h.clock == nil {
		h.clock = realClock{}
	}
	if h.interval <= 0 {
		h.interval = DefaultHeartbeatInterval
	}
	if h.timeout <= 0 {
		h.timeout = DefaultHeartbeatTimeout
	}
	if h.frameTimeout <= 0 {
		h.frameTimeout = DefaultFrameTimeout
	}
	if h.retention <= 0 {
		h.retention = DefaultRetention
	}
	if h.usageKeep <= 0 {
		h.usageKeep = DefaultUsageRetention
	}
	if h.failedAuth == nil {
		h.failedAuth = auth.NewLimiter(failedAuthLimit, time.Minute, h.clock.Now)
	}
	return h, nil
}

// Hosts serves the connections of the services on hosts. The token tells a host from a runner.
type Hosts interface {
	ServeHost(ctx context.Context, hostID uuid.UUID, tokenHash []byte, ws *websocket.Conn)
}

// SetHosts sets who serves the connection of a host. Call it before the hub serves. Without it
// the token of a host is refused.
func (h *Hub) SetHosts(s Hosts) { h.hosts = s }

// FailedAuth is the limiter of failed token checks per client address.
func (h *Hub) FailedAuth() *auth.Limiter { return h.failedAuth }

// OriginPatterns turns the allowed origins into the host patterns of the
// websocket library.
func OriginPatterns(origins []string) []string {
	var out []string
	for _, o := range origins {
		if u, err := url.Parse(o); err == nil && u.Host != "" {
			out = append(out, u.Host)
		}
	}
	return out
}

// Connected lists the runners with a live connection whose hello was compared.
func (h *Hub) Connected() []engine.ConnectedRunner {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]engine.ConnectedRunner, 0, len(h.conns))
	for id, c := range h.conns {
		if !c.ready.Load() {
			continue
		}
		out = append(out, engine.ConnectedRunner{
			ConnectionID: c.connectionID, ID: id, AgentTypes: append([]string(nil), c.agentTypes...), Accounts: c.accounts, ChecksCleanup: c.checksCleanup,
			ReportsRepositories: c.reportsRepositories, Repositories: slices.Clone(c.repositories),
		})
	}
	return out
}

func (h *Hub) conn(id uuid.UUID) *conn {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.conns[id]
}

// runnerLock returns the lock that orders "a connection of this runner
// arrives" and "a connection of this runner leaves", so the engine hears about
// them in the order they happened.
func (h *Hub) runnerLock(id uuid.UUID) *sync.Mutex {
	h.mu.Lock()
	defer h.mu.Unlock()
	l, ok := h.locks[id]
	if !ok {
		l = &sync.Mutex{}
		h.locks[id] = l
	}
	return l
}

// Wait blocks until every connection handler has returned, or until ctx ends.
// Call it after the servers stopped, so no new connection arrives, and before
// the database pool closes.
func (h *Hub) Wait(ctx context.Context) {
	done := make(chan struct{})
	go func() { h.conns2.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// Drop ends the live connection of a runner at once, for example after the
// runner was disabled, deleted or got a new token. The runner reconnects and
// is refused if it may not connect any more. The connection also ends by
// itself at the next heartbeat.
func (h *Hub) Drop(runnerID uuid.UUID) {
	if c := h.conn(runnerID); c != nil {
		c.fail(websocket.StatusPolicyViolation, "the runner was changed")
	}
}

// sendJSON queues a frame for a runner. engine.ErrRunnerGone without a live
// connection. A frame that cannot be encoded is another error.
func (h *Hub) sendJSON(runnerID uuid.UUID, frame any) error {
	c := h.conn(runnerID)
	if c == nil {
		return engine.ErrRunnerGone
	}
	return c.sendJSON(frame)
}

// CanPublish reports whether the current connection supports runner publication.
func (h *Hub) CanPublish(id uuid.UUID) bool {
	c := h.conn(id)
	return c != nil && c.ready.Load() && c.publication
}

// StartRun sends a start frame after reconciliation.
func (h *Hub) StartRun(_ context.Context, runnerID uuid.UUID, s engine.RunStart) error {
	c := h.conn(runnerID)
	if c == nil || !c.ready.Load() || c.lost[s.RunID] {
		return engine.ErrRunnerGone
	}
	// A runner that cannot use further accounts would run this one on the default login.
	if ((s.AgentType == wire.Publication || s.PrepareRebase || s.PublicationHelper) && !c.publication) || (s.Login != "" && !c.accounts) {
		return errRunnerOutdated
	}
	var readonly []wire.ReadonlyRepository
	for _, r := range s.ReadonlyRepositories {
		readonly = append(readonly, wire.ReadonlyRepository{RepositoryURL: r.URL, DefaultBranch: r.DefaultBranch})
	}
	var indexed []wire.IndexRepository
	for _, r := range s.IndexRepositories {
		indexed = append(indexed, wire.IndexRepository{RepositoryURL: r.URL, Commit: r.Commit})
	}
	return c.sendJSON(wire.Start{
		CommandOutputChars: s.CommandOutputChars, RunWarningTokens: s.RunWarningTokens, RunStopTokens: s.RunStopTokens, TaskLimitTokens: s.TaskLimitTokens,
		Type: wire.TypeStart, RunID: s.RunID, Lease: s.Lease, SessionID: s.SessionID, TaskID: s.TaskID, TaskNumber: s.TaskNumber, Branch: s.Branch, BranchPushed: s.BranchPushed, PendingPushCommit: s.PendingPushCommit,
		InitiativeID:      scratchKey(s),
		PublicationHelper: s.PublicationHelper, PictureHelper: s.PictureHelper, PrepareRebase: s.PrepareRebase, StepKey: s.StepKey, Resume: s.Resume, Push: s.Push, PushRule: pushRule(s.PushRule), RepositoryURL: s.RepositoryURL, DefaultBranch: s.DefaultBranch,
		AgentType: gen.AgentType(s.AgentType), Model: s.Model, Thinking: s.Thinking, Account: s.Account, Login: s.Login, Brief: s.Brief, Sections: s.Sections,
		TimeoutSecs: int64(s.TimeoutSeconds), Cols: s.Cols, Rows: s.Rows,
		ReadonlyRepositories: readonly, ReadToken: s.ReadToken, IndexRepositories: indexed,
	})
}

// StopRun sends a stop frame. Without a connection there is nothing to send:
// the runner lists its runs in the next hello and the engine decides then.
func (h *Hub) StopRun(_ context.Context, runnerID, runID uuid.UUID) error {
	// A runner without a live connection is reported: the stop reaches nobody
	// and the engine must tell the person.
	return h.sendJSON(runnerID, wire.Stop{Type: wire.TypeStop, RunID: runID})
}

// StartCheck sends a check frame.
func (h *Hub) StartCheck(_ context.Context, runnerID uuid.UUID, c engine.CheckStart) error {
	return h.sendJSON(runnerID, checkFrame(c))
}

// pushRule maps the rule of a project to the frame. The lists are never null.
func pushRule(r gen.PushRule) wire.PushRule {
	paths := r.BlockedPaths
	if paths == nil {
		paths = []string{}
	}
	return wire.PushRule{RequireSignoff: r.RequireSignoff, RequireSignature: r.RequireSignature, BlockedPaths: paths}
}

func checkFrame(c engine.CheckStart) wire.Check {
	return wire.Check{
		Type: wire.TypeCheck, CheckID: c.CheckID, TaskID: c.TaskID, Lease: c.Lease, Action: gen.CheckAction(c.Action),
		RepositoryURL: c.RepositoryURL, PullRequestURL: c.PullRequestURL, TimeoutSecs: int64(c.TimeoutSeconds),
	}
}

// CancelCheck sends a check_cancel frame.
func (h *Hub) CancelCheck(_ context.Context, runnerID, checkID uuid.UUID) error {
	if err := h.sendJSON(runnerID, wire.CheckCancel{Type: wire.TypeCheckCancel, CheckID: checkID}); err != nil && !errors.Is(err, engine.ErrRunnerGone) {
		return err
	}
	return nil
}

// Cleanup asks a runner to remove the workspace of a task. The hub remembers
// the request and sends it again after every reconnect, until the runner
// confirmed it. The engine has it left out while the task is open and the runner
// has it bound or keeps its workspace.
func (h *Hub) Cleanup(_ context.Context, runnerID, taskID uuid.UUID, taskNumber int64, branch string) error {
	return h.cleanup(runnerID, taskID, cleanupRef{number: taskNumber, branch: branch})
}

// CleanupIfPushed is Cleanup for a workspace the runner removes only when it
// holds no work the remote lacks. A runner that cannot check gets no frame.
func (h *Hub) CleanupIfPushed(_ context.Context, runnerID, taskID uuid.UUID, taskNumber int64, branch string) error {
	return h.cleanup(runnerID, taskID, cleanupRef{number: taskNumber, branch: branch, keepUnpushed: true})
}

func (h *Hub) cleanup(runnerID, taskID uuid.UUID, ref cleanupRef) error {
	h.mu.Lock()
	if h.cleanups[runnerID] == nil {
		h.cleanups[runnerID] = map[uuid.UUID]cleanupRef{}
	}
	h.cleanups[runnerID][taskID] = ref
	h.mu.Unlock()
	c := h.conn(runnerID)
	if c == nil {
		return nil
	}
	if err := c.sendCleanup(taskID, ref); err != nil && !errors.Is(err, engine.ErrRunnerGone) {
		return err
	}
	return nil
}

// sendCleanup sends a clean-up. A runner that cannot check a workspace would
// remove it whatever it holds, so it gets no clean-up that asks for the check.
func (c *conn) sendCleanup(taskID uuid.UUID, ref cleanupRef) error {
	if ref.keepUnpushed && !c.checksCleanup {
		return nil
	}
	return c.sendJSON(ref.frame(taskID))
}

// cleanupRef is a clean-up the hub keeps until the runner confirmed it. It
// sends it again after every reconnect on which the engine does not skip it.
type cleanupRef struct {
	number       int64
	branch       string
	keepUnpushed bool
}

func (c cleanupRef) frame(taskID uuid.UUID) wire.Cleanup {
	return wire.Cleanup{Type: wire.TypeCleanup, TaskID: taskID, TaskNumber: c.number, Branch: c.branch, KeepUnpushed: c.keepUnpushed}
}

func (h *Hub) cleanupDone(runnerID, taskID uuid.UUID, kept bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// A runner that kept the workspace answered the check. A clean-up without one,
	// asked for meanwhile, is still open.
	if kept && !h.cleanups[runnerID][taskID].keepUnpushed {
		return
	}
	delete(h.cleanups[runnerID], taskID)
	if len(h.cleanups[runnerID]) == 0 {
		delete(h.cleanups, runnerID)
	}
}

// RunRetention deletes the recordings and the usage requests whose time has come, now and then every
// interval, until ctx ends.
func (h *Hub) RunRetention(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := h.ExpireRecordings(ctx); err != nil && ctx.Err() == nil {
			h.log.ErrorContext(ctx, "deleting expired recordings failed", "error", err)
		}
		if err := h.ExpireUsage(ctx); err != nil && ctx.Err() == nil {
			h.log.ErrorContext(ctx, "deleting expired usage requests failed", "error", err)
		}
		if err := h.PruneCleanups(ctx); err != nil && ctx.Err() == nil {
			h.log.ErrorContext(ctx, "pruning the pending clean-ups failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// ExpireUsage deletes the single requests of runs that are older than the
// retention. The sums at the runs stay.
func (h *Hub) ExpireUsage(ctx context.Context) error {
	if _, err := h.usage.Expire(ctx, h.clock.Now().Add(-h.usageKeep)); err != nil {
		return fmt.Errorf("expire usage: %w", err)
	}
	return nil
}

// ExpireRecordings deletes every recording past its expiry.
func (h *Hub) ExpireRecordings(ctx context.Context) error {
	for {
		rows, err := h.q.ListExpiredRecordings(ctx, sqlcgen.ListExpiredRecordingsParams{Now: h.clock.Now(), PageSize: pageOfExpired})
		if err != nil {
			return fmt.Errorf("list expired recordings: %w", err)
		}
		for _, r := range rows {
			if err := h.store.Delete(r.RunID); err != nil {
				return err
			}
			if err := h.q.DeleteRecording(ctx, r.RunID); err != nil {
				return fmt.Errorf("delete the recording row: %w", err)
			}
		}
		if len(rows) < pageOfExpired {
			return nil
		}
	}
}

// PruneCleanups forgets the pending clean-ups of runners that no longer exist.
func (h *Hub) PruneCleanups(ctx context.Context) error {
	h.mu.Lock()
	seen := make(map[uuid.UUID]struct{}, len(h.cleanups)+len(h.locks))
	for id := range h.cleanups {
		seen[id] = struct{}{}
	}
	for id := range h.locks {
		seen[id] = struct{}{}
	}
	h.mu.Unlock()
	ids := make([]uuid.UUID, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	existing, err := h.q.ExistingRunnerIDs(ctx, ids)
	if err != nil {
		return fmt.Errorf("look up runners: %w", err)
	}
	alive := make(map[uuid.UUID]bool, len(existing))
	for _, id := range existing {
		alive[id] = true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range ids {
		if alive[id] {
			continue
		}
		delete(h.cleanups, id)
		// A runner that is gone has no connection. Its lock goes unless a late
		// connection holds it.
		if l, ok := h.locks[id]; ok && h.conns[id] == nil && l.TryLock() {
			delete(h.locks, id)
			l.Unlock()
		}
	}
	return nil
}

func (h *Hub) markAcked(id uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.acked) >= maxAcked {
		clear(h.acked) // A run that ended long ago sends no more output anyway.
	}
	h.acked[id] = struct{}{}
}

func (h *Hub) isAcked(id uuid.UUID) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.acked[id]
	return ok
}

// hasLiveWork reports whether a runner has runs in state starting or running
// or checks that wait for its answer.
func (h *Hub) hasLiveWork(ctx context.Context, runnerID uuid.UUID) bool {
	n, err := h.q.CountLiveWorkOfRunner(ctx, runnerID)
	return err != nil || n > 0 // On a fault the runner may connect.
}

// TrackedRunners is the number of runners the hub keeps a lock for.
func (h *Hub) TrackedRunners() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.locks)
}

// PendingCleanups is the number of clean-ups no runner confirmed yet.
func (h *Hub) PendingCleanups() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, m := range h.cleanups {
		n += len(m)
	}
	return n
}

func (h *Hub) publish(kind events.Kind, id uuid.UUID, taskID *uuid.UUID) {
	h.bus.Publish(events.Event{Kind: kind, ID: id, TaskID: taskID})
}

// scratchKey is the ID the runner names the scratch directory of a run with. A
// turn of the orchestrator has the ID of its turn. The sorting of a message has
// the ID of its message, a run of an opinion round the ID of its job and the run of a usage
// review the ID of the review, which the runner treats the same way: it holds no task, no repository and no branch.
func scratchKey(s engine.RunStart) uuid.UUID {
	if s.TurnID != uuid.Nil {
		return s.TurnID
	}
	if s.OpinionJobID != uuid.Nil {
		return s.OpinionJobID
	}
	if s.UsageReviewID != uuid.Nil {
		return s.UsageReviewID
	}
	return s.InitiativeID
}
