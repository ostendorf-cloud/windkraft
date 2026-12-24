// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
)

// checkInterval is how often an open connection checks its sign-in in these
// tests. severalChecks is how many of them a test waits for.
const (
	checkInterval = 20 * time.Millisecond
	severalChecks = 5
)

// lookupDB counts the lookups of a session or a token and fails them on demand.
type lookupDB struct {
	auth.DB
	mu    sync.Mutex
	count int
	fail  bool
}

func (d *lookupDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	d.mu.Lock()
	d.count++
	fail := d.fail
	d.mu.Unlock()
	if fail {
		return brokenRow{}
	}
	return d.DB.QueryRow(ctx, sql, args...)
}

func (d *lookupDB) setFail(fail bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.fail = fail
}

func (d *lookupDB) lookups() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.count
}

// wait returns after n more lookups. An open connection that asks for no other
// reason has then checked its sign-in n times.
func (d *lookupDB) wait(t *testing.T, n int) {
	t.Helper()
	want := d.lookups() + n
	deadline := time.After(waitLimit)
	tick := time.NewTicker(checkInterval / 4)
	defer tick.Stop()
	for d.lookups() < want {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("the sign-in was not checked %d times", n)
		}
	}
}

type brokenRow struct{}

func (brokenRow) Scan(...any) error { return errors.New("the database is gone") }

// openEnv is a signed-in person on a server with live updates and terminals.
type openEnv struct {
	*signInEnv
	db     *lookupDB
	store  *runnerhub.Store
	cookie *http.Cookie
}

func newOpenEnv(t *testing.T, pool *pgxpool.Pool) *openEnv {
	t.Helper()
	store, err := runnerhub.OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	handlers := runnerhub.NewHandlers(runnerhub.HandlerOptions{
		Pool: pool, Store: store, AllowedOrigins: []string{webOrigin}, SignInCheckInterval: checkInterval,
	})
	db := &lookupDB{}
	e := newSignInEnv(t, pool, envOptions{
		database: func(inner auth.DB) auth.DB {
			db.DB = inner
			return db
		},
		router: func(o *httpserver.Options) {
			o.Events, o.EventsKeepAlive = events.NewMemory(), checkInterval
			o.Routes = []httpserver.Route{{Pattern: "GET /v1/runs/{run_id}/terminal", Handler: handlers.ServeTerminal()}}
		},
	})
	b := e.newBrowser()
	e.signIn(b, "")
	cookie := b.sessionCookie()
	if cookie == nil {
		t.Fatal("the sign-in set no session cookie")
	}
	return &openEnv{signInEnv: e, db: db, store: store, cookie: cookie}
}

// signIn is one way to open a connection, and how it ends.
type signIn struct {
	header http.Header
	end    func()
}

func (e *openEnv) session() signIn {
	return signIn{
		header: http.Header{"Cookie": {e.cookie.Name + "=" + e.cookie.Value}, "Origin": {webOrigin}},
		end: func() {
			e.t.Helper()
			if r := e.call(e.cookie, "", http.MethodPost, "/v1/auth/logout", nil); r.StatusCode != http.StatusNoContent {
				e.t.Fatalf("logout = %d: %s", r.StatusCode, r.Body)
			}
		},
	}
}

func (e *openEnv) apiToken() signIn {
	e.t.Helper()
	created := decodeReply[gen.ApiTokenCreated](e.t, e.createToken(e.cookie, "open", 30), http.StatusCreated)
	return signIn{
		header: http.Header{"Authorization": {"Bearer " + created.Token}, "Origin": {webOrigin}},
		end: func() {
			e.t.Helper()
			path := "/v1/me/tokens/" + created.ApiToken.Id.String()
			if r := e.call(e.cookie, "", http.MethodDelete, path, nil); r.StatusCode != http.StatusNoContent {
				e.t.Fatalf("revoke = %d: %s", r.StatusCode, r.Body)
			}
		},
	}
}

// signIns are the two sign-ins that open these connections, and their ends.
var signIns = []struct {
	name string
	of   func(*openEnv) signIn
}{
	{"sign-out", (*openEnv).session},
	{"revoke", (*openEnv).apiToken},
}

