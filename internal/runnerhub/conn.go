// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/secrets"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// runStateRefresh is how long the state of a run stays in the memory of a
// connection before the next frame of the run looks it up again.
const runStateRefresh = 5 * time.Second

type outFrame struct {
	typ  websocket.MessageType
	data []byte
}

// owned is what a connection knows about a run of its runner.
type owned struct {
	// taskID is nil for a run without a task.
	taskID  *uuid.UUID
	checked time.Time
	// done is set when the engine took the finished frame of the run.
	done bool
}

// conn is the connection of one runner. The handler goroutine reads. One
// writer goroutine writes. Everything else only queues frames.
type conn struct {
	connectionID uuid.UUID
	h            *Hub
	runnerID     uuid.UUID
	name         string
	tokenHash    []byte
	ws           *websocket.Conn
	ctx          context.Context
	cancel       context.CancelFunc
	// hctx is the context of the frame being handled. It ends after the frame
	// timeout, so a stuck engine call ends the connection and the runner sends
	// the frame again.
	hctx context.Context
	out  chan outFrame

	agentTypes []string
	// reportsSignIn is set once the runner sent a sign_in_status. Only such a runner gets sign_in frames.
	reportsSignIn atomic.Bool
	// ready is set once the engine compared the hello. Only then is the
	// connection used for runs.
	ready atomic.Bool
	// lost are the runs the comparison lost. It is written before ready is set.
	lost map[uuid.UUID]bool

	closeOnce sync.Once
	closing   atomic.Bool
	// Only the handler goroutine uses the fields below.
	runs      map[uuid.UUID]owned
	flushedAt map[uuid.UUID]time.Time
	dirty     map[uuid.UUID]bool
	wdStop    func() bool
	// sampledAt is when the handler last stored a sample of the host.
	sampledAt time.Time
	// accounts tells that the runner can use further accounts. It is set from the hello, before
	// the connection is visible.
	accounts bool
	// checksCleanup tells that the runner checks a workspace before it removes it. It is
	// set like accounts.
	checksCleanup bool
	publication   bool
	preReview     bool
	// reportsRepositories and repositories are the list of the runner, set like accounts.
	reportsRepositories bool
	repositories        []string
	// accountsMu guards sentAccounts, the list of the last accounts frame.
	accountsMu   sync.Mutex
	sentAccounts []wire.AccountRef
	// lastLimits is the values of the limits last reported per agent type, as JSON.
	lastLimits map[string]string
	// checkLimited tells that the database may hold a waiting check of this
	// runner: it is unknown until the first heartbeat cleared the old ones.
	checkLimited bool
}

// ServeConnect answers the websocket of a runner. The router mounts it for
// GET /v1/runner/connect without the session check and the Origin rule.
func (h *Hub) ServeConnect() http.Handler {
	return http.HandlerFunc(h.serveConnect)
}

func (h *Hub) serveConnect(w http.ResponseWriter, r *http.Request) {
	id, err := h.identityFor(r)
	if err != nil {
		var pe *problem.Error
		switch {
		case errors.As(err, &pe):
			problem.Write(w, r, err)
		case errors.Is(err, auth.ErrUnauthenticated):
			problem.Write(w, r, &problem.Error{Code: gen.Unauthenticated, Title: "A valid runner token is required"})
		default:
			if !problem.Write(w, r, problem.ErrInternal.WithCause(err)) {
				h.log.ErrorContext(r.Context(), "runner authentication failed", "error", err)
			}
		}
		return
	}

	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return // Accept has answered.
	}
	ws.SetReadLimit(wire.MaxTextFrame)
	if id.Host {
		h.serveHost(r.Context(), id.ID, id.TokenHash, ws)
		return
	}
	// A paused runner may reconnect during setup to confirm its programs. Scheduling still requires enabled.
	if !id.Enabled && !id.SettingUp && !h.hasLiveWork(r.Context(), id.ID) {
		// A disabled runner takes no new work. One that still has runs or checks
		// may stay to report them.
		_ = ws.Close(websocket.StatusCode(wire.CloseDisabled), "the runner is disabled")
		return
	}

	h.conns2.Add(1)
	defer h.conns2.Done()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	c := &conn{
		connectionID: uuid.New(), h: h, runnerID: id.ID, name: id.Name, tokenHash: id.TokenHash, ws: ws, ctx: ctx, hctx: ctx, cancel: cancel, out: make(chan outFrame, sendQueue),
		runs: map[uuid.UUID]owned{}, flushedAt: map[uuid.UUID]time.Time{}, dirty: map[uuid.UUID]bool{}, lastLimits: map[string]string{}, checkLimited: true,
	}
	c.serve(ctx)
}

// serveHost hands the connection of a host on. It counts as a connection of the hub: it ends at
// a shutdown and Wait waits for it.
func (h *Hub) serveHost(ctx context.Context, hostID uuid.UUID, tokenHash []byte, ws *websocket.Conn) {
	h.conns2.Add(1)
	defer h.conns2.Done()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-h.shutdown:
			_ = ws.Close(websocket.StatusGoingAway, "the server is shutting down")
		case <-ctx.Done():
		}
	}()
	h.hosts.ServeHost(ctx, hostID, tokenHash, ws)
}

// fail closes the connection with a code from any goroutine. The first call
// wins. The close frame goes out before the context ends, because a read that
// is cut by its context closes the socket without a code.
func (c *conn) fail(code websocket.StatusCode, reason string) {
	c.closeOnce.Do(func() {
		c.closing.Store(true)
		go func() {
			_ = c.ws.Close(code, reason)
			c.cancel()
		}()
	})
}

// closeNow is fail for the reading goroutine, which can wait for the answer itself.
func (c *conn) closeNow(code websocket.StatusCode, reason string) {
	c.closeOnce.Do(func() {
		c.closing.Store(true)
		_ = c.ws.Close(code, reason)
		c.cancel()
	})
}

// dropped closes a connection that cannot be written to or that is silent.
func (c *conn) dropped() {
	c.closeOnce.Do(func() {
		c.closing.Store(true)
		_ = c.ws.CloseNow()
		c.cancel()
	})
}

