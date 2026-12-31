// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
)

// A live connection ends when its runner is disabled, deleted or gets a new
// token, at the next heartbeat.
func TestHeartbeatChecksTheRunnerStillMayStay(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(e *env)
		code   int
	}{
		{"new token", func(e *env) {
			e.exec(`UPDATE runners SET token_hash = decode(repeat('ab', 32), 'hex') WHERE id = $1`, e.runnerID)
		}, int(websocket.StatusPolicyViolation)},
		{"deleted", func(e *env) { e.exec(`DELETE FROM runners WHERE id = $1`, e.runnerID) }, int(websocket.StatusPolicyViolation)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			c, _ := e.connect(wire.Hello{Version: "1"})
			recv(t, e.reports.hellos, "hello")
			// While nothing changed, heartbeats are fine.
			c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat})
			recv(t, e.handled, "the first heartbeat")

			tt.change(e)
			c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat})
			if got := c.closeCode(); got != tt.code {
				t.Errorf("close code = %d, want %d", got, tt.code)
			}
			recv(t, e.reports.disconnected, "RunnerDisconnected")
		})
	}
}

// A disabled runner finishes the runs it has: it stays connected.
func TestDisabledRunnerWithLiveRunsStays(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	e.exec(`UPDATE runners SET enabled = false WHERE id = $1`, e.runnerID)
	c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat})
	recv(t, e.handled, "the heartbeat")
	noRecv(t, e.reports.disconnected, "a disconnect of a disabled runner")

	c.sendOutput(s.RunID, 0, []byte("still running"))
	e.waitSize(s.RunID, 13)
	exit := 0
	c.sendJSON(wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, ExitCode: &exit, OutputSize: 13})
	recv(t, e.reports.finished, "RunFinished")
	expect[*wire.FinishedAck](c)
	_ = c.ws.CloseNow()
	recv(t, e.reports.disconnected, "disconnect")

	// A connection of a disabled runner is allowed while a run is alive.
	live := e.seedRun(e.runnerID, "running")
	if c2, _ := e.connect(wire.Hello{Version: "1"}); c2 == nil {
		t.Fatal("a disabled runner with a live run could not connect")
	}
	recv(t, e.reports.hellos, "hello of the disabled runner")
	// Once nothing runs, it is refused with 4001.
	_ = live
	e.exec(`UPDATE runs SET state = 'lost', ended_at = now() WHERE ended_at IS NULL`)
	e.clock.Advance(2 * time.Minute)
	c3, _, err := e.dial(e.token)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if got := c3.closeCode(); got != wire.CloseDisabled {
		t.Errorf("close code = %d, want %d", got, wire.CloseDisabled)
	}
}

func TestDropEndsTheConnectionAtOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	e.hub.Drop(uuid.New()) // Another runner: nothing happens.
	e.hub.Drop(e.runnerID)
	if got := c.closeCode(); got != int(websocket.StatusPolicyViolation) {
		t.Errorf("close code = %d, want policy violation", got)
	}
	recv(t, e.reports.disconnected, "RunnerDisconnected")
	if len(e.hub.Connected()) != 0 {
		t.Error("the runner is still listed")
	}
}

// A runner that dials first may need half a minute to build its hello.
func TestHelloMayTakeHalfAMinute(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c, _, err := e.dial(e.token)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	e.clock.Advance(45 * time.Second)
	c.sendJSON(wire.Hello{Type: wire.TypeHello, Protocol: wire.Protocol, Version: "1"})
	expect[*wire.Welcome](c)

	// A runner that never says hello is dropped after a minute.
	silent, _, err := e.dial(e.token)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	// The dial can return before the hub armed the watchdog for the hello.
	e.clock.waitTimer(t, runnerhub.HelloTimeout)
	e.clock.Advance(61 * time.Second)
	// The read ends with its own deadline when the hub keeps the connection.
	if _, err := silent.next(); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a silent connection stayed: %v", err)
	}
}

