// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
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
	// taskID is nil for a run of a turn of an initiative.
	taskID  *uuid.UUID
	checked time.Time
	// done is set when the engine took the finished frame of the run.
	done bool
}

// conn is the connection of one runner. The handler goroutine reads. One
// writer goroutine writes. Everything else only queues frames.
type conn struct {
	h         *Hub
	runnerID  uuid.UUID
	name      string
	tokenHash []byte
	ws        *websocket.Conn
	ctx       context.Context
	cancel    context.CancelFunc
	// hctx is the context of the frame being handled. It ends after the frame
	// timeout, so a stuck engine call ends the connection and the runner sends
	// the frame again.
	hctx context.Context
	out  chan outFrame

	agentTypes []string
	// reportsSignIn is set once the runner sent a sign_in_status. Only such a runner gets sign_in frames.
	reportsSignIn atomic.Bool

	closeOnce sync.Once
	closing   atomic.Bool
	// Only the handler goroutine uses the fields below.
	runs      map[uuid.UUID]owned
	flushedAt map[uuid.UUID]time.Time
	dirty     map[uuid.UUID]bool
	wdStop    func() bool
	// sampledAt is when the handler last stored a sample of the host.
	sampledAt time.Time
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
			writeError(w, err)
		case errors.Is(err, auth.ErrUnauthenticated):
			writeProblemJSON(w, http.StatusUnauthorized, gen.Unauthenticated, "A valid runner token is required", nil)
		default:
			h.log.ErrorContext(r.Context(), "runner authentication failed", "error", err)
			writeProblemJSON(w, http.StatusInternalServerError, gen.Internal, "The server failed to handle the request", nil)
		}
		return
	}

	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return // Accept has answered.
	}
	ws.SetReadLimit(wire.MaxTextFrame)
	if !id.Enabled && !h.hasLiveWork(r.Context(), id.ID) {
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
		h: h, runnerID: id.ID, name: id.Name, tokenHash: id.TokenHash, ws: ws, ctx: ctx, hctx: ctx, cancel: cancel, out: make(chan outFrame, sendQueue),
		runs: map[uuid.UUID]owned{}, flushedAt: map[uuid.UUID]time.Time{}, dirty: map[uuid.UUID]bool{},
	}
	c.serve(ctx)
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
		c.closeNow(websocket.StatusCode(wire.CloseProtocol), "the protocol is not supported")
		return helloContent{}, false
	}
	return readHelloContent(hello), true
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
		ID: c.runnerID, Version: &hello.Version, AgentTypes: types, Problems: problems, SeenAt: h.clock.Now(),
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