// sendJSON queues a frame. A frame that cannot be encoded is an error of its
// own. A connection that is closing or whose queue is full is
// engine.ErrRunnerGone.
func (c *conn) sendJSON(frame any) error {
	data, err := wire.Marshal(frame)
	if err != nil {
		return fmt.Errorf("encode the frame: %w", err)
	}
	return c.enqueue(outFrame{typ: websocket.MessageText, data: data})
}

func (c *conn) enqueue(f outFrame) error {
	if c.closing.Load() {
		return fmt.Errorf("%w: the connection is closing", engine.ErrRunnerGone)
	}
	select {
	case c.out <- f:
		return nil
	default:
		// A runner that does not read: end the connection, it reconnects.
		c.dropped()
		return fmt.Errorf("%w: the send queue is full", engine.ErrRunnerGone)
	}
}

func (c *conn) writer(ctx context.Context, done chan<- struct{}) {
	defer close(done)
	for {
		select {
		case <-ctx.Done():
			return
		case f := <-c.out:
			wctx, cancel := context.WithTimeout(ctx, writeTimeout)
			err := c.ws.Write(wctx, f.typ, f.data)
			cancel()
			if err != nil {
				c.dropped()
				return
			}
		}
	}
}

// watchdog ends the connection when it is not disarmed or armed again within d.
func (c *conn) watchdog(d time.Duration) {
	c.disarm()
	c.wdStop = c.h.clock.AfterFunc(d, func() { c.dropped() })
}

// disarm stops the watchdog. The reading goroutine does it while it handles a
// frame, so a slow engine never looks like a silent runner.
func (c *conn) disarm() {
	if c.wdStop != nil {
		c.wdStop()
		c.wdStop = nil
	}
}

func (c *conn) readFrame() (websocket.MessageType, []byte, error) {
	return c.ws.Read(c.ctx)
}

func (c *conn) serve(ctx context.Context) {
	h := c.h
	c.watchdog(helloTimeout)
	defer c.disarm()

	hello, ok := c.readHello()
	if !ok {
		return
	}
	c.disarm()
	c.agentTypes = hello.AgentTypes
	c.accounts = hello.Accounts
	c.publication = hello.Publication
	c.preReview = hello.PreReview
	c.checksCleanup = hello.ChecksCleanup
	c.reportsRepositories, c.repositories = hello.ReportsRepositories, hello.Repositories

	// Order of the first steps: store the hello, answer with the welcome, then
	// become visible to the engine and let it decide.
	if !c.admit(hello) {
		return
	}
	writerDone := make(chan struct{})
	go c.writer(ctx, writerDone)

	defer func() {
		c.cancel()
		<-writerDone
		c.flushAll(ctx)
		c.unregister(ctx)
	}()
	go func() {
		select {
		case <-h.shutdown:
			c.fail(websocket.StatusGoingAway, "the server is shutting down")
		case <-c.ctx.Done():
		}
	}()

	if !c.connect(ctx, hello) {
		return
	}
	c.watchdog(h.timeout)
	c.readLoop(ctx)
}

// readHello reads the first frame. A failure closes the connection. The
// content of the hello is cleaned, not refused.
func (c *conn) readHello() (helloContent, bool) {
	typ, data, err := c.readFrame()
	if err != nil {
		c.dropped()
		return helloContent{}, false
	}
	if typ != websocket.MessageText {
		c.closeNow(websocket.StatusProtocolError, "the first frame must be the hello")
		return helloContent{}, false
	}
	frame, err := parseFrame(data)
	hello, isHello := frame.(*wire.Hello)
	if err != nil || !isHello {
		c.closeNow(websocket.StatusProtocolError, "the first frame must be the hello")
		return helloContent{}, false
	}
	if hello.Protocol != wire.Protocol {
		if hello.Protocol < wire.Protocol {
			c.markOutdated(clean(hello.Version, maxVersionLength))
		}
		// The reason reaches the log of the runner: a close reason is at most 123 bytes.
		c.closeNow(websocket.StatusCode(wire.CloseProtocol), fmt.Sprintf("protocol %d is not supported, this server needs %d: update the runner", hello.Protocol, wire.Protocol))
		return helloContent{}, false
	}
	return readHelloContent(hello), true
}

// markOutdated stores that the server refuses this runner because it is older, so the app can name
// it. A service manager restarts such a runner again and again, and every event makes all open
// pages read again, so only a change publishes one. A failure is logged: the connection closes all
// the same.
func (c *conn) markOutdated(version string) {
	h := c.h
	changed, err := h.q.MarkRunnerOutdated(c.ctx, sqlcgen.MarkRunnerOutdatedParams{ID: c.runnerID, Version: version, SeenAt: h.clock.Now()})
	if err != nil {
		h.log.ErrorContext(c.ctx, "store the outdated state of a runner failed", "runner_id", c.runnerID, "error", err)
		return
	}
	if changed {
		h.publish(events.KindRunner, c.runnerID, nil)
	}
}

