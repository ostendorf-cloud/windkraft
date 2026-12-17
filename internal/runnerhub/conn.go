// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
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
)

type outFrame struct {
	typ  websocket.MessageType
	data []byte
}

// owned is what the hub knows about a run of a connection.
type owned struct {
	taskID uuid.UUID
}

// conn is the connection of one runner. The handler goroutine reads. One
// writer goroutine writes. Everything else only queues frames.
type conn struct {
	h        *Hub
	runnerID uuid.UUID
	ws       *websocket.Conn
	ctx      context.Context
	cancel   context.CancelFunc
	out      chan outFrame

	agentTypes []string

	closeOnce sync.Once
	closing   atomic.Bool
	// Only the handler goroutine uses the fields below.
	runs      map[uuid.UUID]owned
	flushedAt map[uuid.UUID]time.Time
	dirty     map[uuid.UUID]bool
	wdStop    func() bool
}

// ServeConnect answers the websocket of a runner. The router mounts it for
// GET /api/v1/runner/connect without the session check and the Origin rule.
func (h *Hub) ServeConnect() http.Handler {
	return http.HandlerFunc(h.serveConnect)
}

func (h *Hub) serveConnect(w http.ResponseWriter, r *http.Request) {
	id, err := h.authenticate(r.Context(), r)
	if err != nil {
		var pe *problem.Error
		if errors.As(err, &pe) {
			writeError(w, err)
			return
		}
		if errors.Is(err, auth.ErrUnauthenticated) {
			writeProblemJSON(w, http.StatusUnauthorized, gen.Unauthenticated, "A valid runner token is required", nil)
			return
		}
		h.log.ErrorContext(r.Context(), "runner authentication failed", "error", err)
		writeProblemJSON(w, http.StatusInternalServerError, gen.Internal, "The server failed to handle the request", nil)
		return
	}

	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return // Accept has answered.
	}
	ws.SetReadLimit(wire.MaxTextFrame)
	if !id.Enabled {
		_ = ws.Close(websocket.StatusCode(wire.CloseDisabled), "the runner is disabled")
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	c := &conn{
		h: h, runnerID: id.ID, ws: ws, ctx: ctx, cancel: cancel, out: make(chan outFrame, sendQueue),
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

func (c *conn) sendJSON(frame any) error {
	data, err := wire.Marshal(frame)
	if err != nil {
		return fmt.Errorf("encode frame: %w", err)
	}
	return c.enqueue(outFrame{typ: websocket.MessageText, data: data})
}

func (c *conn) enqueue(f outFrame) error {
	if c.closing.Load() {
		return errors.New("the connection is closing")
	}
	select {
	case c.out <- f:
		return nil
	default:
		// A runner that does not read: end the connection, it reconnects.
		c.dropped()
		return errors.New("the send queue of the connection is full")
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

// watchdog ends the connection when no frame arrives within d.
func (c *conn) watchdog(d time.Duration) {
	if c.wdStop != nil {
		c.wdStop()
	}
	c.wdStop = c.h.clock.AfterFunc(d, func() { c.dropped() })
}

func (c *conn) readFrame() (websocket.MessageType, []byte, error) {
	return c.ws.Read(c.ctx)
}

func (c *conn) serve(ctx context.Context) {
	h := c.h
	c.watchdog(helloTimeout)
	defer func() {
		if c.wdStop != nil {
			c.wdStop()
		}
	}()

	hello, types, ok := c.readHello()
	if !ok {
		return
	}
	c.agentTypes = types

	// Order of the first steps: store the hello, answer with the welcome, then
	// become visible to the engine and let it decide.
	if !c.admit(hello, types) {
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

	if !c.reconcile(hello) {
		return
	}
	c.watchdog(h.timeout)
	c.readLoop()
}

// readHello reads and validates the first frame. A failure closes the connection.
func (c *conn) readHello() (*wire.Hello, []string, bool) {
	typ, data, err := c.readFrame()
	if err != nil {
		c.dropped()
		return nil, nil, false
	}
	if typ != websocket.MessageText {
		c.closeNow(websocket.StatusProtocolError, "the first frame must be the hello")
		return nil, nil, false
	}
	frame, err := parseFrame(data)
	hello, isHello := frame.(*wire.Hello)
	if err != nil || !isHello {
		c.closeNow(websocket.StatusProtocolError, "the first frame must be the hello")
		return nil, nil, false
	}
	if hello.Protocol != wire.Protocol {
		c.closeNow(websocket.StatusCode(wire.CloseProtocol), "the protocol is not supported")
		return nil, nil, false
	}
	types, err := checkHello(hello)
	if err != nil {
		c.closeNow(websocket.StatusProtocolError, "the hello is not valid")
		return nil, nil, false
	}
	return hello, types, true
}

// admit stores the hello of the runner, registers the connection, replaces an
// older one and queues the welcome.
func (c *conn) admit(hello *wire.Hello, types []string) bool {
	h := c.h
	ctx := c.ctx
	now := h.clock.Now()
	problems := hello.Problems
	if problems == nil {
		problems = []string{}
	}
	if types == nil {
		types = []string{}
	}
	if err := h.q.UpdateRunnerHello(ctx, sqlcgen.UpdateRunnerHelloParams{
		ID: c.runnerID, Version: &hello.Version, AgentTypes: types, Problems: problems, SeenAt: now,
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

	for taskID, number := range pending {
		_ = c.sendJSON(wire.Cleanup{Type: wire.TypeCleanup, TaskID: taskID, TaskNumber: number})
	}
	return true
}

type runInfo struct {
	taskID uuid.UUID
	state  string
	size   int64
}

// own looks up a run and returns it when it belongs to this runner. It returns
// nil for an unknown run and for a run of another runner.
func (c *conn) own(runID uuid.UUID) (*runInfo, error) {
	row, err := c.h.q.GetRunOwner(c.ctx, runID)
	if db.IsNoRows(err) {
		return nil, nil //nolint:nilnil // Not found is an answer.
	}
	if err != nil {
		return nil, fmt.Errorf("get run owner: %w", err)
	}
	if row.RunnerID != c.runnerID {
		return nil, nil //nolint:nilnil // Not this runner's run.
	}
	c.runs[runID] = owned{taskID: row.TaskID}
	return &runInfo{taskID: row.TaskID, state: row.State, size: row.RecordingSize}, nil
}

// reconcile hands the hello to the engine and acts on its answer.
func (c *conn) reconcile(hello *wire.Hello) bool {
	h := c.h
	eh := engine.Hello{
		Version: hello.Version, AgentTypes: c.agentTypes, Problems: hello.Problems,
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
	rec, err := h.reports.RunnerConnected(c.ctx, c.runnerID, eh)
	if err != nil {
		h.log.ErrorContext(c.ctx, "the engine could not take the hello", "runner_id", c.runnerID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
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
	h.mu.Lock()
	current := h.conns[c.runnerID] == c
	if current {
		delete(h.conns, c.runnerID)
	}
	h.mu.Unlock()
	if !current {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := h.q.TouchRunner(ctx, sqlcgen.TouchRunnerParams{ID: c.runnerID, SeenAt: h.clock.Now()}); err != nil {
		h.log.WarnContext(ctx, "update of the last seen time failed", "runner_id", c.runnerID, "error", err)
	}
	h.reports.RunnerDisconnected(ctx, c.runnerID)
	h.publish(events.KindRunner, c.runnerID, nil)
}

func (c *conn) readLoop() {
	for {
		typ, data, err := c.readFrame()
		if err != nil {
			return
		}
		c.watchdog(c.h.timeout)
		if typ == websocket.MessageBinary {
			if !c.onOutput(data) {
				return
			}
			continue
		}
		frame, err := parseFrame(data)
		if err != nil {
			c.closeNow(websocket.StatusProtocolError, "the frame is not valid")
			return
		}
		if !c.onFrame(frame) {
			return
		}
	}
}

// onFrame handles a JSON frame. It returns false when the connection ended.
func (c *conn) onFrame(frame any) bool {
	h := c.h
	switch f := frame.(type) {
	case nil:
	case *wire.Hello:
		c.closeNow(websocket.StatusProtocolError, "a second hello")
		return false
	case *wire.Heartbeat:
		if err := h.q.TouchRunner(c.ctx, sqlcgen.TouchRunnerParams{ID: c.runnerID, SeenAt: h.clock.Now()}); err != nil {
			h.log.WarnContext(c.ctx, "update of the last seen time failed", "runner_id", c.runnerID, "error", err)
		}
	case *wire.Started:
		return c.onStarted(f)
	case *wire.Finished:
		return c.onFinished(f)
	case *wire.CheckFinished:
		return c.onCheckFinished(f)
	case *wire.CleanupFinished:
		if f.TaskID == uuid.Nil {
			c.closeNow(websocket.StatusProtocolError, "the frame is not valid")
			return false
		}
		if err := h.reports.CleanupFinished(c.ctx, c.runnerID, f.TaskID); err != nil {
			h.log.ErrorContext(c.ctx, "the engine could not take a cleanup", "runner_id", c.runnerID, "error", err)
			c.fail(websocket.StatusInternalError, "the server failed")
			return false
		}
		h.cleanupDone(c.runnerID, f.TaskID)
	}
	return true
}

// knows returns whether a run belongs to this runner, looking it up once.
func (c *conn) knows(runID uuid.UUID) (bool, error) {
	if _, ok := c.runs[runID]; ok {
		return true, nil
	}
	info, err := c.own(runID)
	return info != nil, err
}

func (c *conn) onStarted(f *wire.Started) bool {
	ok, err := c.knows(f.RunID)
	if err != nil {
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	if !ok {
		c.h.log.WarnContext(c.ctx, "started frame for a run of no one", "runner_id", c.runnerID)
		return true
	}
	if err := c.h.reports.RunStarted(c.ctx, f.RunID); err != nil {
		c.h.log.ErrorContext(c.ctx, "the engine could not take a started run", "run_id", f.RunID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	return true
}

// onOutput stores a binary frame.
func (c *conn) onOutput(frame []byte) bool {
	h := c.h
	runID, offset, data, err := wire.DecodeOutput(frame)
	if err != nil {
		c.closeNow(websocket.StatusProtocolError, "the output frame is not valid")
		return false
	}
	var known int64
	if _, ok := c.runs[runID]; !ok {
		in, err := c.own(runID)
		if err != nil {
			c.fail(websocket.StatusInternalError, "the server failed")
			return false
		}
		if in == nil {
			return true // Output of a run that is not this runner's: dropped.
		}
		known = in.size
	}
	size, err := h.store.Append(runID, known, offset, data)
	switch {
	case errors.Is(err, ErrGap):
		c.closeNow(websocket.StatusCode(wire.CloseResendOutput), "output is missing, send it again")
		return false
	case err != nil:
		h.log.ErrorContext(c.ctx, "storing output failed", "run_id", runID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	c.note(c.ctx, runID, size)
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

func (c *conn) flush(ctx context.Context, runID uuid.UUID, size int64, now time.Time) {
	h := c.h
	ctx = context.WithoutCancel(ctx)
	if err := h.q.UpdateRunRecordingSize(ctx, sqlcgen.UpdateRunRecordingSizeParams{ID: runID, Size: size, Now: now}); err != nil {
		h.log.WarnContext(ctx, "update of the recording size failed", "run_id", runID, "error", err)
		return
	}
	stored := min(size, h.store.max)
	if err := h.q.UpsertRecording(ctx, sqlcgen.UpsertRecordingParams{
		RunID: runID, FileName: FileName(runID), SizeBytes: stored, ExpiresAt: ptr(now.Add(h.retention)), Now: now,
	}); err != nil {
		h.log.WarnContext(ctx, "update of the recording row failed", "run_id", runID, "error", err)
		return
	}
	c.flushedAt[runID] = now
	delete(c.dirty, runID)
	var task *uuid.UUID
	if o, ok := c.runs[runID]; ok {
		t := o.taskID
		task = &t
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

func (c *conn) onFinished(f *wire.Finished) bool {
	h := c.h
	if err := checkFinished(f); err != nil {
		c.closeNow(websocket.StatusProtocolError, "the finished frame is not valid")
		return false
	}
	info, err := c.own(f.RunID)
	if err != nil {
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	if info == nil {
		// The server does not know the run, or it is another runner's. A run no
		// one knows is acknowledged, so the runner stops sending it.
		if _, err := h.q.GetRunOwner(c.ctx, f.RunID); db.IsNoRows(err) {
			_ = c.sendJSON(wire.FinishedAck{Type: wire.TypeFinishedAck, RunID: f.RunID})
		}
		return true
	}

	received, err := h.store.Received(f.RunID, info.size)
	if err != nil {
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	if received < f.OutputSize {
		c.closeNow(websocket.StatusCode(wire.CloseResendOutput), "output is missing, send it again")
		return false
	}
	c.flush(c.ctx, f.RunID, received, h.clock.Now())

	err = h.reports.RunFinished(c.ctx, f.RunID, engine.RunFinished{
		ExitCode: f.ExitCode, OutputSize: f.OutputSize, TimedOut: f.TimedOut, Stopped: f.Stopped,
		UsageLimit: f.UsageLimit, UsageLimitUntil: usageLimitUntil(f), Result: f.Result, Error: f.Error,
	})
	if err != nil {
		// No acknowledgement: the runner keeps the frame and sends it after it reconnects.
		h.log.ErrorContext(c.ctx, "the engine could not take a finished run", "run_id", f.RunID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	h.store.End(f.RunID)
	_ = c.sendJSON(wire.FinishedAck{Type: wire.TypeFinishedAck, RunID: f.RunID})
	return true
}

func (c *conn) onCheckFinished(f *wire.CheckFinished) bool {
	h := c.h
	if err := checkCheckFinished(f); err != nil {
		c.closeNow(websocket.StatusProtocolError, "the frame is not valid")
		return false
	}
	row, err := h.q.GetCheckOwner(c.ctx, f.CheckID)
	if db.IsNoRows(err) || (err == nil && row.RunnerID != c.runnerID) {
		return true // Not this runner's check.
	}
	if err != nil {
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	if err := h.reports.CheckFinished(c.ctx, f.CheckID, f.Outcome, f.Detail); err != nil {
		h.log.ErrorContext(c.ctx, "the engine could not take a finished check", "check_id", f.CheckID, "error", err)
		c.fail(websocket.StatusInternalError, "the server failed")
		return false
	}
	return true
}
