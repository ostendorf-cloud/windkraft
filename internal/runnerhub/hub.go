// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// Defaults of the connection.
const (
	// DefaultHeartbeatInterval is the interval the welcome tells the runner.
	DefaultHeartbeatInterval = 15 * time.Second
	// DefaultHeartbeatTimeout is how long a connection may be silent: the
	// contract disconnects a runner without a heartbeat for 45 seconds.
	DefaultHeartbeatTimeout = 45 * time.Second
	// DefaultRetention is how long a recording is kept.
	DefaultRetention = 30 * 24 * time.Hour

	helloTimeout     = 10 * time.Second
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
	// FailedAuth limits failed token checks per client address. The default
	// allows 10 a minute.
	FailedAuth *auth.Limiter
	// ClientIPHeader is the header of a trusted proxy, like the setting of the same name.
	ClientIPHeader string
	// Shutdown is closed when the server begins to shut down. Connections end then.
	Shutdown <-chan struct{}
}

// Hub holds the connections of the runners.
type Hub struct {
	pool       *pgxpool.Pool
	q          *sqlcgen.Queries
	reports    engine.Reports
	store      *Store
	bus        events.Bus
	log        *slog.Logger
	clock      Clock
	interval   time.Duration
	timeout    time.Duration
	retention  time.Duration
	failedAuth *auth.Limiter
	ipHeader   string
	shutdown   <-chan struct{}

	mu    sync.Mutex
	conns map[uuid.UUID]*conn
	// cleanups are the clean-ups a runner has not confirmed, per runner.
	cleanups map[uuid.UUID]map[uuid.UUID]int64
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
		retention: o.Retention, failedAuth: o.FailedAuth, ipHeader: o.ClientIPHeader, shutdown: o.Shutdown,
		conns: map[uuid.UUID]*conn{}, cleanups: map[uuid.UUID]map[uuid.UUID]int64{},
	}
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
	if h.retention <= 0 {
		h.retention = DefaultRetention
	}
	if h.failedAuth == nil {
		h.failedAuth = auth.NewLimiter(failedAuthLimit, time.Minute, h.clock.Now)
	}
	return h, nil
}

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

// Connected lists the runners with a live connection.
func (h *Hub) Connected() []engine.ConnectedRunner {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]engine.ConnectedRunner, 0, len(h.conns))
	for id, c := range h.conns {
		out = append(out, engine.ConnectedRunner{ID: id, AgentTypes: append([]string(nil), c.agentTypes...)})
	}
	return out
}

func (h *Hub) conn(id uuid.UUID) *conn {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.conns[id]
}

// sendJSON queues a frame for a runner. ErrRunnerGone without a connection.
func (h *Hub) sendJSON(runnerID uuid.UUID, frame any) error {
	c := h.conn(runnerID)
	if c == nil {
		return engine.ErrRunnerGone
	}
	if err := c.sendJSON(frame); err != nil {
		return fmt.Errorf("%w: %w", engine.ErrRunnerGone, err)
	}
	return nil
}

// StartRun sends a start frame.
func (h *Hub) StartRun(_ context.Context, runnerID uuid.UUID, s engine.RunStart) error {
	args := s.Arguments
	if args == nil {
		args = []string{}
	}
	return h.sendJSON(runnerID, wire.Start{
		Type: wire.TypeStart, RunID: s.RunID, SessionID: s.SessionID, TaskID: s.TaskID, TaskNumber: s.TaskNumber,
		StepKey: s.StepKey, Resume: s.Resume, RepositoryURL: s.RepositoryURL, DefaultBranch: s.DefaultBranch,
		AgentType: gen.AgentType(s.AgentType), Model: s.Model, Arguments: args, Brief: s.Brief,
		TimeoutSecs: int64(s.TimeoutSeconds), Cols: s.Cols, Rows: s.Rows,
	})
}

// StopRun sends a stop frame. Without a connection there is nothing to send:
// the runner lists its runs in the next hello and the engine decides then.
func (h *Hub) StopRun(_ context.Context, runnerID, runID uuid.UUID) error {
	if err := h.sendJSON(runnerID, wire.Stop{Type: wire.TypeStop, RunID: runID}); err != nil && !errors.Is(err, engine.ErrRunnerGone) {
		return err
	}
	return nil
}

// StartCheck sends a check frame.
func (h *Hub) StartCheck(_ context.Context, runnerID uuid.UUID, c engine.CheckStart) error {
	return h.sendJSON(runnerID, checkFrame(c))
}

func checkFrame(c engine.CheckStart) wire.Check {
	return wire.Check{
		Type: wire.TypeCheck, CheckID: c.CheckID, TaskID: c.TaskID, Action: gen.CheckAction(c.Action),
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
// confirmed it.
func (h *Hub) Cleanup(_ context.Context, runnerID, taskID uuid.UUID, taskNumber int64) error {
	h.mu.Lock()
	if h.cleanups[runnerID] == nil {
		h.cleanups[runnerID] = map[uuid.UUID]int64{}
	}
	h.cleanups[runnerID][taskID] = taskNumber
	h.mu.Unlock()
	if err := h.sendJSON(runnerID, wire.Cleanup{Type: wire.TypeCleanup, TaskID: taskID, TaskNumber: taskNumber}); err != nil && !errors.Is(err, engine.ErrRunnerGone) {
		return err
	}
	return nil
}

func (h *Hub) cleanupDone(runnerID, taskID uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.cleanups[runnerID], taskID)
	if len(h.cleanups[runnerID]) == 0 {
		delete(h.cleanups, runnerID)
	}
}

// RunRetention deletes the recordings whose time has come, now and then every
// interval, until ctx ends.
func (h *Hub) RunRetention(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := h.ExpireRecordings(ctx); err != nil && ctx.Err() == nil {
			h.log.ErrorContext(ctx, "deleting expired recordings failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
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

func (h *Hub) publish(kind events.Kind, id uuid.UUID, taskID *uuid.UUID) {
	h.bus.Publish(events.Event{Kind: kind, ID: id, TaskID: taskID})
}