// A late disconnect of an older connection must not follow the start of a newer one.
func TestDisconnectNeverFollowsAFasterReconnect(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	gate := make(chan struct{})
	e.reports.mu.Lock()
	e.reports.disconnectGate = gate
	e.reports.mu.Unlock()

	first, _ := e.connect(wire.Hello{Version: "first"})
	recv(t, e.reports.hellos, "first hello")
	_ = first.ws.CloseNow()
	// The engine is busy with the disconnect of the first connection.
	recv(t, e.reports.disconnected, "RunnerDisconnected")

	type result struct{ err error }
	done := make(chan result, 1)
	go func() {
		c, _, err := e.dial(e.token)
		if err == nil {
			c.sendJSON(wire.Hello{Type: wire.TypeHello, Protocol: wire.Protocol, Version: "second"})
		}
		done <- result{err}
	}()
	if r := recv(t, done, "the second dial"); r.err != nil {
		t.Fatalf("dial: %v", r.err)
	}
	noRecv(t, e.reports.hellos, "RunnerConnected before the disconnect is through")

	close(gate)
	if hello := recv(t, e.reports.hellos, "the second hello"); hello.Version != "second" {
		t.Errorf("hello = %+v", hello)
	}
	want := []string{"connected first", "disconnected", "connected second"}
	if got := e.reports.orderNow(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("order = %v, want %v", got, want)
	}
	e.waitReady()
	if len(e.hub.Connected()) != 1 {
		t.Error("the new connection is not listed")
	}
}

// A slow engine is not a silent runner.
func TestWatchdogWaitsForTheEngine(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	gate := make(chan struct{})
	e.reports.mu.Lock()
	e.reports.finishGate = gate
	e.reports.mu.Unlock()
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	exit := 0
	noRecv(t, e.handled, "a handled frame before the finished frame")
	c.sendJSON(wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, ExitCode: &exit})
	recv(t, e.reports.finished, "RunFinished")
	e.clock.Advance(3 * time.Minute) // The engine takes its time.
	noRecv(t, e.reports.disconnected, "a disconnect while the engine works")
	close(gate)
	expect[*wire.FinishedAck](c)
	// The watchdog is armed again afterwards, which can be later than the ack.
	recv(t, e.handled, "the finished frame to be handled")
	e.clock.Advance(46 * time.Second)
	recv(t, e.reports.disconnected, "the disconnect of a silent runner")
}

// The tail of a run is kept until the hub acknowledged the finished frame, also
// when the engine marked the run stopped or lost meanwhile.
func TestTailOfARunTheEngineEndedIsKept(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	c.sendOutput(s.RunID, 0, []byte("abc"))
	e.waitSize(s.RunID, 3)

	e.exec(`UPDATE runs SET state = 'stopped', ended_at = now() WHERE id = $1`, s.RunID)
	e.clock.Advance(10 * time.Second) // The connection looks the state up again.
	c.sendOutput(s.RunID, 3, []byte("def"))
	exit := 0
	c.sendJSON(wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, ExitCode: &exit, OutputSize: 6})
	recv(t, e.reports.finished, "RunFinished")
	expect[*wire.FinishedAck](c)
	if got := string(e.recording(s.RunID)); got != "abcdef" {
		t.Errorf("recording = %q, want the tail too", got)
	}

	// After the acknowledgment further output is dropped, and a repeated
	// finished frame is acknowledged again without a second report.
	c.sendOutput(s.RunID, 6, []byte("late"))
	c.sendJSON(wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, ExitCode: &exit, OutputSize: 6})
	expect[*wire.FinishedAck](c)
	noRecv(t, e.reports.finished, "a second RunFinished")
	if got := string(e.recording(s.RunID)); got != "abcdef" {
		t.Errorf("recording after the acknowledgment = %q", got)
	}
}

