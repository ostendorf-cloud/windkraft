// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestTokenCheck(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	disabledID, disabledToken := e.addRunner("off", false)
	_ = disabledID

	tests := []struct {
		name   string
		token  string
		header http.Header
		query  string
		status int
	}{
		{"no token", "", nil, "", http.StatusUnauthorized},
		{"wrong token", "wkr_wrong", nil, "", http.StatusUnauthorized},
		{"token only in the query", "", nil, "?token=" + e.token, http.StatusUnauthorized},
		{"token in header and query", e.token, nil, "?token=" + e.token, http.StatusUnauthorized},
		{"other scheme", "", http.Header{"Authorization": {"Basic " + e.token}}, "", http.StatusUnauthorized},
		{"two headers", e.token, http.Header{"Authorization": {"Bearer " + e.token, "Bearer x"}}, "", http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e.hubLimiterReset(t)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, e.srv.URL+"/v1/runner/connect"+tt.query, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "websocket")
			req.Header.Set("Sec-WebSocket-Version", "13")
			req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
			for k, v := range tt.header {
				req.Header[k] = v
			}
			if tt.token != "" && tt.header == nil {
				req.Header.Set("Authorization", "Bearer "+tt.token)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != tt.status {
				t.Errorf("status = %d, want %d", resp.StatusCode, tt.status)
			}
		})
	}

	t.Run("a disabled runner is closed with 4001", func(t *testing.T) {
		c, _, err := e.dial(disabledToken)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		if got := c.closeCode(); got != wire.CloseDisabled {
			t.Errorf("close code = %d, want %d", got, wire.CloseDisabled)
		}
	})

	t.Run("a valid token connects without an Origin", func(t *testing.T) {
		c, _ := e.connect(wire.Hello{Version: "1.0.0"})
		_ = c
		recv(t, e.reports.hellos, "the hello")
	})
}

// hubLimiterReset spends no time: the failed attempts of earlier cases would
// block the address, so the test waits for a new window of the limiter.
func (e *env) hubLimiterReset(t *testing.T) {
	t.Helper()
	e.clock.Advance(2 * time.Minute)
}

func TestFailedTokensAreRateLimited(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	status := func() int {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, e.srv.URL+"/v1/runner/connect", nil)
		req.Header.Set("Authorization", "Bearer wkr_wrong")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := resp.Body.Close(); err != nil {
				t.Errorf("close response: %v", err)
			}
		}()
		if resp.StatusCode == http.StatusTooManyRequests {
			var problem gen.Problem
			if err := json.NewDecoder(resp.Body).Decode(&problem); err != nil || problem.Code != gen.RateLimited {
				t.Fatalf("rate limit problem = %s, %v", problem.Code, err)
			}
			if got := resp.Header.Get("Retry-After"); got != "61" {
				t.Errorf("Retry-After = %q, want 61", got)
			}
		}
		return resp.StatusCode
	}
	var last int
	for range 12 {
		last = status()
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("after many failures: status = %d, want 429", last)
	}
	// A valid token from the blocked address waits too.
	if c, status, err := e.dial(e.token); err == nil {
		_ = c
		t.Error("a blocked address connected")
	} else if status != http.StatusTooManyRequests {
		t.Errorf("blocked dial: status %d, %v", status, err)
	}
	e.clock.Advance(61 * time.Second)
	if c, _ := e.connect(wire.Hello{Version: "1"}); c == nil {
		t.Error("no connection after the window")
	}
}

func TestHelloAndWelcome(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	other, _ := e.addRunner("other", true)
	foreign := e.seedRun(other, "running")
	e.append(s.RunID, 0, []byte("abcdef")) // 6 bytes held.

	c, welcome := e.connect(wire.Hello{
		Version:    "1.2.3",
		AgentTypes: []gen.AgentType{gen.Claude, "bogus", gen.Claude, gen.Codex, gen.Opencode},
		Problems:   []string{"gh is not signed in"},
		Runs: []wire.RunReport{
			{RunID: s.RunID, State: wire.RunRunning},
			{RunID: foreign.RunID, State: wire.RunRunning}, // Not this runner's.
			{RunID: uuid.New(), State: wire.RunFinished},   // Not known.
		},
		Checks:     []uuid.UUID{uuid.New()},
		Workspaces: []uuid.UUID{uuid.New()},
	})
	if welcome.HeartbeatSeconds != 15 {
		t.Errorf("heartbeat = %d, want 15", welcome.HeartbeatSeconds)
	}
	if len(welcome.Runs) != 1 || welcome.Runs[0].RunID != s.RunID || welcome.Runs[0].ReceivedOffset != 6 {
		t.Errorf("welcome runs = %+v", welcome.Runs)
	}

	hello := recv(t, e.reports.hellos, "RunnerConnected")
	if hello.Version != "1.2.3" || !slices.Equal(hello.AgentTypes, []string{"claude", "codex", "opencode"}) ||
		!slices.Equal(hello.LiveRuns, []uuid.UUID{s.RunID}) || len(hello.FinishedRuns) != 0 ||
		len(hello.Checks) != 1 || len(hello.Workspaces) != 1 || len(hello.Problems) != 1 {
		t.Errorf("hello for the engine = %+v", hello)
	}

	var version string
	var types, problems []string
	var seen *time.Time
	if err := e.pool.QueryRow(t.Context(), `SELECT version, agent_types, problems, last_seen_at FROM runners WHERE id = $1`, e.runnerID).
		Scan(&version, &types, &problems, &seen); err != nil {
		t.Fatalf("read runner: %v", err)
	}
	if version != "1.2.3" || !slices.Equal(types, []string{"claude", "codex", "opencode"}) || len(problems) != 1 || seen == nil {
		t.Errorf("runner row = %q %v %v %v", version, types, problems, seen)
	}
	if n := e.bus.count(events.KindRunner, e.runnerID); n == 0 {
		t.Error("no runner event")
	}
	e.waitReady()
	if got := e.hub.Connected(); len(got) != 1 || got[0].ID != e.runnerID || !slices.Equal(got[0].AgentTypes, []string{"claude", "codex", "opencode"}) {
		t.Errorf("Connected = %+v", got)
	}
	_ = c
}

