// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"context"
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
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
)

// A live connection ends when its runner is disabled, deleted or gets a new
// token, at the next heartbeat.
func TestHeartbeatChecksTheRunnerStillMayStay(t *testing.T) {
	tests := []struct {
		name   string
		change func(e *env)
		code   int
	}{
		{"disabled", func(e *env) { e.exec(`UPDATE runners SET enabled = false WHERE id = $1`, e.runnerID) }, wire.CloseDisabled},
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

func TestDropEndsTheConnectionAtOnce(t *testing.T) {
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
	e := newEnv(t)
	c, _, err := e.dial(e.token, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	e.clock.Advance(45 * time.Second)
	c.sendJSON(wire.Hello{Type: wire.TypeHello, Protocol: wire.Protocol, Version: "1"})
	expect[*wire.Welcome](c)

	// A runner that never says hello is dropped after a minute.
	silent, _, err := e.dial(e.token, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	e.clock.Advance(61 * time.Second)
	if _, err := silent.next(); err == nil {
		t.Error("a silent connection stayed")
	}
}

// A late disconnect of an older connection must not follow the start of a newer one.
func TestDisconnectNeverFollowsAFasterReconnect(t *testing.T) {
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
		c, _, err := e.dial(e.token, nil)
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
	if len(e.hub.Connected()) != 1 {
		t.Error("the new connection is not listed")
	}
}

// A slow engine is not a silent runner.
func TestWatchdogWaitsForTheEngine(t *testing.T) {
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	gate := make(chan struct{})
	e.reports.mu.Lock()
	e.reports.finishGate = gate
	e.reports.mu.Unlock()
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	exit := 0
	c.sendJSON(wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, ExitCode: &exit})
	recv(t, e.reports.finished, "RunFinished")
	e.clock.Advance(3 * time.Minute) // The engine takes its time.
	noRecv(t, e.reports.disconnected, "a disconnect while the engine works")
	close(gate)
	expect[*wire.FinishedAck](c)
	// The watchdog is armed again afterwards.
	e.clock.Advance(46 * time.Second)
	recv(t, e.reports.disconnected, "the disconnect of a silent runner")
}

func TestOutputOfAnEndedRunIsDropped(t *testing.T) {
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "lost")
	e.append(s.RunID, 0, []byte("kept"))
	c, welcome := e.connect(wire.Hello{Version: "1", Runs: []wire.RunReport{{RunID: s.RunID, State: wire.RunRunning}}})
	recv(t, e.reports.hellos, "hello")
	if len(welcome.Runs) != 1 || welcome.Runs[0].ReceivedOffset != 4 {
		t.Fatalf("welcome = %+v", welcome.Runs)
	}
	c.sendOutput(s.RunID, 4, []byte("late"))
	// A finished frame for the ended run is acknowledged, not answered with
	// 4004, although the dropped bytes never arrived.
	exit := 0
	c.sendJSON(wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, ExitCode: &exit, OutputSize: 8})
	recv(t, e.reports.finished, "RunFinished")
	expect[*wire.FinishedAck](c)
	if got := string(e.recording(s.RunID, 0)); got != "kept" {
		t.Errorf("recording = %q, want only the bytes of before", got)
	}
}

func TestStartFrameThatCannotBeEncodedIsNotAGoneRunner(t *testing.T) {
	e := newEnv(t)
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	err := e.hub.StartRun(t.Context(), e.runnerID, engine.RunStart{
		RunID: uuid.New(), AgentType: "claude", Brief: strings.Repeat("b", wire.MaxTextFrame+1),
	})
	if err == nil || errors.Is(err, engine.ErrRunnerGone) {
		t.Errorf("StartRun = %v, want an encoding error", err)
	}
	_ = c
}

func TestRecordingSizeIsWhatTheServerHolds(t *testing.T) {
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	chunk := make([]byte, 1<<20)
	var off int64
	for range 51 { // 51 MiB: the last one is beyond the 50 MiB the server keeps.
		e.append(s.RunID, off, chunk)
		off += int64(len(chunk))
	}
	resp, data := e.get("/api/v1/runs/"+s.RunID.String()+"/recording?offset="+strconv.Itoa(50<<20), true)
	if resp.StatusCode != http.StatusOK || len(data) != 0 || resp.Header.Get("X-Recording-Size") != strconv.Itoa(50<<20) {
		t.Errorf("tail = %d, %d bytes, size %q", resp.StatusCode, len(data), resp.Header.Get("X-Recording-Size"))
	}
}

func TestCleanupsOfADeletedRunnerAreDropped(t *testing.T) {
	e := newEnv(t)
	gone := uuid.New()
	if err := e.hub.Cleanup(t.Context(), gone, uuid.New(), 1); err != nil {
		t.Fatal(err)
	}
	if err := e.hub.Cleanup(t.Context(), e.runnerID, uuid.New(), 2); err != nil {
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
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	url := e.wsURL("/api/v1/runs/" + s.RunID.String() + "/terminal")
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
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	ws := dialOK(t, e.wsURL("/api/v1/runs/"+s.RunID.String()+"/terminal"),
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
	e := newEnv(t)
	e.pool.Close() // Every query fails now.
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, e.srv.URL+"/api/v1/runner/connect", nil)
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