// admit stores the hello of the runner and queues the welcome.
func (c *conn) admit(hello helloContent) bool {
	h := c.h
	ctx := c.ctx
	problems := hello.Problems
	if problems == nil {
		problems = []string{}
	}
	types := hello.AgentTypes
	if types == nil {
		types = []string{}
	}
	if err := h.q.UpdateRunnerHello(ctx, sqlcgen.UpdateRunnerHelloParams{
		ID: c.runnerID, Version: &hello.Version, AgentTypes: types, Problems: problems, SeenAt: h.clock.Now(), ReadyCheck: hello.ReadyCheck,
		BoundaryState: hello.BoundaryState, BoundaryReason: hello.BoundaryReason, Platform: hello.Platform,
	}); err != nil {
		h.log.ErrorContext(ctx, "store the hello of a runner failed", "runner_id", c.runnerID, "error", err)
		c.closeNow(websocket.StatusInternalError, "the server failed")
		return false
	}

	welcome := wire.Welcome{Type: wire.TypeWelcome, HeartbeatSeconds: int(h.interval / time.Second), Runs: []wire.RunOffset{}}
	for _, r := range hello.Runs {
		info, err := c.own(r.RunID)
		if err != nil {
			h.log.ErrorContext(ctx, "look up a run of a hello failed", "runner_id", c.runnerID, "error", err)
			c.closeNow(websocket.StatusInternalError, "the server failed")
			return false
		}
		if info == nil {
			continue // A run the server does not know or that belongs to another runner.
		}
		received, err := h.store.Received(r.RunID, info.size)
		if err != nil {
			h.log.ErrorContext(ctx, "read the size of a recording failed", "run_id", r.RunID, "error", err)
			c.closeNow(websocket.StatusInternalError, "the server failed")
			return false
		}
		welcome.Runs = append(welcome.Runs, wire.RunOffset{RunID: r.RunID, ReceivedOffset: received})
	}
	check, err := h.q.GetRunnerNotReadyCheck(ctx, c.runnerID)
	switch {
	case db.IsNoRows(err):
	case err != nil:
		h.log.ErrorContext(ctx, "read the state of a runner failed", "runner_id", c.runnerID, "error", err)
		c.closeNow(websocket.StatusInternalError, "the server failed")
		return false
	default:
		welcome.NotReady = &wire.NotReadyCheck{Push: check.NotReadyPush != nil && *check.NotReadyPush}
		if check.NotReadyRepositoryUrl != nil {
			welcome.NotReady.RepositoryURL = *check.NotReadyRepositoryUrl
		}
	}
	if err := c.sendJSON(welcome); err != nil {
		c.dropped()
		return false
	}
	return true
}

type runInfo struct {
	taskID *uuid.UUID
	state  string
	size   int64
	done   bool
}

// own looks up a run and returns it when it belongs to this runner. It returns
// nil for an unknown run and for a run of another runner.
func (c *conn) own(runID uuid.UUID) (*runInfo, error) {
	row, err := c.h.q.GetRunOwner(c.hctx, runID)
	if db.IsNoRows(err) {
		return nil, nil //nolint:nilnil // Not found is an answer.
	}
	if err != nil {
		return nil, fmt.Errorf("get run owner: %w", err)
	}
	if row.RunnerID != c.runnerID {
		return nil, nil //nolint:nilnil // Not this runner's run.
	}
	done := row.FinishedReceivedAt != nil
	c.runs[runID] = owned{taskID: row.TaskID, checked: c.h.clock.Now(), done: done}
	return &runInfo{taskID: row.TaskID, state: row.State, size: row.RecordingSize, done: done}, nil
}

// ownedRun returns what the connection knows about a run of its runner, looking
// the state up again when it is older than a few seconds. It returns nil for a
// run that is not this runner's.
func (c *conn) ownedRun(runID uuid.UUID) (*owned, error) {
	if o, ok := c.runs[runID]; ok && c.h.clock.Now().Sub(o.checked) < runStateRefresh {
		return &o, nil
	}
	if _, err := c.own(runID); err != nil {
		return nil, err
	}
	if o, ok := c.runs[runID]; ok {
		return &o, nil
	}
	return nil, nil //nolint:nilnil // Not this runner's run.
}