// liveUpdates opens the event stream and returns its lines.
func (e *openEnv) liveUpdates(s signIn) <-chan string {
	e.t.Helper()
	req, err := http.NewRequestWithContext(e.t.Context(), http.MethodGet, e.srv.URL+"/v1/events", nil)
	if err != nil {
		e.t.Fatalf("build request: %v", err)
	}
	req.Header = s.header.Clone()
	resp, err := (&http.Client{Transport: e.srv.Client().Transport}).Do(req)
	if err != nil {
		e.t.Fatalf("connect: %v", err)
	}
	e.t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		e.t.Fatalf("status = %d", resp.StatusCode)
	}
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			select {
			case lines <- sc.Text():
			case <-e.t.Context().Done():
				return
			}
		}
	}()
	return lines
}

// stillOpen reads the lines of several checks of a stream that did not end.
func stillOpen(t *testing.T, lines <-chan string) {
	t.Helper()
	// A keep-alive is two lines.
	for range 2 * severalChecks {
		if _, ok := nextLine(t, lines); !ok {
			t.Fatal("the stream ended")
		}
	}
}

// liveRun inserts a running run.
func (e *openEnv) liveRun() uuid.UUID {
	e.t.Helper()
	id := func(sql string, args ...any) uuid.UUID {
		e.t.Helper()
		var id uuid.UUID
		if err := e.pool.QueryRow(e.t.Context(), sql, args...).Scan(&id); err != nil {
			e.t.Fatalf("query %q: %v", sql, err)
		}
		return id
	}
	// The names are unique, so that every case can have a run of its own.
	name := uuid.NewString()
	runner := id(`INSERT INTO runners (name, enabled, token_hash) VALUES ($1, true, sha256(convert_to($1, 'UTF8'))) RETURNING id`, name)
	workflow := id(`INSERT INTO workflows (name) VALUES ($1) RETURNING id`, name)
	revision := id(`INSERT INTO workflow_revisions (workflow_id, number, document) VALUES ($1, 1, '{"shape":1,"steps":[{}]}') RETURNING id`, workflow)
	id(`UPDATE workflows SET revision_id = $2 WHERE id = $1 RETURNING id`, workflow, revision)
	project := id(`INSERT INTO projects (name, repository_url, workflow_id) VALUES ($1, 'https://github.com/o/' || $1, $2) RETURNING id`, name, workflow)
	task := id(`INSERT INTO tasks (project_id, title, state, created_by) VALUES ($1, 'A task', 'new', 'agent') RETURNING id`, project)
	session := id(`INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model)
		VALUES ($1, 'implement', 'Implement', $2, 'p', 'claude', 'm') RETURNING id`, task, runner)
	return id(`INSERT INTO runs (session_id, attempt, state) VALUES ($1, 1, 'running') RETURNING id`, session)
}

func (e *openEnv) append(run uuid.UUID, offset int, data []byte) {
	e.t.Helper()
	if _, err := e.store.Append(run, 0, int64(offset), data); err != nil {
		e.t.Fatalf("Append: %v", err)
	}
}

