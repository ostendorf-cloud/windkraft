// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// get sends a request as the web app with a session.
// reply is an answer that is read and closed already.
type reply struct {
	StatusCode int
	Header     http.Header
}

func (e *env) get(path string, withSession bool) (*reply, []byte) {
	e.t.Helper()
	req, err := http.NewRequestWithContext(e.t.Context(), http.MethodGet, e.srv.URL+path, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	if withSession {
		req.AddCookie(&http.Cookie{Name: "__Host-session", Value: sessionCookie}) //nolint:gosec // A test cookie.
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return &reply{StatusCode: resp.StatusCode, Header: resp.Header}, data
}

func TestRecordingDownload(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	e.append(s.RunID, 0, []byte("0123456789"))

	resp, data := e.get("/v1/runs/"+s.RunID.String()+"/recording", true)
	if resp.StatusCode != http.StatusOK || string(data) != "0123456789" || resp.Header.Get("X-Recording-Size") != "10" ||
		resp.Header.Get("Content-Type") != "application/octet-stream" {
		t.Errorf("download = %d %q %v", resp.StatusCode, data, resp.Header)
	}
	resp, data = e.get("/v1/runs/"+s.RunID.String()+"/recording?offset=4", true)
	if string(data) != "456789" || resp.Header.Get("X-Recording-Size") != "10" {
		t.Errorf("from offset 4 = %q %v", data, resp.Header)
	}
	resp, data = e.get("/v1/runs/"+s.RunID.String()+"/recording?offset=99", true)
	if resp.StatusCode != http.StatusOK || len(data) != 0 || resp.Header.Get("X-Recording-Size") != "10" {
		t.Errorf("beyond the end = %d %q %v", resp.StatusCode, data, resp.Header)
	}
	if resp, _ := e.get("/v1/runs/"+s.RunID.String()+"/recording?offset=-1", true); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("negative offset = %d, want 400", resp.StatusCode)
	}
	if resp, _ := e.get("/v1/runs/"+uuid.NewString()+"/recording", true); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown run = %d, want 404", resp.StatusCode)
	}
	if resp, _ := e.get("/v1/runs/"+s.RunID.String()+"/recording", false); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a session = %d, want 401", resp.StatusCode)
	}
}

func TestLargeRecordingDownload(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "succeeded")
	chunk := make([]byte, 64<<10)
	for i := range chunk {
		chunk[i] = byte(i)
	}
	var off int64
	for range 48 { // About 3 MiB.
		e.append(s.RunID, off, chunk)
		off += int64(len(chunk))
	}
	resp, data := e.get("/v1/runs/"+s.RunID.String()+"/recording", true)
	if resp.StatusCode != http.StatusOK || int64(len(data)) != off || resp.Header.Get("X-Recording-Size") != strconv.FormatInt(off, 10) {
		t.Errorf("large download = %d, %d bytes of %d", resp.StatusCode, len(data), off)
	}
}