func TestStuckEngineCallEndsTheConnection(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, 0, func(o *runnerhub.Options) { o.FrameTimeout = 300 * time.Millisecond })
	s := e.seedRun(e.runnerID, "running")
	e.reports.mu.Lock()
	e.reports.finishWaitsForContext = true
	e.reports.mu.Unlock()
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	exit := 0
	c.sendJSON(wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, ExitCode: &exit})
	recv(t, e.reports.finished, "RunFinished")
	if got := c.closeCode(); got != int(websocket.StatusInternalError) {
		t.Errorf("close code = %d, want an internal error", got)
	}
	recv(t, e.reports.disconnected, "disconnect")
}

func TestPruneForgetsTheLockOfADeletedRunner(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	_ = c.ws.CloseNow()
	recv(t, e.reports.disconnected, "disconnect")
	if e.hub.TrackedRunners() == 0 {
		t.Fatal("no lock was made")
	}
	if err := e.hub.PruneCleanups(t.Context()); err != nil {
		t.Fatal(err)
	}
	if e.hub.TrackedRunners() == 0 {
		t.Error("the lock of a runner that exists was dropped")
	}
	e.exec(`DELETE FROM runners WHERE id = $1`, e.runnerID)
	// unregister reports the disconnect while it still holds the lock of the
	// runner, so a first pass can find the lock taken and keeps it. A later
	// pass drops it.
	deadline := time.Now().Add(wait)
	for {
		if err := e.hub.PruneCleanups(t.Context()); err != nil {
			t.Fatal(err)
		}
		got := e.hub.TrackedRunners()
		if got == 0 {
			return
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("locks = %d, want 0", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStartFrameThatCannotBeEncodedIsNotAGoneRunner(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	e.waitReady()
	err := e.hub.StartRun(t.Context(), e.runnerID, engine.RunStart{
		RunID: uuid.New(), AgentType: "claude", Brief: strings.Repeat("b", wire.MaxTextFrame+1),
	})
	if err == nil || errors.Is(err, engine.ErrRunnerGone) {
		t.Errorf("StartRun = %v, want an encoding error", err)
	}
	var tooLarge *wire.FrameTooLargeError
	if !errors.As(err, &tooLarge) {
		t.Errorf("StartRun = %v, want a *wire.FrameTooLargeError", err)
	}
	_ = c
}

func TestRecordingSizeIsWhatTheServerHolds(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	chunk := make([]byte, 1<<20)
	var off int64
	for range 51 { // 51 MiB: the last one is beyond the 50 MiB the server keeps.
		e.append(s.RunID, off, chunk)
		off += int64(len(chunk))
	}
	resp, data := e.get("/v1/runs/"+s.RunID.String()+"/recording?offset="+strconv.Itoa(50<<20), true)
	if resp.StatusCode != http.StatusOK || len(data) != 0 || resp.Header.Get("X-Recording-Size") != strconv.Itoa(50<<20) {
		t.Errorf("tail = %d, %d bytes, size %q", resp.StatusCode, len(data), resp.Header.Get("X-Recording-Size"))
	}
}

func TestCleanupsOfADeletedRunnerAreDropped(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	gone := uuid.New()
	if err := e.hub.Cleanup(t.Context(), gone, uuid.New(), 1, "windkraft/1"); err != nil {
		t.Fatal(err)
	}
	if err := e.hub.Cleanup(t.Context(), e.runnerID, uuid.New(), 2, "windkraft/2"); err != nil {
		t.Fatal(err)
	}
	if got := e.hub.PendingCleanups(); got != 2 {
		t.Fatalf("pending = %d, want 2", got)
	}
	if err := e.hub.PruneCleanups(t.Context()); err != nil {
		t.Fatalf("PruneCleanups: %v", err)
	}
	if got := e.hub.PendingCleanups(); got != 1 {
		t.Errorf("pending = %d, want only the one of the runner that exists", got)
	}
}

func TestTerminalViewersAreLimited(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	url := e.wsURL("/v1/runs/" + s.RunID.String() + "/terminal")
	header := http.Header{"Cookie": {"__Host-session=" + sessionCookie}, "Origin": {webOrigin}}
	for range runnerhub.MaxViewers {
		dialOK(t, url, header)
	}
	if got := dialStatus(t, url, header); got != http.StatusTooManyRequests {
		t.Errorf("viewer %d = status %d, want 429", runnerhub.MaxViewers+1, got)
	}
}

// The terminal learns that a run ended from one poll per run, not from every viewer.
func TestTerminalEndsWhenTheRunEndsWithoutTheHub(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	ws := dialOK(t, e.wsURL("/v1/runs/"+s.RunID.String()+"/terminal"),
		http.Header{"Cookie": {"__Host-session=" + sessionCookie}, "Origin": {webOrigin}})
	// The engine marks the run lost: no finished frame, no call of the hub.
	e.exec(`UPDATE runs SET state = 'lost', ended_at = now() WHERE id = $1`, s.RunID)
	ctx, cancel := context.WithTimeout(t.Context(), wait)
	defer cancel()
	typ, data, err := ws.Read(ctx)
	if err != nil || typ != websocket.MessageText || string(data) != `{"type":"end"}` {
		t.Errorf("frame = %v %q %v", typ, data, err)
	}
}

func TestAuthenticationFaultIsAnErrorOfTheServer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.pool.Close() // Every query fails now.
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, e.srv.URL+"/v1/runner/connect", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusInternalServerError || resp.Header.Get("Content-Type") != "application/problem+json" {
		t.Errorf("status = %d, content type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}

// The download moves its write deadline with the progress.
type deadlineWriter struct {
	*httptest.ResponseRecorder
	deadlines int
}

func (d *deadlineWriter) SetWriteDeadline(time.Time) error {
	d.deadlines++
	return nil
}

func TestRecordingDownloadMovesTheWriteDeadline(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "succeeded")
	chunk := make([]byte, 64<<10)
	for i := range 3 {
		e.append(s.RunID, int64(i*len(chunk)), chunk)
	}
	h := runnerhub.NewHandlers(runnerhub.HandlerOptions{Pool: e.pool, Store: e.store})
	resp, err := h.GetRunRecording(t.Context(), gen.GetRunRecordingRequestObject{RunId: s.RunID})
	if err != nil {
		t.Fatalf("GetRunRecording: %v", err)
	}
	w := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
	visit, ok := resp.(interface {
		VisitGetRunRecordingResponse(http.ResponseWriter) error
	})
	if !ok {
		t.Fatalf("response %T has no visitor", resp)
	}
	if err := visit.VisitGetRunRecordingResponse(w); err != nil {
		t.Fatalf("visit: %v", err)
	}
	if w.Body.Len() != 3*len(chunk) || w.deadlines < 3 {
		t.Errorf("body = %d bytes, deadlines set = %d, want one per chunk", w.Body.Len(), w.deadlines)
	}
}

// A run above the cap that the hub acknowledged is acknowledged again, also
// after a restart: the recording never holds the bytes the size counts.
func TestRepeatedFinishedAboveTheCapIsAcknowledged(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, 10, nil)
	s := e.seedRun(e.runnerID, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	c.sendOutput(s.RunID, 0, []byte("0123456789"))
	c.sendOutput(s.RunID, 10, []byte("ab")) // Above the cap: counted, not kept.
	exit := 0
	finished := wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, ExitCode: &exit, OutputSize: 12}
	c.sendJSON(finished)
	recv(t, e.reports.finished, "RunFinished")
	expect[*wire.FinishedAck](c)

	// The acknowledgment is lost: the runner sends the frame again.
	c.sendJSON(finished)
	expect[*wire.FinishedAck](c)

	// After a restart the set is empty. The row remembers.
	e.hub.ForgetAcked()
	_ = c.ws.CloseNow()
	recv(t, e.reports.disconnected, "disconnect")
	c2, welcome := e.connect(wire.Hello{Version: "1", Runs: []wire.RunReport{{RunID: s.RunID, State: wire.RunFinished}}})
	recv(t, e.reports.hellos, "second hello")
	_ = welcome
	c2.sendJSON(finished)
	expect[*wire.FinishedAck](c2)
	noRecv(t, e.reports.finished, "a second RunFinished")

	// Output of the run is dropped, also with an empty set.
	c2.sendOutput(s.RunID, 12, []byte("late"))
	c2.sendJSON(finished)
	expect[*wire.FinishedAck](c2)
	if got := string(e.recording(s.RunID)); got != "0123456789" {
		t.Errorf("recording = %q", got)
	}
}

func TestDisabledRunnerWithAPendingCheckMayConnect(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "succeeded")
	e.exec(`INSERT INTO checks (task_id, runner_id, step_key, action, timeout_seconds) VALUES ($1, $2, 'ci', 'wait_for_ci', 60)`, s.TaskID, e.runnerID)
	e.exec(`UPDATE runners SET enabled = false WHERE id = $1`, e.runnerID)
	if c, _ := e.connect(wire.Hello{Version: "1"}); c == nil {
		t.Fatal("no connection")
	}
	recv(t, e.reports.hellos, "hello")
}

func TestHangingConnectCallDoesNotBlockTheNextConnection(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, 0, func(o *runnerhub.Options) { o.FrameTimeout = 300 * time.Millisecond })
	e.reports.mu.Lock()
	e.reports.connectWaitsForContext = true
	e.reports.mu.Unlock()
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	if got := c.closeCode(); got != int(websocket.StatusInternalError) {
		t.Errorf("close code = %d, want an internal error", got)
	}
	e.reports.mu.Lock()
	e.reports.connectWaitsForContext = false
	e.reports.mu.Unlock()
	c2, _ := e.connect(wire.Hello{Version: "2"})
	if hello := recv(t, e.reports.hellos, "second hello"); hello.Version != "2" {
		t.Errorf("hello = %+v", hello)
	}
	_ = c2
}

func TestConnectProblem(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name     string
		observed bool
		status   int
		code     gen.ErrorCode
		title    string
	}{
		{"missing token", false, 401, gen.Unauthenticated, "A valid runner token is required"},
		{"observed missing token", true, 401, gen.Unauthenticated, "A valid runner token is required"},
		{"failed lookup", false, 500, gen.Internal, problem.ErrInternal.Title},
		{"observed failed lookup", true, 500, gen.Internal, problem.ErrInternal.Title},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			ctx := t.Context()
			var causes []error
			if tt.observed {
				ctx = problem.WithRecord(ctx, func(err error) { causes = append(causes, err) })
			}
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/runner/connect", nil)
			if tt.status == 500 {
				e.pool.Close()
				req.Header.Set("Authorization", "Bearer "+e.token)
			}
			rec := httptest.NewRecorder()
			e.hub.ServeConnect().ServeHTTP(rec, req)
			var p gen.Problem
			if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
				t.Fatal(err)
			}
			if rec.Code != tt.status || p.Code != tt.code || p.Title != tt.title || p.Detail != nil ||
				strings.Contains(rec.Body.String(), "look up") ||
				strings.Contains(rec.Body.String(), e.token) || strings.Contains(e.logs.String(), e.token) {
				t.Fatal("unexpected or unsafe authentication failure")
			}
			wantLogs := 0
			if tt.observed {
				if len(causes) != 1 || (tt.status == 500 && !strings.Contains(causes[0].Error(), "look up the runner")) {
					t.Errorf("unexpected causes: %v", causes)
				}
			} else if tt.status == 500 {
				wantLogs = 1
			}
			if got := strings.Count(e.logs.String(), "runner authentication failed"); got != wantLogs {
				t.Errorf("got %d diagnostics, want %d", got, wantLogs)
			}
		})
	}
}