// connect registers the connection, asks the engine about the hello and acts on
// its answer. Runs go out on the connection only after that: a run started
// before the comparison would be missing from the hello and count as lost.
// The lock of the runner keeps "arrived" and "left" in the order they happened:
// the engine never hears about the end of an older connection after the start
// of a newer one.
func (c *conn) connect(ctx context.Context, hello helloContent) bool {
	h := c.h
	lock := h.runnerLock(c.runnerID)
	lock.Lock()
	defer lock.Unlock()

	h.mu.Lock()
	old := h.conns[c.runnerID]
	h.conns[c.runnerID] = c
	pending := make(map[uuid.UUID]cleanupRef, len(h.cleanups[c.runnerID]))
	for k, v := range h.cleanups[c.runnerID] {
		pending[k] = v
	}
	h.mu.Unlock()
	if old != nil {
		old.fail(websocket.StatusCode(wire.CloseReplaced), "replaced by a newer connection")
	}
	h.publish(events.KindRunner, c.runnerID, nil)

	// A call that hangs must not block the next connection of this runner.
	cctx, cancelConnect := context.WithTimeout(ctx, h.frameTimeout)
	defer cancelConnect()
	eh := engine.Hello{
		Version: hello.Version, AgentTypes: hello.AgentTypes, Problems: hello.Problems,
		Checks: hello.Checks, Workspaces: hello.Workspaces,
		PendingCleanups: slices.Collect(maps.Keys(pending)),
	}
	for _, r := range hello.Runs {
		if _, ok := c.runs[r.RunID]; !ok {
			continue
		}
		if r.State == wire.RunRunning {
			if r.UsageEnabled != nil {
				if !c.recordUsageEnabled(cctx, r.RunID, r.Lease, *r.UsageEnabled) {
					return false
				}
				h.publish(events.KindRun, r.RunID, nil)
			}
			eh.LiveRuns = append(eh.LiveRuns, r.RunID)
		} else {
			eh.FinishedRuns = append(eh.FinishedRuns, r.RunID)
		}
	}
	rec, err := h.reports.RunnerConnected(cctx, c.runnerID, eh)
	if err != nil {
		h.log.ErrorContext(ctx, "the engine could not take the hello", "runner_id", c.runnerID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	c.syncAccounts(cctx)
	c.markAccountsOutdated(cctx)
	for taskID, ref := range pending {
		if slices.Contains(rec.SkipCleanups, taskID) {
			continue
		}
		_ = c.sendCleanup(taskID, ref)
	}
	for _, id := range rec.StopRuns {
		_ = c.sendJSON(wire.Stop{Type: wire.TypeStop, RunID: id})
	}
	for _, ch := range rec.ResendChecks {
		_ = c.sendJSON(checkFrame(ch))
	}
	c.lost = make(map[uuid.UUID]bool, len(rec.LostRuns))
	for _, id := range rec.LostRuns {
		c.lost[id] = true
	}
	// Ready comes after the frames above, so a start never overtakes them.
	defer func() {
		c.ready.Store(true)
		// The event above came while the runner did not count as connected yet.
		h.publish(events.KindRunner, c.runnerID, nil)
		h.reports.Wake()
	}()
	for _, t := range rec.CleanupTasks {
		h.mu.Lock()
		if h.cleanups[c.runnerID] == nil {
			h.cleanups[c.runnerID] = map[uuid.UUID]cleanupRef{}
		}
		ref := cleanupRef{number: t.TaskNumber, branch: t.Branch, keepUnpushed: t.KeepUnpushed}
		h.cleanups[c.runnerID][t.TaskID] = ref
		h.mu.Unlock()
		_ = c.sendCleanup(t.TaskID, ref)
	}
	return true
}

// unregister removes the connection and tells the engine, unless a newer
// connection of the runner took its place.
func (c *conn) unregister(ctx context.Context) {
	h := c.h
	lock := h.runnerLock(c.runnerID)
	lock.Lock()
	defer lock.Unlock()

	h.mu.Lock()
	current := h.conns[c.runnerID] == c
	if current {
		delete(h.conns, c.runnerID)
		delete(h.metrics, c.runnerID)
	}
	h.mu.Unlock()
	if !current {
		return
	}
	h.endRunnerSignIns(c.runnerID)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if _, err := h.q.TouchRunner(ctx, sqlcgen.TouchRunnerParams{ID: c.runnerID, SeenAt: h.clock.Now()}); err != nil && !db.IsNoRows(err) {
		h.log.WarnContext(ctx, "update of the last seen time failed", "runner_id", c.runnerID, "error", err)
	}
	h.reports.RunnerDisconnected(ctx, c.runnerID)
	h.publish(events.KindRunner, c.runnerID, nil)
}

func (c *conn) readLoop(ctx context.Context) {
	for {
		typ, data, err := c.readFrame()
		if err != nil {
			return
		}
		// While the frame is handled the runner is not silent, the engine is slow.
		c.disarm()
		var cancel context.CancelFunc
		var fctx context.Context
		fctx, cancel = context.WithTimeout(ctx, c.h.frameTimeout)
		c.hctx = fctx
		ok := c.handle(fctx, typ, data)
		cancel()
		c.hctx = c.ctx
		if !ok {
			return
		}
		c.watchdog(c.h.timeout)
		if c.h.handled != nil {
			c.h.handled(c.runnerID)
		}
	}
}

// handle takes one frame. It returns false when the connection ended.
func (c *conn) handle(ctx context.Context, typ websocket.MessageType, data []byte) bool {
	if typ == websocket.MessageBinary {
		return c.onOutput(data)
	}
	frame, err := parseFrame(data)
	if err != nil {
		// Only a frame that does not decode ends the connection.
		c.closeNow(websocket.StatusProtocolError, "the frame is not valid")
		return false
	}
	return c.onFrame(ctx, frame)
}

// onFrame handles a JSON frame. It returns false when the connection ended.
func (c *conn) onFrame(ctx context.Context, frame any) bool {
	h := c.h
	switch f := frame.(type) {
	case nil:
	case *wire.Hello:
		c.closeNow(websocket.StatusProtocolError, "a second hello")
		return false
	case *wire.Heartbeat:
		return c.onHeartbeat(f)
	case *wire.TokenWarning:
		c.tokenWarning(ctx, f)
		return true
	case *wire.Started:
		return c.onStarted(f)
	case *wire.Refused:
		return c.onRefused(f)
	case *wire.Ready:
		return c.onReady()
	case *wire.SecretCaught:
		return c.onSecretCaught(f)
	case *wire.Finished:
		return c.onFinished(ctx, f)
	case *gen.RunnerPreReviewFinished:
		c.acceptComparison(f)
	case *wire.CheckFinished:
		return c.onCheckFinished(f)
	case *wire.CheckRepeat:
		return c.onCheckRepeat(f)
	case *wire.SignInStatus:
		return c.onSignInStatus(f)
	case *wire.SignInPrompt:
		return c.onSignInPrompt(f)
	case *wire.SignInFinished:
		return c.onSignInFinished(f)
	case *wire.Confirm:
		return c.onConfirm(f)
	case *wire.RepositoryIndex:
		return c.onRepositoryIndex(f)
	case *wire.CleanupFinished:
		if f.TaskID == uuid.Nil {
			return true
		}
		if err := h.reports.CleanupFinished(ctx, c.runnerID, f.TaskID, f.Kept); err != nil {
			h.log.ErrorContext(ctx, "the engine could not take a cleanup", "runner_id", c.runnerID, "error", err)
			c.fail(websocket.StatusInternalError, "the server failed")
			return false
		}
		h.cleanupDone(c.runnerID, f.TaskID, f.Kept)
	}
	return true
}

// onHeartbeat records the sign of life and checks that the runner may still
// stay: it must not be deleted or have a new token. A disabled runner stays: it
// finishes the runs it has.
func (c *conn) onHeartbeat(f *wire.Heartbeat) bool {
	h := c.h
	row, err := h.q.TouchRunner(c.hctx, sqlcgen.TouchRunnerParams{ID: c.runnerID, SeenAt: h.clock.Now()})
	switch {
	case db.IsNoRows(err):
		c.closeNow(websocket.StatusPolicyViolation, "the runner was removed")
		return false
	case err != nil:
		h.log.WarnContext(c.hctx, "update of the last seen time failed", "runner_id", c.runnerID, "error", err)
	case !bytes.Equal(row.TokenHash, c.tokenHash):
		c.closeNow(websocket.StatusPolicyViolation, "the token of the runner changed")
		return false
	}
	// The accounts may have changed without a call of SyncAccounts, for example with the runner.
	c.syncAccounts(c.hctx)
	c.takeMetrics(f.Metrics)
	c.takeLimits(f)
	c.takeCheckLimits(f.CheckLimits)
	return true
}

// maxLimits is the most limits the server keeps of one agent type of a runner.
const maxLimits = 24

var limitWindowPattern = regexp.MustCompile(`^(five_hour|week|model:[A-Za-z0-9][A-Za-z0-9._ :/+-]{0,79})$`)

// limitRow is one limit as the query takes it.
type limitRow struct {
	sourceTime  bool       // false when the heartbeat supplied the display time
	Window      string     `json:"window"`
	LeftPercent *int       `json:"left_percent"`
	ResetsAt    *time.Time `json:"resets_at"`
	ObservedAt  time.Time  `json:"observed_at"`
	Unavailable *string    `json:"unavailable"`
}

// cleanLimits drops what the server does not take: a window that is not valid, one that is twice in
// the list and a value outside 0 to 100. A limit with no value keeps a reason, and one with a value has
// none. The reading time of the runner counts when it is not in the future and not older than a day,
// else the time of the heartbeat does.
func cleanLimits(in []wire.Limit, now time.Time) []limitRow {
	out := make([]limitRow, 0, len(in))
	seen := map[string]bool{}
	for _, l := range in {
		if len(out) >= maxLimits || !limitWindowPattern.MatchString(l.Window) || seen[l.Window] {
			continue
		}
		row := limitRow{Window: l.Window, ResetsAt: l.ResetsAt, ObservedAt: now}
		if l.ObservedAt != nil && !l.ObservedAt.After(now) && now.Sub(*l.ObservedAt) <= 24*time.Hour {
			row.ObservedAt = *l.ObservedAt
			row.sourceTime = l.Unavailable == ""
		}
		switch {
		case l.LeftPercent != nil && *l.LeftPercent >= 0 && *l.LeftPercent <= 100:
			row.LeftPercent = l.LeftPercent
		case l.LeftPercent != nil:
			continue
		default:
			reason := l.Unavailable
			switch reason {
			case wire.LimitNotReported, wire.LimitProgramHasNoReading, wire.LimitAPIKey, wire.LimitReadFailed:
			default:
				reason = wire.LimitReadFailed
			}
			row.Unavailable = &reason
			row.ResetsAt = nil
		}
		seen[l.Window] = true
		out = append(out, row)
	}
	return out
}

// limitsChanged tells whether the values of the limits of an agent type differ from the ones the connection
// reported before, and remembers them. The reading time is not part of the comparison.
func limitsChanged(last map[string]string, agentType string, rows []limitRow) bool {
	view := make([]limitRow, len(rows))
	for i, r := range rows {
		r.ObservedAt = time.Time{}
		view[i] = r
	}
	raw, err := json.Marshal(view)
	if err != nil || last[agentType] == string(raw) {
		return false
	}
	last[agentType] = string(raw)
	return true
}

// takeLimits stores the limits of a heartbeat: the ones of the default logins and the ones of the
// further accounts.
func (c *conn) takeLimits(f *wire.Heartbeat) {
	for agentType, list := range f.Limits {
		c.takeLoginLimits(agentType, "", list)
	}
	for i, a := range f.AccountLimits {
		if i >= wire.MaxAccounts {
			break
		}
		if wire.ValidLogin(a.Login) {
			c.takeLoginLimits(string(a.AgentType), a.Login, a.Limits)
		}
	}
}

// takeLoginLimits stores the limits of one login on its provider account. An
// unknown agent type and a type without a capacity are dropped. The readings of an account replace the
// ones before. A failure is logged: the limits are not critical for the connection.
func (c *conn) takeLoginLimits(agentType, login string, list []wire.Limit) {
	h := c.h
	now := h.clock.Now()
	if !gen.AgentType(agentType).Valid() {
		return
	}
	rows := cleanLimits(list, now)
	if len(rows) == 0 {
		return
	}
	account, err := h.q.GetCapacityAccount(c.hctx, sqlcgen.GetCapacityAccountParams{RunnerID: c.runnerID, AgentType: agentType, Login: login})
	if err != nil {
		return // the runner has no capacity of this login
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return
	}
	windows := make([]string, 0, len(rows))
	for _, r := range rows {
		windows = append(windows, r.Window)
	}
	var released bool
	err = db.InTx(c.hctx, h.pool, func(q *sqlcgen.Queries) error {
		accepted, err := q.UpsertProviderLimits(c.hctx, sqlcgen.UpsertProviderLimitsParams{
			Name: account, Limits: raw, MaxAgeSeconds: int32(engine.QuotaMaxAge.Seconds()),
		})
		if err != nil {
			return fmt.Errorf("store current limits: %w", err)
		}
		for _, row := range rows {
			if !row.sourceTime || row.LeftPercent == nil || *row.LeftPercent == 0 ||
				now.Sub(row.ObservedAt) > engine.QuotaMaxAge || (row.ResetsAt != nil && !row.ResetsAt.After(now)) ||
				!slices.Contains(accepted, row.Window) {
				continue
			}
			n, err := q.ReleaseLimitPause(c.hctx, sqlcgen.ReleaseLimitPauseParams{
				Account: account, AgentType: agentType, LimitWindow: row.Window, Now: now, ObservedAt: row.ObservedAt,
			})
			if err != nil {
				return fmt.Errorf("end limit pause: %w", err)
			}
			if n > 0 {
				released = true
				break
			}
		}
		return nil
	})
	if err != nil {
		h.log.WarnContext(c.hctx, "could not store the limits", "runner_id", c.runnerID, "error", err)
		return
	}
	if released {
		h.publish(events.KindScheduler, uuid.Nil, nil)
		h.reports.Wake()
	}
	// The history is not critical for the connection: a failure is logged.
	if err := h.recordReadings(c.hctx, account); err != nil {
		h.log.WarnContext(c.hctx, "could not record the limits", "runner_id", c.runnerID, "error", err)
	}
	if err := h.q.DeleteStaleProviderLimits(c.hctx, sqlcgen.DeleteStaleProviderLimitsParams{Name: account, Windows: windows, OlderThan: now.Add(-engine.QuotaMaxAge)}); err != nil {
		h.log.WarnContext(c.hctx, "could not drop old limits", "runner_id", c.runnerID, "error", err)
	}
	if limitsChanged(c.lastLimits, agentType+"/"+login, rows) || released {
		h.publish(events.KindRunner, c.runnerID, nil)
	}
}

// recordReadings keeps the history of the limits of an account: the stored
// values move the newest reading while they hold and add one when they change.
func (h *Hub) recordReadings(ctx context.Context, account string) error {
	maxAge := int32(engine.QuotaMaxAge.Seconds())
	return db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		if err := q.LockAccountForReadings(ctx, account); err != nil {
			return fmt.Errorf("lock the account: %w", err)
		}
		if err := q.ExtendLimitReadings(ctx, sqlcgen.ExtendLimitReadingsParams{Name: account, MaxAgeSeconds: maxAge}); err != nil {
			return fmt.Errorf("extend the readings: %w", err)
		}
		if err := q.InsertLimitReadings(ctx, sqlcgen.InsertLimitReadingsParams{Name: account, MaxAgeSeconds: maxAge}); err != nil {
			return fmt.Errorf("add the readings: %w", err)
		}
		return nil
	})
}