func TestRetentionDeletesOldRecordings(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	c.sendOutput(s.RunID, 0, []byte("old output"))
	exit := 0
	c.sendJSON(wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, ExitCode: &exit, OutputSize: 10})
	expect[*wire.FinishedAck](c)

	if err := e.hub.ExpireRecordings(t.Context()); err != nil {
		t.Fatalf("ExpireRecordings: %v", err)
	}
	if got := e.recording(s.RunID); string(got) != "old output" {
		t.Fatalf("a recording of today was deleted: %q", got)
	}

	// A run that is still alive keeps its recording, whatever its age.
	e.clock.Advance(30*24*time.Hour + time.Minute)
	if err := e.hub.ExpireRecordings(t.Context()); err != nil {
		t.Fatalf("ExpireRecordings: %v", err)
	}
	if got := e.recording(s.RunID); string(got) != "old output" {
		t.Fatalf("the recording of a live run was deleted: %q", got)
	}

	e.exec(`UPDATE runs SET state = 'succeeded', ended_at = now() WHERE id = $1`, s.RunID)
	if err := e.hub.ExpireRecordings(t.Context()); err != nil {
		t.Fatalf("ExpireRecordings: %v", err)
	}
	if got := e.recording(s.RunID); len(got) != 0 {
		t.Errorf("the old recording is still there: %q", got)
	}
	var rows int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM run_recordings`).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("recording rows = %d, %v", rows, err)
	}
	// The run keeps its size, the bytes are gone: the download says not found.
	if resp, _ := e.get("/v1/runs/"+s.RunID.String()+"/recording", true); resp.StatusCode != http.StatusNotFound {
		t.Errorf("download of a deleted recording = %d, want 404", resp.StatusCode)
	}
}

func TestTerminalWebsocket(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	e.append(s.RunID, 0, []byte("0123456789"))
	url := e.wsURL("/v1/runs/" + s.RunID.String() + "/terminal")
	cookie := http.Header{"Cookie": {"__Host-session=" + sessionCookie}, "Origin": {webOrigin}}

	t.Run("no session", func(t *testing.T) {
		if got := dialStatus(t, url, http.Header{"Origin": {webOrigin}}); got != http.StatusUnauthorized {
			t.Errorf("without a session: status %d", got)
		}
	})
	t.Run("foreign origin", func(t *testing.T) {
		got := dialStatus(t, url, http.Header{"Cookie": {"__Host-session=" + sessionCookie}, "Origin": {"https://evil.example"}})
		if got != http.StatusForbidden {
			t.Errorf("foreign origin: status %d", got)
		}
	})
	t.Run("no origin", func(t *testing.T) {
		if got := dialStatus(t, url, http.Header{"Cookie": {"__Host-session=" + sessionCookie}}); got != http.StatusForbidden {
			t.Errorf("no origin: status %d", got)
		}
	})
	t.Run("unknown run", func(t *testing.T) {
		if got := dialStatus(t, e.wsURL("/v1/runs/"+uuid.NewString()+"/terminal"), cookie); got != http.StatusNotFound {
			t.Errorf("unknown run: status %d", got)
		}
	})

	t.Run("recording, live output and the end", func(t *testing.T) {
		ws := dialOK(t, url+"?offset=4", cookie)
		t.Cleanup(func() { _ = ws.CloseNow() })
		readFrame := func() (websocket.MessageType, string) {
			ctx, cancel := context.WithTimeout(t.Context(), wait)
			defer cancel()
			typ, data, err := ws.Read(ctx)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			return typ, string(data)
		}
		if typ, data := readFrame(); typ != websocket.MessageBinary || data != "456789" {
			t.Fatalf("first frame = %v %q, want the recording from the offset", typ, data)
		}
		// The client may write: the server ignores it.
		_ = ws.Write(t.Context(), websocket.MessageText, []byte("ls\n"))

		e.append(s.RunID, 10, []byte("live"))
		if typ, data := readFrame(); typ != websocket.MessageBinary || data != "live" {
			t.Fatalf("live frame = %v %q", typ, data)
		}

		// The run ends: the hub marks it and the server sends the end frame.
		e.exec(`UPDATE runs SET state = 'succeeded', ended_at = now() WHERE id = $1`, s.RunID)
		e.store.End(s.RunID)
		if typ, data := readFrame(); typ != websocket.MessageText || data != `{"type":"end"}` {
			t.Fatalf("end frame = %v %q", typ, data)
		}
		ctx, cancel := context.WithTimeout(t.Context(), wait)
		defer cancel()
		if _, _, err := ws.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
			t.Errorf("after the end frame: %v", err)
		}
	})

	t.Run("a finished run sends everything and ends", func(t *testing.T) {
		done := e.seedRun(e.runnerID, "failed")
		e.append(done.RunID, 0, []byte("all of it"))
		ws := dialOK(t, e.wsURL("/v1/runs/"+done.RunID.String()+"/terminal"), cookie)
		t.Cleanup(func() { _ = ws.CloseNow() })
		var got string
		for {
			ctx, cancel := context.WithTimeout(t.Context(), wait)
			typ, data, err := ws.Read(ctx)
			cancel()
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if typ == websocket.MessageText {
				if string(data) != `{"type":"end"}` {
					t.Fatalf("text frame = %q", data)
				}
				break
			}
			got += string(data)
		}
		if got != "all of it" {
			t.Errorf("recording = %q", got)
		}
	})
}

func TestSessionsAndRuns(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	other, _ := e.addRunner("other", true)
	a := e.seedRun(e.runnerID, "running")
	b := e.seedRun(e.runnerID, "succeeded")
	c := e.seedRun(other, "failed")
	e.exec(`UPDATE runs SET failure = 'timeout' WHERE id = $1`, c.RunID)
	// A second run of the first session.
	e.exec(`INSERT INTO runs (session_id, attempt, state, ended_at) VALUES ($1, 2, 'failed', now())`, b.SessionID)
	e.exec(`UPDATE sessions SET updated_at = now() + interval '1 hour' WHERE id = $1`, a.SessionID)

	list := func(query string) gen.SessionList {
		t.Helper()
		resp, data := e.get("/v1/sessions"+query, true)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /sessions%s = %d: %s", query, resp.StatusCode, data)
		}
		var out gen.SessionList
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	ids := func(l gen.SessionList) []uuid.UUID {
		out := make([]uuid.UUID, 0, len(l.Items))
		for _, s := range l.Items {
			out = append(out, s.Id)
		}
		return out
	}

	all := list("")
	if got := ids(all); len(got) != 3 || got[0] != a.SessionID {
		t.Errorf("order = %v, want the most recently active first", got)
	}
	if got := list("?running=true"); len(got.Items) != 1 || got.Items[0].Id != a.SessionID {
		t.Errorf("running = %v", ids(got))
	}
	if got := list("?task_id=" + b.TaskID.String()); len(got.Items) != 1 || got.Items[0].Id != b.SessionID {
		t.Errorf("task filter = %v", ids(got))
	} else if len(got.Items[0].Runs) != 2 || got.Items[0].Runs[0].Attempt != 1 || got.Items[0].Runs[1].Attempt != 2 ||
		got.Items[0].TaskTitle == nil || *got.Items[0].TaskTitle != "A task" || got.Items[0].TaskNumber == nil || *got.Items[0].TaskNumber != int(b.Number) || got.Items[0].StepKey != "implement" {
		t.Errorf("session = %+v", got.Items[0])
	}
	if got := list("?runner_id=" + other.String()); len(got.Items) != 1 || got.Items[0].Id != c.SessionID ||
		got.Items[0].Runs[0].Failure == nil || *got.Items[0].Runs[0].Failure != gen.RunFailure("timeout") {
		t.Errorf("runner filter = %+v", got.Items)
	}

	// Pages of one, newest first, no session twice.
	var seen []uuid.UUID
	query := "?limit=1"
	for range 4 {
		p := list(query)
		seen = append(seen, ids(p)...)
		if p.NextCursor == nil {
			break
		}
		query = "?limit=1&cursor=" + *p.NextCursor
	}
	if len(seen) != 3 || seen[0] != a.SessionID || seen[0] == seen[1] || seen[1] == seen[2] {
		t.Errorf("paged sessions = %v", seen)
	}
	if resp, _ := e.get("/v1/sessions?cursor=bogus", true); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bad cursor = %d, want 400", resp.StatusCode)
	}

	resp, data := e.get("/v1/sessions/"+b.SessionID.String(), true)
	var one gen.Session
	if err := json.Unmarshal(data, &one); err != nil || resp.StatusCode != http.StatusOK || one.Id != b.SessionID || len(one.Runs) != 2 {
		t.Errorf("GET session = %d %s", resp.StatusCode, data)
	}
	if resp, _ := e.get("/v1/sessions/"+uuid.NewString(), true); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown session = %d, want 404", resp.StatusCode)
	}
	if resp, _ := e.get("/v1/sessions", false); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a session = %d, want 401", resp.StatusCode)
	}
}

func TestStopRun(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	post := func(id uuid.UUID) int {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, e.srv.URL+"/v1/runs/"+id.String()+"/stop", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", webOrigin)
		req.AddCookie(&http.Cookie{Name: "__Host-session", Value: sessionCookie}) //nolint:gosec // A test cookie.
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if got := post(s.RunID); got != http.StatusOK {
		t.Fatalf("stop = %d", got)
	}
	if len(e.stopper.calls) != 1 || e.stopper.calls[0] != s.RunID {
		t.Errorf("StopRunByUser calls = %v", e.stopper.calls)
	}
	if got := post(uuid.New()); got != http.StatusNotFound {
		t.Errorf("unknown run = %d, want 404", got)
	}
}

func TestTerminalEndsAtShutdown(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	ws := dialOK(t, e.wsURL("/v1/runs/"+s.RunID.String()+"/terminal"),
		http.Header{"Cookie": {"__Host-session=" + sessionCookie}, "Origin": {webOrigin}})
	close(e.shutdown)
	ctx, cancel := context.WithTimeout(t.Context(), wait)
	defer cancel()
	if _, _, err := ws.Read(ctx); websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Errorf("after the shutdown: %v", err)
	}
}

// dialStatus tries to open a websocket and returns the status of a refused upgrade, 0 when it opened.
func dialStatus(t *testing.T, url string, header http.Header) int {
	t.Helper()
	ws, resp, err := websocket.Dial(t.Context(), url, &websocket.DialOptions{HTTPHeader: header})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err == nil {
		_ = ws.CloseNow()
		return 0
	}
	if resp == nil {
		t.Fatalf("dial: %v", err)
	}
	return resp.StatusCode
}

// dialOK opens a websocket that must open and closes it when the test ends.
func dialOK(t *testing.T, url string, header http.Header) *websocket.Conn {
	t.Helper()
	ws, resp, err := websocket.Dial(t.Context(), url, &websocket.DialOptions{HTTPHeader: header})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = ws.CloseNow() })
	return ws
}