// connect makes the connection visible to the engine and acts on its answer.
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
	pending := make(map[uuid.UUID]int64, len(h.cleanups[c.runnerID]))
	for k, v := range h.cleanups[c.runnerID] {
		pending[k] = v
	}
	h.mu.Unlock()
	if old != nil {
		old.fail(websocket.StatusCode(wire.CloseReplaced), "replaced by a newer connection")
	}
	h.publish(events.KindRunner, c.runnerID, nil)

	eh := engine.Hello{
		Version: hello.Version, AgentTypes: hello.AgentTypes, Problems: hello.Problems,
		Checks: hello.Checks, Workspaces: hello.Workspaces,
	}
	for _, r := range hello.Runs {
		if _, ok := c.runs[r.RunID]; !ok {
			continue
		}
		if r.State == wire.RunRunning {
			eh.LiveRuns = append(eh.LiveRuns, r.RunID)
		} else {
			eh.FinishedRuns = append(eh.FinishedRuns, r.RunID)
		}
	}
	// A call that hangs must not block the next connection of this runner.
	cctx, cancelConnect := context.WithTimeout(ctx, h.frameTimeout)
	defer cancelConnect()
	rec, err := h.reports.RunnerConnected(cctx, c.runnerID, eh)
	if err != nil {
		h.log.ErrorContext(ctx, "the engine could not take the hello", "runner_id", c.runnerID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	for taskID, number := range pending {
		_ = c.sendJSON(wire.Cleanup{Type: wire.TypeCleanup, TaskID: taskID, TaskNumber: number})
	}
	for _, id := range rec.StopRuns {
		_ = c.sendJSON(wire.Stop{Type: wire.TypeStop, RunID: id})
	}
	for _, ch := range rec.ResendChecks {
		_ = c.sendJSON(checkFrame(ch))
	}
	for _, t := range rec.CleanupTasks {
		h.mu.Lock()
		if h.cleanups[c.runnerID] == nil {
			h.cleanups[c.runnerID] = map[uuid.UUID]int64{}
		}
		h.cleanups[c.runnerID][t.TaskID] = t.TaskNumber
		h.mu.Unlock()
		_ = c.sendJSON(wire.Cleanup{Type: wire.TypeCleanup, TaskID: t.TaskID, TaskNumber: t.TaskNumber})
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
	case *wire.Started:
		return c.onStarted(f)
	case *wire.Refused:
		return c.onRefused(f)
	case *wire.Finished:
		return c.onFinished(ctx, f)
	case *wire.CheckFinished:
		return c.onCheckFinished(f)
	case *wire.SignInStatus:
		return c.onSignInStatus(f)
	case *wire.SignInPrompt:
		return c.onSignInPrompt(f)
	case *wire.SignInFinished:
		return c.onSignInFinished(f)
	case *wire.CleanupFinished:
		if f.TaskID == uuid.Nil {
			return true
		}
		if err := h.reports.CleanupFinished(ctx, c.runnerID, f.TaskID); err != nil {
			h.log.ErrorContext(ctx, "the engine could not take a cleanup", "runner_id", c.runnerID, "error", err)
			c.fail(websocket.StatusInternalError, "the server failed")
			return false
		}
		h.cleanupDone(c.runnerID, f.TaskID)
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
	c.takeMetrics(f.Metrics)
	c.takeQuota(f.QuotaLeftPercent)
	return true
}

// takeQuota stores the quota readings of the runner on the provider account of
// each reported agent type. A value outside 0 to 100 and an unknown agent type
// are dropped. A failure is logged: the quota is not critical for the connection.
func (c *conn) takeQuota(readings map[string]int) {
	if len(readings) == 0 {
		return
	}
	h := c.h
	now := h.clock.Now()
	for agentType, left := range readings {
		if left < 0 || left > 100 || !gen.AgentType(agentType).Valid() {
			continue
		}
		account, err := h.q.GetCapacityAccount(c.hctx, sqlcgen.GetCapacityAccountParams{RunnerID: c.runnerID, AgentType: agentType})
		if err != nil {
			continue // the runner has no capacity of this type
		}
		left32 := int32(left) //nolint:gosec // The value is between 0 and 100.
		err = h.q.SetProviderQuota(c.hctx, sqlcgen.SetProviderQuotaParams{Name: account, QuotaLeftPercent: &left32, ObservedAt: &now})
		if err != nil {
			h.log.WarnContext(c.hctx, "could not store a quota reading", "runner_id", c.runnerID, "error", err)
		}
	}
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
	commit := f.SkillsCommit
	if commit != "" && !wire.IsCommit(commit) {
		c.h.log.WarnContext(c.hctx, "started frame with a commit that is not valid", "runner_id", c.runnerID, "run_id", f.RunID)
		commit = ""
	}
	if err := c.h.reports.RunStarted(c.hctx, f.RunID, commit); err != nil {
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
	accepted, err := c.h.reports.RunRefused(c.hctx, c.runnerID, f.RunID, reason)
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

// recordUsage stores the usage a runner reports for a run. The usage is not
// critical for the run: a failure is logged and the frame is acknowledged all
// the same.
func (c *conn) recordUsage(ctx context.Context, f *wire.Finished) {
	if f.Usage == nil {
		return
	}
	h := c.h
	err := h.usage.RecordRun(ctx, f.RunID, *f.Usage)
	switch {
	case errors.Is(err, usagestore.ErrInvalid):
		h.log.WarnContext(ctx, "dropped the usage of a run: the report is not valid", "run_id", f.RunID, "runner_id", c.runnerID)
	case err != nil:
		h.log.ErrorContext(ctx, "could not store the usage of a run", "run_id", f.RunID, "error", err)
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

	c.recordUsage(ctx, f)

	err = h.reports.RunFinished(ctx, f.RunID, engine.RunFinished{
		ExitCode: f.ExitCode, OutputSize: f.OutputSize, TimedOut: f.TimedOut, Stopped: f.Stopped,
		UsageLimit: f.UsageLimit, UsageLimitUntil: usageLimitUntil(f), Result: f.Result, Error: f.Error,
		BranchMoved: f.BranchMoved,
	})
	if err != nil {
		// No acknowledgment: the runner keeps the frame and sends it after it reconnects.
		h.log.ErrorContext(ctx, "the engine could not take a finished run", "run_id", f.RunID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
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
	if err := h.reports.CheckFinished(c.hctx, f.CheckID, f.Outcome, f.Detail); err != nil {
		h.log.ErrorContext(c.hctx, "the engine could not take a finished check", "check_id", f.CheckID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	return true
}