// takeMetrics keeps the latest sample of the host in memory and stores one
// sample a minute. The metrics are not critical for the connection: a failure
// is logged and the heartbeat counts all the same.
func (c *conn) takeMetrics(m *wire.Metrics) {
	sample, ok := normalizeMetrics(m)
	if !ok {
		return
	}
	h := c.h
	now := h.clock.Now()
	h.mu.Lock()
	// The connection may be replaced or gone: only the current one reports.
	if h.conns[c.runnerID] != c {
		h.mu.Unlock()
		return
	}
	h.metrics[c.runnerID] = RunnerMetrics{RunnerID: c.runnerID, Name: c.name, At: now, Sample: sample}
	h.mu.Unlock()
	if !c.sampledAt.IsZero() && now.Sub(c.sampledAt) < runnerSampleInterval {
		return
	}
	c.sampledAt = now
	if err := h.usage.RecordRunnerSample(c.hctx, c.runnerID, now, sample); err != nil {
		h.log.WarnContext(c.hctx, "could not store a sample of a runner", "runner_id", c.runnerID, "error", err)
	}
	h.publish(events.KindRunner, c.runnerID, nil)
}

func (c *conn) recordUsageEnabled(ctx context.Context, runID uuid.UUID, lease int64, enabled bool) bool {
	if err := c.h.q.RecordUsageEnabled(ctx, sqlcgen.RecordUsageEnabledParams{
		Enabled: enabled, RunID: runID, RunnerID: c.runnerID, Lease: lease,
	}); err != nil {
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	return true
}

func (c *conn) onStarted(f *wire.Started) bool {
	o, err := c.ownedRun(f.RunID)
	if err != nil {
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	if o == nil {
		c.h.log.WarnContext(c.hctx, "started frame for a run of no one", "runner_id", c.runnerID)
		return true
	}
	if f.UsageEnabled != nil && !c.recordUsageEnabled(c.hctx, f.RunID, f.Lease, *f.UsageEnabled) {
		return false
	}
	if err := c.h.reports.RunStarted(c.hctx, f.RunID, f.Lease); err != nil {
		c.h.log.ErrorContext(c.hctx, "the engine could not take a started run", "run_id", f.RunID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	return true
}

// onRefused hands a refused frame to the engine. The frame of a run of another
// runner and a run that does not start any more change nothing.
func (c *conn) onRefused(f *wire.Refused) bool {
	if f.RunID == uuid.Nil {
		return true
	}
	o, err := c.ownedRun(f.RunID)
	if err != nil {
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	if o == nil {
		c.h.log.WarnContext(c.hctx, "refused frame for a run of no one", "runner_id", c.runnerID)
		return true
	}
	reason := clean(f.Reason, wire.MaxRefusedReason)
	accepted, err := c.h.reports.RunRefused(c.hctx, c.runnerID, f.RunID,
		engine.Refusal{Reason: reason, Host: hostFailure(f.Host), Repository: f.Repository})
	if err != nil {
		c.h.log.ErrorContext(c.hctx, "the engine could not take a refused run", "run_id", f.RunID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	if accepted {
		c.h.countRefused(c.runnerID, c.name)
	}
	return true
}

// hostFailure takes the error of the host from a refused frame. A cause this
// server does not know counts as none, so the hold-off applies.
func hostFailure(f *wire.HostFailure) *engine.HostFailure {
	if f == nil || !f.Cause.Valid() {
		return nil
	}
	out := &engine.HostFailure{Cause: f.Cause, Push: f.Push}
	if wire.ValidRepositoryAddress(f.RepositoryURL) {
		out.RepositoryURL = f.RepositoryURL
	}
	return out
}

// onReady hands the passed check of a runner to the engine. When that fails,
// the connection ends: the welcome of the next one asks the runner again.
func (c *conn) onReady() bool {
	if err := c.h.reports.RunnerReady(c.hctx, c.runnerID); err != nil {
		c.h.log.ErrorContext(c.hctx, "the engine could not take a ready runner", "runner_id", c.runnerID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	return true
}

// secretName is what the name of a caught secret may look like: a variable or
// a kind of token. Anything else could be the value itself.
var secretName = regexp.MustCompile(`^[A-Za-z0-9_ ]{0,100}$`)

// onSecretCaught hands a secret_caught frame to the engine. The frame of a run
// of another runner and one with an unknown value change nothing.
func (c *conn) onSecretCaught(f *wire.SecretCaught) bool {
	places := []string{wire.PlaceOutput, wire.PlaceResult, wire.PlaceError, wire.PlaceCommit}
	sources := []string{string(secrets.GitHubLogin), string(secrets.RunnerToken), string(secrets.RunToken), string(secrets.Variable), string(secrets.Pattern)}
	if f.RunID == uuid.Nil || !slices.Contains(places, f.Place) || !slices.Contains(sources, f.Source) || !secretName.MatchString(f.Name) {
		c.h.log.WarnContext(c.hctx, "secret_caught frame that is not valid", "runner_id", c.runnerID)
		return true
	}
	o, err := c.ownedRun(f.RunID)
	if err != nil {
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	if o == nil {
		c.h.log.WarnContext(c.hctx, "secret_caught frame for a run of no one", "runner_id", c.runnerID)
		return true
	}
	caught := engine.SecretCatch{Place: f.Place, Source: f.Source, Name: f.Name}
	if err := c.h.reports.SecretCaught(c.hctx, c.runnerID, f.RunID, caught); err != nil {
		c.h.log.ErrorContext(c.hctx, "the engine could not take a caught secret", "run_id", f.RunID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	return true
}

// onOutput stores a binary frame. Output of a run that is not this runner's or
// that ended already is dropped.
func (c *conn) onOutput(frame []byte) bool {
	h := c.h
	runID, offset, data, err := wire.DecodeOutput(frame)
	if err != nil {
		c.closeNow(websocket.StatusProtocolError, "the output frame is not valid")
		return false
	}
	o, err := c.ownedRun(runID)
	if err != nil {
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	if o == nil || o.done || h.isAcked(runID) {
		return true // Not this runner's, or the engine took its finished frame already.
	}
	size, err := h.store.Append(runID, 0, offset, data)
	switch {
	case errors.Is(err, ErrGap):
		c.closeNow(websocket.StatusCode(wire.CloseResendOutput), "output is missing, send it again")
		return false
	case err != nil:
		h.log.ErrorContext(c.hctx, "storing output failed", "run_id", runID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	c.note(c.hctx, runID, size)
	return true
}

// note remembers that a recording grew and writes it down at most once a
// second per run.
func (c *conn) note(ctx context.Context, runID uuid.UUID, size int64) {
	now := c.h.clock.Now()
	c.dirty[runID] = true
	if last, ok := c.flushedAt[runID]; ok && now.Sub(last) < runEventInterval {
		return
	}
	c.flush(ctx, runID, size, now)
}

// flush writes the size of a recording down: the number of bytes the server
// holds, which is what a client can read.
func (c *conn) flush(ctx context.Context, runID uuid.UUID, size int64, now time.Time) {
	h := c.h
	ctx = context.WithoutCancel(ctx)
	held := min(size, h.store.max)
	if err := h.q.UpdateRunRecordingSize(ctx, sqlcgen.UpdateRunRecordingSizeParams{ID: runID, Size: held, Now: now}); err != nil {
		h.log.WarnContext(ctx, "update of the recording size failed", "run_id", runID, "error", err)
		return
	}
	if err := h.q.UpsertRecording(ctx, sqlcgen.UpsertRecordingParams{
		RunID: runID, FileName: FileName(runID), SizeBytes: held, ExpiresAt: ptr(now.Add(h.retention)), Now: now,
	}); err != nil {
		h.log.WarnContext(ctx, "update of the recording row failed", "run_id", runID, "error", err)
		return
	}
	c.flushedAt[runID] = now
	delete(c.dirty, runID)
	var task *uuid.UUID
	if o, ok := c.runs[runID]; ok {
		task = o.taskID
	}
	h.publish(events.KindRun, runID, task)
}

// flushAll writes down every recording with bytes not yet counted in the database.
func (c *conn) flushAll(ctx context.Context) {
	for runID := range c.dirty {
		size, err := c.h.store.Received(runID, 0)
		if err != nil {
			continue
		}
		c.flush(ctx, runID, size, c.h.clock.Now())
	}
}

func ptr[T any](v T) *T { return &v }

func (c *conn) ack(runID uuid.UUID) {
	_ = c.sendJSON(wire.FinishedAck{Type: wire.TypeFinishedAck, RunID: runID})
}

// Invalid reports cannot improve on replay. Retry storage failures before
// the engine decides whether to stop the task or dispatch another run.
func (c *conn) recordUsage(ctx context.Context, f *wire.Finished) error {
	if f.Usage == nil {
		return nil
	}
	h := c.h
	err := h.usage.RecordRun(ctx, f.RunID, *f.Usage)
	switch pg := db.DataOrConstraintError(err); {
	case pg != nil:
		h.log.WarnContext(ctx, "the database refused the usage of a run", "run_id", f.RunID, "runner_id", c.runnerID, "sqlstate", pg.Code)
	case errors.Is(err, usagestore.ErrInvalid):
		h.log.WarnContext(ctx, "dropped the usage of a run: the report is not valid", "run_id", f.RunID, "runner_id", c.runnerID)
	case err != nil:
		return err
	}
	return nil
}

// recordContext stores what a runner says a run started with. This metadata
// it is not critical for the run.
func (c *conn) recordContext(ctx context.Context, f *wire.Finished) {
	if f.Context == nil {
		return
	}
	h := c.h
	invalid, err := h.usage.RecordContext(ctx, f.RunID, *f.Context)
	if len(invalid) > 0 {
		h.log.WarnContext(ctx, "stored values of a run as unknown: they are not valid", "values", invalid, "run_id", f.RunID, "runner_id", c.runnerID)
	}
	if err != nil {
		h.log.ErrorContext(ctx, "could not store what a run started with", "run_id", f.RunID, "error", err)
	}
}

func (c *conn) onFinished(ctx context.Context, f *wire.Finished) bool {
	h := c.h
	if !normalizeFinished(f) {
		return true // Names no run: nothing to answer.
	}
	info, err := c.own(f.RunID)
	if err != nil {
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	if info == nil {
		// The server does not know the run, or it is another runner's. A run no
		// one knows is acknowledged, so the runner stops sending it.
		if _, err := h.q.GetRunOwner(ctx, f.RunID); db.IsNoRows(err) {
			c.ack(f.RunID)
		}
		return true
	}

	// A run the hub acknowledged, or whose finished frame the engine took
	// before this process started, is acknowledged again at once: its output is
	// complete, and a recording above the cap would never match the size.
	if info.done || h.isAcked(f.RunID) {
		h.markAcked(f.RunID)
		c.ack(f.RunID)
		return true
	}

	// The tail of a run is kept until the hub acknowledged the frame, also when
	// the engine marked the run stopped or lost in the meantime.
	received, err := h.store.Received(f.RunID, info.size)
	if err != nil {
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	if received < f.OutputSize {
		c.closeNow(websocket.StatusCode(wire.CloseResendOutput), "output is missing, send it again")
		return false
	}
	c.flush(ctx, f.RunID, received, h.clock.Now())

	if f.WarningTokensUsed > 0 {
		c.tokenWarning(ctx, &wire.TokenWarning{RunID: f.RunID, Lease: f.Lease, Used: f.WarningTokensUsed})
	}
	if err := c.recordUsage(ctx, f); err != nil {
		h.log.ErrorContext(ctx, "could not store the usage of a run", "run_id", f.RunID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	c.recordContext(ctx, f)

	err = h.reports.RunFinished(ctx, f.RunID, engine.RunFinished{
		StoppedByTokenLimit: f.StoppedByTokenLimit,
		ExitCode:            f.ExitCode, OutputSize: f.OutputSize, TimedOut: f.TimedOut, Stopped: f.Stopped, Interrupted: f.Interrupted,
		SignedOut: f.SignedOut, UsageLimit: f.UsageLimit, UsageLimitUntil: usageLimitUntil(f), Result: f.Result, Error: f.Error,
		Lease: f.Lease, BranchMoved: f.BranchMoved, Pushed: f.Pushed, MovedTipPushed: f.MovedTipPushed, DiffIdentity: f.DiffIdentity,
		ChangeIdentity: f.ChangeIdentity,
		CheckedHead:    f.CheckedHead, PushedCommit: f.PushedCommit, VerifiedPush: f.VerifiedPush, FailedPushes: f.FailedPushes,
	})
	if err != nil {
		// No acknowledgment: the runner keeps the frame and sends it after it reconnects.
		h.log.ErrorContext(ctx, "the engine could not take a finished run", "run_id", f.RunID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	if f.SignedOut {
		c.refreshRejected(ctx)
	}
	if err := h.q.MarkRunFinishedReceived(context.WithoutCancel(ctx), sqlcgen.MarkRunFinishedReceivedParams{ID: f.RunID, Now: h.clock.Now()}); err != nil {
		h.log.WarnContext(ctx, "marking the finished frame as received failed", "run_id", f.RunID, "error", err)
	}
	h.store.End(f.RunID)
	h.markAcked(f.RunID)
	if o, ok := c.runs[f.RunID]; ok {
		o.done = true
		c.runs[f.RunID] = o
	}
	c.ack(f.RunID)
	return true
}

// usageLimitUntil is the reset time of a usage limit, only when the run ended at one.
func usageLimitUntil(f *wire.Finished) *time.Time {
	if !f.UsageLimit {
		return nil
	}
	return f.UsageLimitUtil
}

// onConfirm answers a runner that asks whether it may push or merge. The
// answer is no when the engine cannot tell: a runner never acts on a guess.
func (c *conn) onConfirm(f *wire.Confirm) bool {
	if f.ConfirmID == uuid.Nil {
		return true
	}
	answer := wire.Confirmed{Type: wire.TypeConfirmed, ConfirmID: f.ConfirmID}
	if err := f.Validate(); err != nil {
		answer.Reason = clean("the confirm frame is not valid: "+err.Error(), wire.MaxConfirmReason)
	} else if ok, reason, err := c.h.reports.Confirm(c.hctx, c.runnerID, f.TaskID, f.Lease, f.Effect, engine.PushIntent{RunID: f.RunID, Branch: f.Branch, Commit: f.Commit}); err != nil {
		c.h.log.ErrorContext(c.hctx, "the engine could not answer a confirm frame", "task_id", f.TaskID, "error", err)
		answer.Reason = "the server could not check the lease"
	} else {
		answer.OK, answer.Reason = ok, clean(reason, wire.MaxConfirmReason)
	}
	_ = c.sendJSON(answer)
	return true
}

func (c *conn) onCheckRepeat(f *wire.CheckRepeat) bool {
	h := c.h
	if !normalizeCheckRepeat(f) {
		return true
	}
	row, err := h.q.GetCheckOwner(c.hctx, f.CheckID)
	if db.IsNoRows(err) || (err == nil && row.RunnerID != c.runnerID) {
		return true // Not this runner's check.
	}
	if err != nil {
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	if err := h.reports.CheckRepeating(c.hctx, f.CheckID, f.Checks); err != nil {
		h.log.ErrorContext(c.hctx, "the engine could not take a repeat of checks", "check_id", f.CheckID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	return true
}

func (c *conn) onCheckFinished(f *wire.CheckFinished) bool {
	h := c.h
	if !normalizeCheckFinished(f) {
		return true
	}
	row, err := h.q.GetCheckOwner(c.hctx, f.CheckID)
	if db.IsNoRows(err) || (err == nil && row.RunnerID != c.runnerID) {
		return true // Not this runner's check.
	}
	if err != nil {
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	var lines *engine.ChangedLines
	if l := f.ChangedLines; l != nil {
		// normalizeCheckFinished kept only counts that fit.
		lines = &engine.ChangedLines{Added: int32(l.Added), Removed: int32(l.Removed)} //nolint:gosec // bounded above
	}
	if err := h.reports.CheckFinished(c.hctx, f.CheckID, f.Lease, f.Outcome, f.Detail, f.Conflict, lines); err != nil {
		h.log.ErrorContext(c.hctx, "the engine could not take a finished check", "check_id", f.CheckID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	return true
}

func (c *conn) tokenWarning(ctx context.Context, f *wire.TokenWarning) {
	id, err := c.h.q.RecordTokenWarning(ctx, sqlcgen.RecordTokenWarningParams{RunID: f.RunID, RunnerID: c.runnerID, Lease: f.Lease, Used: f.Used})
	if err == nil {
		c.h.publish(events.KindRun, f.RunID, &id)
	} else if !db.IsNoRows(err) {
		c.h.log.WarnContext(ctx, "record token warning", "error", err)
	}
}