func (e *openEnv) terminal(run uuid.UUID, s signIn) *websocket.Conn {
	e.t.Helper()
	url := "ws" + strings.TrimPrefix(e.srv.URL, "http") + "/v1/runs/" + run.String() + "/terminal"
	ws, resp, err := websocket.Dial(e.t.Context(), url, &websocket.DialOptions{
		HTTPHeader: s.header, HTTPClient: &http.Client{Transport: e.srv.Client().Transport},
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		e.t.Fatalf("dial: %v", err)
	}
	e.t.Cleanup(func() { _ = ws.CloseNow() })
	ws.SetReadLimit(1 << 20)
	return ws
}

func readFrame(t *testing.T, ws *websocket.Conn) (websocket.MessageType, []byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	return ws.Read(ctx)
}

func readOutput(t *testing.T, ws *websocket.Conn, want string) {
	t.Helper()
	kind, data, err := readFrame(t, ws)
	if err != nil || kind != websocket.MessageBinary || string(data) != want {
		t.Fatalf("frame = %v %q %v, want the output %q", kind, data, err, want)
	}
}

// readToClose reads until the connection closes and returns how many bytes of
// output arrived. The close must be the one for a sign-in that ended, with no
// frame that says the run ended.
func readToClose(t *testing.T, ws *websocket.Conn) int {
	t.Helper()
	total := 0
	for {
		kind, data, err := readFrame(t, ws)
		if err != nil {
			var closed websocket.CloseError
			if !errors.As(err, &closed) || closed.Code != websocket.StatusPolicyViolation || closed.Reason != "the sign-in ended" {
				t.Fatalf("after %d bytes: %v, want close 1008", total, err)
			}
			return total
		}
		if kind != websocket.MessageBinary {
			t.Fatalf("text frame %q", data)
		}
		total += len(data)
	}
}

// Live updates and terminals end with the sign-in that opened them.
func TestOpenConnections(t *testing.T) {
	t.Parallel()
	pool := openPool(t)

	// The subtests share one database and run one after the other.
	for _, tc := range signIns {
		t.Run("live updates end by "+tc.name, func(t *testing.T) {
			e := newOpenEnv(t, pool)
			s := tc.of(e)
			lines := e.liveUpdates(s)
			stillOpen(t, lines)

			s.end()
			untilClosed(t, lines)
		})

		t.Run("an idle terminal ends by "+tc.name, func(t *testing.T) {
			e := newOpenEnv(t, pool)
			s := tc.of(e)
			run := e.liveRun()
			e.append(run, 0, []byte("one"))
			ws := e.terminal(run, s)
			readOutput(t, ws, "one")
			e.db.wait(t, severalChecks)
			e.append(run, 3, []byte("two"))
			readOutput(t, ws, "two")

			s.end()
			if n := readToClose(t, ws); n != 0 {
				t.Errorf("%d bytes of output after the end", n)
			}
		})

		t.Run("a terminal inside a long recording ends by "+tc.name, func(t *testing.T) {
			e := newOpenEnv(t, pool)
			s := tc.of(e)
			run := e.liveRun()
			// Far more than the buffers of a connection hold, so the server
			// still sends it when the sign-in ends.
			const size = 48 << 20
			e.append(run, 0, bytes.Repeat([]byte("x"), size))
			ws := e.terminal(run, s)
			_, first, err := readFrame(t, ws)
			if err != nil {
				t.Fatalf("read: %v", err)
			}

			s.end()
			// The server is blocked in a write and checks nothing until the
			// client reads on. Only the time of the next check has to come.
			<-time.After(severalChecks * checkInterval)
			if n := len(first) + readToClose(t, ws); n >= size {
				t.Errorf("the whole recording of %d bytes was sent after the sign-in ended", n)
			}
		})
	}

	t.Run("the check is no use of the session", func(t *testing.T) {
		e := newOpenEnv(t, pool)
		lines := e.liveUpdates(e.session())
		e.clock.Advance(6 * 24 * time.Hour)
		stillOpen(t, lines)

		e.clock.Advance(2 * 24 * time.Hour)
		untilClosed(t, lines)
	})

	t.Run("the check is no use of the token", func(t *testing.T) {
		e := newOpenEnv(t, pool)
		lines := e.liveUpdates(e.apiToken())
		lastUsed := func() time.Time {
			t.Helper()
			list := decodeReply[gen.ApiTokenList](t, e.call(e.cookie, "", http.MethodGet, "/v1/me/tokens", nil), http.StatusOK)
			if len(list.Items) != 1 || list.Items[0].LastUsedAt == nil {
				t.Fatalf("tokens = %+v", list.Items)
			}
			return *list.Items[0].LastUsedAt
		}
		before := lastUsed()
		e.clock.Advance(time.Hour)
		stillOpen(t, lines)
		e.db.wait(t, severalChecks)

		if after := lastUsed(); !after.Equal(before) {
			t.Errorf("last_used_at moved from %v to %v", before, after)
		}
	})

	t.Run("a failed check keeps the connection", func(t *testing.T) {
		e := newOpenEnv(t, pool)
		s := e.session()
		lines := e.liveUpdates(s)

		e.db.setFail(true)
		// A check after a failed one shows that the stream is still open.
		e.db.wait(t, severalChecks)
		stillOpen(t, lines)
		if logs := e.logs.String(); !strings.Contains(logs, `"level":"WARN"`) || !strings.Contains(logs, "the database is gone") {
			t.Errorf("no warning about the failed check: %s", logs)
		}
		e.db.setFail(false)

		s.end()
		untilClosed(t, lines)
	})
}