func TestOldProtocolAndBadHello(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for name, tt := range map[string]struct {
		hello wire.Hello
		code  int
	}{
		"protocol 1":     {wire.Hello{Type: wire.TypeHello, Protocol: 1, Version: "1"}, wire.CloseProtocol},
		"protocol 2":     {wire.Hello{Type: wire.TypeHello, Protocol: 2, Version: "0.8.0"}, wire.CloseProtocol},
		"newer protocol": {wire.Hello{Type: wire.TypeHello, Protocol: wire.Protocol + 1, Version: "1"}, wire.CloseProtocol},
		"wrong type":     {wire.Hello{Type: wire.TypeHeartbeat, Protocol: wire.Protocol, Version: "1"}, 1002},
	} {
		t.Run(name, func(t *testing.T) {
			e.clock.Advance(2 * time.Minute)
			c, _, err := e.dial(e.token)
			if err != nil {
				t.Fatalf("dial: %v", err)
			}
			c.sendJSON(tt.hello)
			if got := c.closeCode(); got != tt.code {
				t.Errorf("close code = %d, want %d", got, tt.code)
			}
		})
	}
}

func TestAnOlderRunnerIsStoredAsOutdated(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	refuse := func(protocol int, version string) {
		t.Helper()
		c, _, err := e.dial(e.token)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		c.sendJSON(wire.Hello{Type: wire.TypeHello, Protocol: protocol, Version: version})
		if got := c.closeCode(); got != wire.CloseProtocol {
			t.Fatalf("close code = %d, want %d", got, wire.CloseProtocol)
		}
	}
	state := func() (since, seen *time.Time, version *string) {
		t.Helper()
		if err := e.pool.QueryRow(t.Context(), `SELECT outdated_since, last_seen_at, version FROM runners WHERE id = $1`, e.runnerID).
			Scan(&since, &seen, &version); err != nil {
			t.Fatalf("read runner: %v", err)
		}
		return since, seen, version
	}
	events := func() int { return e.bus.count(events.KindRunner, e.runnerID) }

	refuse(wire.Protocol+1, "9.0.0")
	if since, _, _ := state(); since != nil || events() != 0 {
		t.Fatalf("a newer runner: since %v, %d events", since, events())
	}
	refuse(2, "0.5.0\x00")
	first, seen, version := state()
	if first == nil || seen != nil || version == nil || *version != "0.5.0" || events() != 1 {
		t.Fatalf("an older runner: %v %v %v, %d events", first, seen, version, events())
	}
	// A service manager restarts the runner again and again: the state stays and nothing is told.
	e.clock.Advance(2 * time.Minute)
	refuse(2, "0.5.0")
	if since, _, _ := state(); since == nil || !since.Equal(*first) || events() != 1 {
		t.Fatalf("a second refusal: since %v, %d events", since, events())
	}
	e.connect(wire.Hello{Version: "1.0.0"})
	recv(t, e.reports.hellos, "hello")
	if since, _, _ := state(); since != nil {
		t.Errorf("after a valid hello: since %v", since)
	}
}

// A hello with odd values is cleaned, not refused: the runner would only
// reconnect and send it again.
func TestOddHelloIsCleanedNotRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	good := e.seedRun(e.runnerID, "running")
	_, welcome := e.connect(wire.Hello{
		Version:  strings.Repeat("v", 150) + "\x00",
		Problems: append(make([]string, 25), "a\x00b"),
		Runs: []wire.RunReport{
			{State: wire.RunRunning},
			{RunID: uuid.New(), State: "weird"},
			{RunID: good.RunID, State: wire.RunRunning},
		},
		Checks:     []uuid.UUID{uuid.Nil, uuid.New()},
		Workspaces: []uuid.UUID{uuid.Nil},
	})
	hello := recv(t, e.reports.hellos, "hello")
	if len(hello.Version) != 100 || len(hello.Problems) != 20 || len(hello.LiveRuns) != 1 || len(hello.Checks) != 1 || len(hello.Workspaces) != 0 {
		t.Errorf("hello for the engine = %+v", hello)
	}
	if len(welcome.Runs) != 1 || welcome.Runs[0].RunID != good.RunID {
		t.Errorf("welcome runs = %+v", welcome.Runs)
	}
}

func TestNewerConnectionReplacesTheOlder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	first, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "first hello")
	second, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "second hello")

	if got := first.closeCode(); got != wire.CloseReplaced {
		t.Errorf("close code of the older connection = %d, want %d", got, wire.CloseReplaced)
	}
	noRecv(t, e.reports.disconnected, "RunnerDisconnected for the replaced connection")
	e.waitReady()
	if got := e.hub.Connected(); len(got) != 1 {
		t.Errorf("Connected = %+v", got)
	}
	// The newer connection works.
	second.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat})
	_ = second.ws.Close(1000, "bye")
	if got := recv(t, e.reports.disconnected, "RunnerDisconnected"); got != e.runnerID {
		t.Errorf("disconnected = %v", got)
	}
}

func TestHeartbeatTimeout(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	// A heartbeat now and then keeps the connection.
	for range 3 {
		e.clock.Advance(30 * time.Second)
		c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat})
		recv(t, e.handled, "the heartbeat to be handled")
	}
	noRecv(t, e.reports.disconnected, "RunnerDisconnected while heartbeats arrive")

	e.clock.Advance(46 * time.Second)
	if got := recv(t, e.reports.disconnected, "RunnerDisconnected after the timeout"); got != e.runnerID {
		t.Errorf("disconnected = %v", got)
	}
	if len(e.hub.Connected()) != 0 {
		t.Error("the runner is still listed as connected")
	}
}

func TestRunWithOutput(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "starting")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	e.waitReady()
	err := e.hub.StartRun(t.Context(), e.runnerID, engine.RunStart{ //nolint:gosec // A made-up token of a test.
		RunID: s.RunID, SessionID: s.SessionID, TaskID: s.TaskID, TaskNumber: s.Number, Branch: "feat/in-the-frame", BranchPushed: true, StepKey: "implement",
		RepositoryURL: "https://github.com/o/r", DefaultBranch: "main", AgentType: "claude", Model: "m",
		Brief: "do it", TimeoutSeconds: 60, Cols: 200, Rows: 50, ReadToken: "wkt_for_the_frame",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	start := expect[*wire.Start](c)
	if start.ReadToken != "wkt_for_the_frame" {
		t.Errorf("read token of the frame = %q", start.ReadToken)
	}
	if strings.Contains(e.logs.String(), "wkt_for_the_frame") {
		t.Error("the read token is in the log")
	}
	if start.Branch != "feat/in-the-frame" || !start.BranchPushed {
		t.Errorf("branch of the start = %q, pushed %v", start.Branch, start.BranchPushed)
	}
	if start.RunID != s.RunID || start.Brief != "do it" {
		t.Errorf("start = %+v", start)
	}

	c.sendJSON(wire.Started{Type: wire.TypeStarted, RunID: s.RunID})
	if got := recv(t, e.reports.started, "RunStarted"); got != s.RunID {
		t.Errorf("started = %v", got)
	}

	// Five chunks within one second: one event.
	var off int64
	for _, chunk := range []string{"aaaa", "bbbb", "cccc", "dddd", "eeee"} {
		c.sendOutput(s.RunID, off, []byte(chunk))
		off += 4
	}
	exit := 0
	result := `{"outcome":"done"}`
	pushed, movedTipPushed := false, true
	pushedCommit := strings.Repeat("a1", 20)
	c.sendJSON(wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, ExitCode: &exit, OutputSize: off, Result: &result, Pushed: &pushed, MovedTipPushed: &movedTipPushed, PushedCommit: &pushedCommit})

	call := recv(t, e.reports.finished, "RunFinished")
	if call.Info.Pushed == nil || *call.Info.Pushed {
		t.Errorf("pushed of the finished run = %v", call.Info.Pushed)
	}
	if call.Info.MovedTipPushed == nil || !*call.Info.MovedTipPushed {
		t.Errorf("moved_tip_pushed of the finished run = %v", call.Info.MovedTipPushed)
	}
	if call.Info.PushedCommit == nil || *call.Info.PushedCommit != pushedCommit {
		t.Errorf("pushed_commit of the finished run = %v", call.Info.PushedCommit)
	}
	if call.RunID != s.RunID || call.Info.OutputSize != 20 || call.Info.ExitCode == nil || *call.Info.ExitCode != 0 ||
		call.Info.Result == nil || *call.Info.Result != result {
		t.Errorf("RunFinished = %+v", call)
	}
	ack := expect[*wire.FinishedAck](c)
	if ack.RunID != s.RunID {
		t.Errorf("ack = %+v", ack)
	}

	data := e.recording(s.RunID)
	if string(data) != "aaaabbbbccccddddeeee" {
		t.Errorf("recording = %q", data)
	}
	var size int64
	if err := e.pool.QueryRow(t.Context(), `SELECT recording_size FROM runs WHERE id = $1`, s.RunID).Scan(&size); err != nil || size != 20 {
		t.Errorf("recording_size = %d, %v", size, err)
	}
	// One event for the first chunk and one for the flush at the end.
	if n := e.bus.count(events.KindRun, s.RunID); n < 1 || n > 2 {
		t.Errorf("run events = %d, want 1 or 2 within one second", n)
	}
	var rows int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM run_recordings WHERE run_id = $1 AND expires_at > $2`, s.RunID, e.clock.Now()).Scan(&rows); err != nil || rows != 1 {
		t.Errorf("recording rows = %d, %v", rows, err)
	}
}

func TestRunEventsAtMostOncePerSecond(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	var off int64
	for i := range 6 {
		c.sendOutput(s.RunID, off, []byte("xx"))
		off += 2
		if i == 2 {
			e.waitSize(s.RunID, 6)
			e.clock.Advance(1100 * time.Millisecond)
		}
	}
	e.waitSize(s.RunID, 12)
	// The events: the first chunk, and the first chunk after a second.
	deadline := time.Now().Add(wait)
	for e.bus.count(events.KindRun, s.RunID) < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := e.bus.count(events.KindRun, s.RunID); n != 2 {
		t.Errorf("run events = %d, want 2", n)
	}
}

func TestOutputOfAnotherRunnerIsDropped(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	other, _ := e.addRunner("other", true)
	foreign := e.seedRun(other, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	c.sendOutput(foreign.RunID, 0, []byte("not yours"))
	c.sendOutput(uuid.New(), 0, []byte("unknown"))
	exit := 0
	c.sendJSON(wire.Finished{Type: wire.TypeFinished, RunID: foreign.RunID, ExitCode: &exit})
	c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat})
	noRecv(t, e.reports.finished, "RunFinished for a run of another runner")
	if got := e.recording(foreign.RunID); len(got) != 0 {
		t.Errorf("recording of a foreign run = %q", got)
	}
}

func TestReconnectInTheMiddleOfOutput(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	c.sendOutput(s.RunID, 0, []byte("0123456789"))
	e.waitSize(s.RunID, 10)
	_ = c.ws.CloseNow()
	recv(t, e.reports.disconnected, "disconnect")

	c2, welcome := e.connect(wire.Hello{Version: "1", Runs: []wire.RunReport{{RunID: s.RunID, State: wire.RunRunning}}})
	recv(t, e.reports.hellos, "second hello")
	if len(welcome.Runs) != 1 || welcome.Runs[0].ReceivedOffset != 10 {
		t.Fatalf("welcome = %+v", welcome.Runs)
	}
	// The runner resends from the offset of the welcome, with an overlap and a duplicate.
	c2.sendOutput(s.RunID, 6, []byte("6789ABC")) // 4 bytes known, 3 new.
	c2.sendOutput(s.RunID, 0, []byte("0123456789"))
	c2.sendOutput(s.RunID, 13, []byte("DEF"))
	exit := 0
	c2.sendJSON(wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, ExitCode: &exit, OutputSize: 16})
	recv(t, e.reports.finished, "RunFinished")
	expect[*wire.FinishedAck](c2)
	if got := string(e.recording(s.RunID)); got != "0123456789ABCDEF" {
		t.Errorf("recording = %q", got)
	}
}

func TestGapIsAnsweredWith4004(t *testing.T) {
	t.Parallel()
	t.Run("a gap in the output", func(t *testing.T) {
		e := newEnv(t)
		s := e.seedRun(e.runnerID, "running")
		c, _ := e.connect(wire.Hello{Version: "1"})
		recv(t, e.reports.hellos, "hello")
		c.sendOutput(s.RunID, 0, []byte("abc"))
		c.sendOutput(s.RunID, 10, []byte("xyz"))
		if got := c.closeCode(); got != wire.CloseResendOutput {
			t.Errorf("close code = %d, want %d", got, wire.CloseResendOutput)
		}
	})
	t.Run("finished with missing bytes", func(t *testing.T) {
		e := newEnv(t)
		s := e.seedRun(e.runnerID, "running")
		c, _ := e.connect(wire.Hello{Version: "1"})
		recv(t, e.reports.hellos, "hello")
		c.sendOutput(s.RunID, 0, []byte("abc"))
		exit := 0
		c.sendJSON(wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, ExitCode: &exit, OutputSize: 100})
		if got := c.closeCode(); got != wire.CloseResendOutput {
			t.Errorf("close code = %d, want %d", got, wire.CloseResendOutput)
		}
		noRecv(t, e.reports.finished, "RunFinished with missing output")
	})
}

func TestFinishedIsRepeatedUntilAcknowledged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	e.reports.setFinishErr(errTest)
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	exit := 1
	msg := "boom"
	finished := wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, ExitCode: &exit, Error: &msg, SignedOut: true}
	c.sendJSON(finished)
	recv(t, e.reports.finished, "the first RunFinished")
	// The engine failed: no acknowledgment, the connection ends.
	for {
		f, err := c.next()
		if err != nil {
			break
		}
		if _, ok := f.(*wire.FinishedAck); ok {
			t.Fatal("acknowledged a finished frame the engine did not take")
		}
	}

	e.reports.setFinishErr(nil)
	c2, _ := e.connect(wire.Hello{Version: "1", Runs: []wire.RunReport{{RunID: s.RunID, State: wire.RunFinished}}})
	recv(t, e.reports.hellos, "second hello")
	c2.sendJSON(finished)
	if !recv(t, e.reports.finished, "the second RunFinished").Info.SignedOut {
		t.Error("replay lost the sign-out")
	}
	expect[*wire.FinishedAck](c2)
	// A repeat after the acknowledgment is acknowledged again.
	c2.sendJSON(finished)
	expect[*wire.FinishedAck](c2)
}

func TestFinishedOfAnUnknownRunIsAcknowledged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	id := uuid.New()
	exit := 0
	c.sendJSON(wire.Finished{Type: wire.TypeFinished, RunID: id, ExitCode: &exit})
	if ack := expect[*wire.FinishedAck](c); ack.RunID != id {
		t.Errorf("ack = %+v", ack)
	}
	noRecv(t, e.reports.finished, "RunFinished for an unknown run")
}

// The runner keeps a finished frame of its run and sends it after every
// reconnect: the content of the frame is never a reason to close, it is
// cleaned and handed to the engine, and the frame is acknowledged.
func TestFinishedWithOddContentIsCleanedAndAcknowledged(t *testing.T) {
	t.Parallel()
	bigExit := 1 << 20
	nul := "text\x00with a NUL"
	bad := "{\"outcome\":\"done\"}\x00"
	long := strings.Repeat("e", 9000)
	huge := strings.Repeat("r", wire.MaxResultSize+1)
	tests := []struct {
		name  string
		frame func(run uuid.UUID) wire.Finished
		check func(t *testing.T, got finishedCall)
	}{
		{"a NUL in the result", func(run uuid.UUID) wire.Finished {
			return wire.Finished{Type: wire.TypeFinished, RunID: run, Result: &bad}
		}, func(t *testing.T, got finishedCall) {
			if got.Info.Result != nil || got.Info.Error == nil || *got.Info.Error != "the result is not valid text" {
				t.Errorf("result = %v, error = %v", got.Info.Result, got.Info.Error)
			}
		}},
		{"a result that is too large", func(run uuid.UUID) wire.Finished {
			return wire.Finished{Type: wire.TypeFinished, RunID: run, Result: &huge}
		}, func(t *testing.T, got finishedCall) {
			if got.Info.Result != nil || got.Info.Error == nil || !strings.Contains(*got.Info.Error, "too large") {
				t.Errorf("result = %v, error = %v", got.Info.Result, got.Info.Error)
			}
		}},
		{"a NUL in the error", func(run uuid.UUID) wire.Finished {
			return wire.Finished{Type: wire.TypeFinished, RunID: run, Error: &nul}
		}, func(t *testing.T, got finishedCall) {
			if got.Info.Error == nil || *got.Info.Error != "textwith a NUL" {
				t.Errorf("error = %v", got.Info.Error)
			}
		}},
		{"an error that is too long", func(run uuid.UUID) wire.Finished {
			return wire.Finished{Type: wire.TypeFinished, RunID: run, Error: &long}
		}, func(t *testing.T, got finishedCall) {
			if got.Info.Error == nil || len(*got.Info.Error) != 8000 {
				t.Errorf("error length = %d", len(*got.Info.Error))
			}
		}},
		{"a negative size", func(run uuid.UUID) wire.Finished {
			return wire.Finished{Type: wire.TypeFinished, RunID: run, OutputSize: -1}
		}, func(t *testing.T, got finishedCall) {
			if got.Info.OutputSize != 0 {
				t.Errorf("output size = %d", got.Info.OutputSize)
			}
		}},
		{"an exit code out of range", func(run uuid.UUID) wire.Finished {
			return wire.Finished{Type: wire.TypeFinished, RunID: run, ExitCode: &bigExit}
		}, func(t *testing.T, got finishedCall) {
			if got.Info.ExitCode != nil {
				t.Errorf("exit code = %d", *got.Info.ExitCode)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			s := e.seedRun(e.runnerID, "running")
			c, _ := e.connect(wire.Hello{Version: "1"})
			recv(t, e.reports.hellos, "hello")
			c.sendJSON(tt.frame(s.RunID))
			tt.check(t, recv(t, e.reports.finished, "RunFinished"))
			if ack := expect[*wire.FinishedAck](c); ack.RunID != s.RunID {
				t.Errorf("ack = %+v", ack)
			}
			// The connection stays.
			c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat})
			noRecv(t, e.reports.disconnected, "a disconnect")
		})
	}

	t.Run("a frame without a run is dropped", func(t *testing.T) {
		e := newEnv(t)
		c, _ := e.connect(wire.Hello{Version: "1"})
		recv(t, e.reports.hellos, "hello")
		c.sendJSON(wire.Finished{Type: wire.TypeFinished})
		c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat})
		noRecv(t, e.reports.finished, "RunFinished")
		noRecv(t, e.reports.disconnected, "a disconnect")
	})

	t.Run("a frame that does not decode closes", func(t *testing.T) {
		e := newEnv(t)
		c, _ := e.connect(wire.Hello{Version: "1"})
		recv(t, e.reports.hellos, "hello")
		c.sendJSON(map[string]any{"type": wire.TypeFinished, "run_id": 5})
		if got := c.closeCode(); got != 1002 {
			t.Errorf("close code = %d, want 1002", got)
		}
	})
}

func TestChecks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	check := e.queryID(`INSERT INTO checks (task_id, runner_id, step_key, action, timeout_seconds) VALUES ($1, $2, 'ci', 'wait_for_ci', 60) RETURNING id`, s.TaskID, e.runnerID)
	pending := engine.CheckStart{CheckID: check, TaskID: s.TaskID, Action: "wait_for_ci", RepositoryURL: "https://github.com/o/r", PullRequestURL: "https://github.com/o/r/pull/1", TimeoutSeconds: 60}

	if err := e.hub.StartCheck(t.Context(), e.runnerID, pending); !errors.Is(err, engine.ErrRunnerGone) {
		t.Errorf("StartCheck without a connection = %v, want ErrRunnerGone", err)
	}

	e.reports.setReconcile(engine.Reconcile{ResendChecks: []engine.CheckStart{pending}, StopRuns: []uuid.UUID{s.RunID}})
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	// The engine asked to send the check again and to stop the run.
	var gotCheck *wire.Check
	var gotStop *wire.Stop
	for range 2 {
		switch f := must(c.next()).(type) {
		case *wire.Check:
			gotCheck = f
		case *wire.Stop:
			gotStop = f
		}
	}
	if gotCheck == nil || gotCheck.CheckID != check || gotCheck.Action != gen.WaitForCi || gotStop == nil || gotStop.RunID != s.RunID {
		t.Errorf("frames after the hello: %+v %+v", gotCheck, gotStop)
	}

	if err := e.hub.StartCheck(t.Context(), e.runnerID, pending); err != nil {
		t.Fatalf("StartCheck: %v", err)
	}
	expect[*wire.Check](c)
	if err := e.hub.CancelCheck(t.Context(), e.runnerID, check); err != nil {
		t.Fatalf("CancelCheck: %v", err)
	}
	if got := expect[*wire.CheckCancel](c); got.CheckID != check {
		t.Errorf("cancel = %+v", got)
	}
	if err := e.hub.StopRun(t.Context(), e.runnerID, s.RunID); err != nil {
		t.Fatalf("StopRun: %v", err)
	}
	expect[*wire.Stop](c)

	// The names of repeated checks are bounded. Only the runner of the check may send them.
	long := append([]string{"a\x00b", "", strings.Repeat("n", 300)}, slices.Repeat([]string{"c"}, 150)...)
	c.sendJSON(wire.CheckRepeat{Type: wire.TypeCheckRepeat, CheckID: check, Checks: long})
	if got := recv(t, e.reports.checksRepeating, "CheckRepeating"); got.check != check || len(got.names) != 100 || got.names[0] != "ab" || len(got.names[1]) != 200 {
		t.Errorf("CheckRepeating = %d names, %.40q", len(got.names), got.names)
	}
	c.sendJSON(wire.CheckRepeat{Type: wire.TypeCheckRepeat, CheckID: check, Checks: []string{}})
	if got := recv(t, e.reports.checksRepeating, "CheckRepeating"); len(got.names) != 0 {
		t.Errorf("CheckRepeating = %q, want none", got.names)
	}
	other, _ := e.addRunner("other", true)
	theirs := e.queryID(`INSERT INTO checks (task_id, runner_id, step_key, action, timeout_seconds) VALUES ($1, $2, 'ci', 'wait_for_ci', 60) RETURNING id`, e.seedRun(other, "succeeded").TaskID, other)
	c.sendJSON(wire.CheckRepeat{Type: wire.TypeCheckRepeat, CheckID: theirs, Checks: []string{"build"}})
	c.sendJSON(wire.CheckRepeat{Type: wire.TypeCheckRepeat, CheckID: uuid.New(), Checks: []string{"build"}})
	noRecv(t, e.reports.checksRepeating, "CheckRepeating for a check of another runner")

	c.sendJSON(wire.CheckFinished{Type: wire.TypeCheckFinished, CheckID: check, Outcome: wire.OutcomeOK, Detail: "green"})
	if got := recv(t, e.reports.checksFinished, "CheckFinished"); got.CheckID != check || got.Outcome != "ok" || got.Detail != "green" {
		t.Errorf("CheckFinished = %+v", got)
	}
	// A foreign check is dropped. An unknown outcome counts as an error of the
	// check, a long detail is kept up to 20000 characters, a NUL byte is removed.
	c.sendJSON(wire.CheckFinished{Type: wire.TypeCheckFinished, CheckID: uuid.New(), Outcome: wire.OutcomeOK})
	noRecv(t, e.reports.checksFinished, "CheckFinished for an unknown check")
	c.sendJSON(wire.CheckFinished{Type: wire.TypeCheckFinished, CheckID: check, Outcome: "great", Detail: "a\x00b"})
	if got := recv(t, e.reports.checksFinished, "CheckFinished"); got.Outcome != wire.OutcomeError || !strings.HasSuffix(got.Detail, "ab") {
		t.Errorf("CheckFinished = %+v", got)
	}
	c.sendJSON(wire.CheckFinished{Type: wire.TypeCheckFinished, CheckID: check, Outcome: wire.OutcomeFailed, Detail: strings.Repeat("d", 20000)})
	if got := recv(t, e.reports.checksFinished, "CheckFinished"); len(got.Detail) != 20000 {
		t.Errorf("detail length = %d, want 20000", len(got.Detail))
	}
	c.sendJSON(wire.CheckFinished{Type: wire.TypeCheckFinished, CheckID: check, Outcome: wire.OutcomeFailed, Detail: strings.Repeat("d", 20500)})
	if got := recv(t, e.reports.checksFinished, "CheckFinished"); len(got.Detail) != 20000 {
		t.Errorf("cut detail length = %d, want 20000", len(got.Detail))
	}
	// The mark of a conflict reaches the engine for failed only. The frames
	// above carry none.
	for _, outcome := range []string{wire.OutcomeFailed, wire.OutcomeOK, wire.OutcomeTimeout, wire.OutcomeError, "great"} {
		c.sendJSON(wire.CheckFinished{Type: wire.TypeCheckFinished, CheckID: check, Outcome: outcome, Conflict: true})
		if got := recv(t, e.reports.checksFinished, "CheckFinished"); got.Conflict != (outcome == wire.OutcomeFailed) {
			t.Errorf("conflict of %s = %v", outcome, got.Conflict)
		}
	}
	c.sendJSON(wire.CheckFinished{Type: wire.TypeCheckFinished, CheckID: check, Outcome: wire.OutcomeFailed})
	if got := recv(t, e.reports.checksFinished, "CheckFinished"); got.Conflict {
		t.Error("a frame without the mark gives a conflict")
	}
	// Changed lines pass on. Counts that cannot be stored, and counts of a check
	// that did not end ok, are dropped, and the check still finishes.
	for _, tt := range []struct {
		name, outcome string
		sent          *wire.ChangedLines
		want          *engine.ChangedLines
	}{
		{"counts", wire.OutcomeOK, &wire.ChangedLines{Added: 3, Removed: 0}, &engine.ChangedLines{Added: 3}},
		{"largest", wire.OutcomeOK, &wire.ChangedLines{Added: math.MaxInt32, Removed: 1}, &engine.ChangedLines{Added: math.MaxInt32, Removed: 1}},
		{"negative", wire.OutcomeOK, &wire.ChangedLines{Added: -1, Removed: 1}, nil},
		{"too large", wire.OutcomeOK, &wire.ChangedLines{Added: 1, Removed: math.MaxInt32 + 1}, nil},
		{"not ok", wire.OutcomeFailed, &wire.ChangedLines{Added: 1, Removed: 1}, nil},
		{"none", wire.OutcomeOK, nil, nil},
	} {
		c.sendJSON(wire.CheckFinished{Type: wire.TypeCheckFinished, CheckID: check, Outcome: tt.outcome, ChangedLines: tt.sent})
		got := recv(t, e.reports.checksFinished, "CheckFinished")
		if diff := cmp.Diff(tt.want, got.Lines); diff != "" || got.Outcome != tt.outcome {
			t.Errorf("%s: outcome %s, lines (-want +got):\n%s", tt.name, got.Outcome, diff)
		}
	}
	_ = c.ws.CloseNow()
	// Stop and cancel without a connection are not errors.
	recv(t, e.reports.disconnected, "disconnect")
	if err := e.hub.StopRun(t.Context(), e.runnerID, s.RunID); !errors.Is(err, engine.ErrRunnerGone) {
		t.Errorf("StopRun without a connection = %v, want ErrRunnerGone", err)
	}
	if err := e.hub.CancelCheck(t.Context(), e.runnerID, check); err != nil {
		t.Errorf("CancelCheck without a connection = %v", err)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestCleanupIsRepeatedUntilConfirmed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	task := uuid.New()
	// Asked while the runner is away: nothing to send, the hub remembers it.
	if err := e.hub.Cleanup(t.Context(), e.runnerID, task, 7, "feat/renamed"); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	if got := expect[*wire.Cleanup](c); got.TaskID != task || got.TaskNumber != 7 || got.Branch != "feat/renamed" {
		t.Errorf("cleanup = %+v", got)
	}
	// The connection breaks before the runner confirmed.
	_ = c.ws.CloseNow()
	recv(t, e.reports.disconnected, "disconnect")
	c2, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "second hello")
	expect[*wire.Cleanup](c2)

	c2.sendJSON(wire.CleanupFinished{Type: wire.TypeCleanupFinished, TaskID: task})
	if got := recv(t, e.reports.cleanupFinished, "CleanupFinished"); got.TaskID != task || got.RunnerID != e.runnerID {
		t.Errorf("CleanupFinished = %+v", got)
	}
	_ = c2.ws.CloseNow()
	recv(t, e.reports.disconnected, "disconnect")
	c3, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "third hello")
	// Nothing is sent now: a frame would arrive before the heartbeat answer.
	c3.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat})
	if f, err := c3.nextWithin(200 * time.Millisecond); err == nil {
		t.Errorf("unexpected frame after the confirmation: %T", f)
	}

	// The engine can ask for a clean-up in the answer to the hello, too.
	e.reports.setReconcile(engine.Reconcile{CleanupTasks: []engine.CleanupTask{{TaskID: task, TaskNumber: 9, Branch: "fix/nine"}}})
	c4, _ := e.connect(wire.Hello{Version: "1", Workspaces: []uuid.UUID{task}})
	recv(t, e.reports.hellos, "fourth hello")
	if got := expect[*wire.Cleanup](c4); got.TaskNumber != 9 || got.Branch != "fix/nine" {
		t.Errorf("cleanup = %+v", got)
	}
}

func TestASkippedCleanupIsNotSentAgain(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	back, gone := uuid.New(), uuid.New()
	for i, task := range []uuid.UUID{back, gone} {
		if err := e.hub.Cleanup(t.Context(), e.runnerID, task, int64(i+1), "feat/x"); err != nil {
			t.Fatalf("Cleanup: %v", err)
		}
	}
	e.reports.setReconcile(engine.Reconcile{SkipCleanups: []uuid.UUID{back}})
	for range 2 {
		c, _ := e.connect(wire.Hello{Version: "1"})
		h := recv(t, e.reports.hellos, "hello")
		if len(h.PendingCleanups) != 2 || !slices.Contains(h.PendingCleanups, back) || !slices.Contains(h.PendingCleanups, gone) {
			t.Errorf("pending clean-ups = %v, want %s and %s", h.PendingCleanups, back, gone)
		}
		if got := expect[*wire.Cleanup](c); got.TaskID != gone {
			t.Errorf("cleanup of %s, want %s", got.TaskID, gone)
		}
		// A further frame would arrive before the heartbeat answer.
		c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat})
		if f, err := c.nextWithin(200 * time.Millisecond); err == nil {
			t.Errorf("unexpected frame: %+v", f)
		}
		_ = c.ws.CloseNow()
		recv(t, e.reports.disconnected, "disconnect")
	}

	// The hub kept the skipped entry: it goes out once the engine allows it.
	e.reports.setReconcile(engine.Reconcile{})
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "third hello")
	got := []uuid.UUID{expect[*wire.Cleanup](c).TaskID, expect[*wire.Cleanup](c).TaskID}
	if !slices.Contains(got, back) || !slices.Contains(got, gone) {
		t.Errorf("cleanups = %v, want %s and %s", got, back, gone)
	}
}

func TestACheckedCleanupGoesOnlyToARunnerThatCanCheck(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	task := uuid.New()
	if err := e.hub.CleanupIfPushed(t.Context(), e.runnerID, task, 7, "feat/x"); err != nil {
		t.Fatalf("CleanupIfPushed: %v", err)
	}
	// A runner of an earlier release would remove the workspace whatever it holds.
	old, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	old.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat})
	if f, err := old.nextWithin(200 * time.Millisecond); err == nil {
		t.Errorf("unexpected frame: %+v", f)
	}
	_ = old.ws.CloseNow()
	recv(t, e.reports.disconnected, "disconnect")

	c, _ := e.connect(wire.Hello{Version: "2", Features: []string{wire.FeatureCheckedCleanup}})
	recv(t, e.reports.hellos, "second hello")
	if got := expect[*wire.Cleanup](c); got.TaskID != task || !got.KeepUnpushed {
		t.Errorf("cleanup = %+v", got)
	}
}

func (c *client) nextWithin(d time.Duration) (any, error) {
	ctx, cancel := context.WithTimeout(c.ctx, d)
	defer cancel()
	_, data, err := c.ws.Read(ctx)
	if err != nil {
		return nil, err
	}
	return wire.Parse(data)
}

func TestUnknownFramesAreIgnored(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	c.sendJSON(map[string]any{"type": "from_the_future", "x": 1})
	c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat})
	noRecv(t, e.reports.disconnected, "a disconnect after an unknown frame")
	e.waitReady()
	if len(e.hub.Connected()) != 1 {
		t.Error("the runner was dropped")
	}
}

func TestShutdownClosesTheConnection(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	close(e.shutdown)
	if got := c.closeCode(); got != 1001 {
		t.Errorf("close code = %d, want 1001", got)
	}
	recv(t, e.reports.disconnected, "RunnerDisconnected")
}

// A list the server cannot read counts as not reported: dropping an entry could turn it into
// "every repository". The connection stays.
func TestTheRepositoryListOfAHello(t *testing.T) {
	t.Parallel()
	listed := []string{wire.FeatureRepositories}
	for name, tt := range map[string]struct {
		features []string
		list     []string
		reports  bool
	}{
		"a list":           {listed, []string{"example", "example/shop"}, true},
		"an empty list":    {listed, nil, true},
		"no feature":       {nil, []string{"example/shop"}, false},
		"an invalid entry": {listed, []string{"example/shop", "not an entry"}, false},
		"only invalid":     {listed, []string{""}, false},
		"too many entries": {listed, slices.Repeat([]string{"example"}, wire.MaxAllowedRepositories+1), false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.connect(wire.Hello{Version: "1", Features: tt.features, AllowedRepositories: tt.list})
			e.waitReady()
			got := e.hub.Connected()
			var want []string
			if tt.reports {
				want = tt.list
			}
			if len(got) != 1 || got[0].ReportsRepositories != tt.reports || !slices.Equal(got[0].Repositories, want) {
				t.Errorf("Connected = %+v, want reports %v and %v", got, tt.reports, want)
			}
		})
	}
}

func TestTheChangeIdentityReachesTheEngine(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	identity := "v1:" + strings.Repeat("c", 64)
	c.sendJSON(wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, ChangeIdentity: &identity})
	got := recv(t, e.reports.finished, "RunFinished")
	if got.Info.ChangeIdentity == nil || *got.Info.ChangeIdentity != identity {
		t.Errorf("change identity = %v, want %s", got.Info.ChangeIdentity, identity)
	}
}

func TestPublicationIsOptional(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		e := newEnv(t)
		hello := wire.Hello{Version: "1"}
		if enabled {
			hello.Features = []string{wire.FeaturePublication}
		}
		c, _ := e.connect(hello)
		recv(t, e.reports.hellos, "hello")
		e.waitReady()
		if e.hub.CanPublish(e.runnerID) != enabled {
			t.Fatal("unexpected publication capability")
		}
		start := engine.RunStart{RunID: uuid.New(), Lease: 4, SessionID: uuid.New(), TaskID: uuid.New(), TaskNumber: 7, Branch: "feat/example", StepKey: "open_pr", AgentType: wire.Publication, RepositoryURL: "https://github.com/example/shop", DefaultBranch: "main", Brief: "{}", TimeoutSeconds: 60, Cols: 200, Rows: 50}
		err := e.hub.StartRun(t.Context(), e.runnerID, start)
		if !enabled {
			if err == nil {
				t.Fatal("sent a runner-only start to a previous runner")
			}
			start.AgentType, start.Model = "claude", "m"
			if err := e.hub.StartRun(t.Context(), e.runnerID, start); err != nil {
				t.Fatal(err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
		frame := expect[*wire.Start](c)
		if string(frame.AgentType) != start.AgentType || frame.Lease != 4 || frame.Push {
			t.Fatalf("unexpected start %+v", frame)
		}
		if err := e.hub.StopRun(t.Context(), e.runnerID, frame.RunID); err != nil {
			t.Fatal(err)
		}
		if stop := expect[*wire.Stop](c); stop.RunID != frame.RunID {
			t.Fatal("canceled the wrong run")
		}

	}
}
