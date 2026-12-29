// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

func TestMain(m *testing.M) {
	testutil.ClearEnvironment()
	os.Exit(dbtest.Run(m))
}

const (
	webOrigin     = "https://app.example.com"
	apiHost       = "api.example.com"
	sessionCookie = "ok-session"
	wait          = 10 * time.Second
)

// fakeClock is the time of the hub in a test.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	next   int
	timers map[int]*fakeTimer
}

type fakeTimer struct {
	at time.Time
	d  time.Duration
	fn func()
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC), timers: map[int]*fakeTimer{}}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) AfterFunc(d time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.next++
	id := c.next
	c.timers[id] = &fakeTimer{at: c.now.Add(d), d: d, fn: f}
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		_, ok := c.timers[id]
		delete(c.timers, id)
		return ok
	}
}

// Advance moves the time and runs the timers that are due.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []func()
	for id, t := range c.timers {
		if !t.at.After(c.now) {
			due = append(due, t.fn)
			delete(c.timers, id)
		}
	}
	c.mu.Unlock()
	for _, f := range due {
		f()
	}
}

// waitTimer waits until a timer of the duration d is pending.
func (c *fakeClock) waitTimer(t *testing.T, d time.Duration) {
	t.Helper()
	pending := func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, timer := range c.timers {
			if timer.d == d {
				return true
			}
		}
		return false
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if pending() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no timer of %s was armed", d)
}

// finishedCall is a call of Reports.RunFinished.
type finishedCall struct {
	RunID uuid.UUID
	Info  engine.RunFinished
}

// refusedCall is a call of Reports.RunRefused.
type refusedCall struct {
	RunnerID, RunID uuid.UUID
	Reason          string
	Host            *engine.HostFailure
	Repository      bool
}

type checkCall struct {
	CheckID         uuid.UUID
	Lease           int64
	Outcome, Detail string
	Conflict        bool
	Lines           *engine.ChangedLines
}

// startedCall is a call of Reports.RunStarted.
type startedCall struct {
	RunID uuid.UUID
	Lease int64
}

// confirmCall is a call of Reports.Confirm.
type confirmCall struct {
	Intent           engine.PushIntent
	RunnerID, TaskID uuid.UUID
	Lease            int64
	Effect           string
}

type cleanupCall struct{ RunnerID, TaskID uuid.UUID }

// fakeReports is the engine side in a test.
type fakeReports struct {
	wakes     atomic.Int64
	mu        sync.Mutex
	finishErr error
	reconcile engine.Reconcile

	// disconnectGate, when set, blocks RunnerDisconnected until it is closed.
	disconnectGate chan struct{}
	// finishGate, when set, blocks RunFinished until it is closed.
	finishGate chan struct{}
	// connectGate, when set, blocks RunnerConnected until it is closed.
	connectGate chan struct{}
	// connectWaitsForContext makes RunnerConnected wait until its context ends.
	connectWaitsForContext bool
	// finishWaitsForContext makes RunFinished wait until its context ends.
	finishWaitsForContext bool
	order                 []string

	hellos       chan engine.Hello
	disconnected chan uuid.UUID
	started      chan uuid.UUID
	refused      chan refusedCall
	ready        chan uuid.UUID
	caught       chan caughtCall
	startedLease chan startedCall
	confirms     chan confirmCall
	// confirmAnswer is what Confirm says. The zero value says no.
	confirmAnswer bool
	// refuseIgnored makes RunRefused answer that the frame changed nothing.
	refuseIgnored   bool
	finished        chan finishedCall
	checksFinished  chan checkCall
	checksRepeating chan repeatCall
	cleanupFinished chan cleanupCall
}

func newFakeReports() *fakeReports {
	return &fakeReports{
		hellos: make(chan engine.Hello, 64), disconnected: make(chan uuid.UUID, 64), started: make(chan uuid.UUID, 64), startedLease: make(chan startedCall, 64), confirms: make(chan confirmCall, 64), refused: make(chan refusedCall, 64), ready: make(chan uuid.UUID, 64), caught: make(chan caughtCall, 64),
		finished: make(chan finishedCall, 64), checksFinished: make(chan checkCall, 64), checksRepeating: make(chan repeatCall, 64), cleanupFinished: make(chan cleanupCall, 64),
	}
}

func (f *fakeReports) setFinishErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finishErr = err
}

func (f *fakeReports) setReconcile(r engine.Reconcile) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reconcile = r
}

func (f *fakeReports) RunnerConnected(ctx context.Context, _ uuid.UUID, h engine.Hello) (engine.Reconcile, error) {
	f.mu.Lock()
	f.order = append(f.order, "connected "+h.Version)
	r := f.reconcile
	waits, gate := f.connectWaitsForContext, f.connectGate
	f.mu.Unlock()
	f.hellos <- h
	if gate != nil {
		<-gate
	}
	if waits {
		<-ctx.Done()
		return engine.Reconcile{}, ctx.Err()
	}
	return r, nil
}

func (f *fakeReports) Wake() { f.wakes.Add(1) }

func (f *fakeReports) RunnerDisconnected(_ context.Context, id uuid.UUID) {
	f.mu.Lock()
	f.order = append(f.order, "disconnected")
	gate := f.disconnectGate
	f.mu.Unlock()
	f.disconnected <- id
	if gate != nil {
		<-gate
	}
}

func (f *fakeReports) orderNow() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.order...)
}

func (f *fakeReports) RunStarted(_ context.Context, id uuid.UUID, lease int64) error {
	f.started <- id
	select {
	case f.startedLease <- startedCall{id, lease}:
	default:
	}
	return nil
}

func (f *fakeReports) Confirm(_ context.Context, runnerID, taskID uuid.UUID, lease int64, effect string, intent engine.PushIntent) (bool, string, error) {
	select {
	case f.confirms <- confirmCall{intent, runnerID, taskID, lease, effect}:
	default:
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.confirmAnswer {
		return true, "", nil
	}
	return false, "the lease of the task changed", nil
}

func (f *fakeReports) setConfirmAnswer(ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.confirmAnswer = ok
}

func (f *fakeReports) RunnerReady(_ context.Context, runnerID uuid.UUID) error {
	f.ready <- runnerID
	return nil
}

func (f *fakeReports) RunRefused(_ context.Context, runnerID, runID uuid.UUID, refusal engine.Refusal) (bool, error) {
	f.refused <- refusedCall{runnerID, runID, refusal.Reason, refusal.Host, refusal.Repository}
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.refuseIgnored, nil
}

func (f *fakeReports) SecretCaught(_ context.Context, runnerID, runID uuid.UUID, c engine.SecretCatch) error {
	f.caught <- caughtCall{runnerID, runID, c}
	return nil
}

// caughtCall is one call of SecretCaught.
type caughtCall struct {
	RunnerID, RunID uuid.UUID
	Catch           engine.SecretCatch
}

func (f *fakeReports) RunFinished(ctx context.Context, id uuid.UUID, r engine.RunFinished) error {
	f.finished <- finishedCall{id, r}
	f.mu.Lock()
	gate := f.finishGate
	waits := f.finishWaitsForContext
	f.mu.Unlock()
	if gate != nil {
		<-gate
	}
	if waits {
		<-ctx.Done()
		return ctx.Err()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.finishErr
}

func (f *fakeReports) CheckFinished(_ context.Context, id uuid.UUID, lease int64, outcome, detail string, conflict bool, lines *engine.ChangedLines) error {
	f.checksFinished <- checkCall{id, lease, outcome, detail, conflict, lines}
	return nil
}

type repeatCall struct {
	check uuid.UUID
	names []string
}

func (f *fakeReports) CheckRepeating(_ context.Context, id uuid.UUID, names []string) error {
	f.checksRepeating <- repeatCall{id, names}
	return nil
}

func (f *fakeReports) CleanupFinished(_ context.Context, runnerID, taskID uuid.UUID, _ bool) error {
	f.cleanupFinished <- cleanupCall{runnerID, taskID}
	return nil
}

// recordBus keeps the events.
type recordBus struct {
	mu     sync.Mutex
	events []events.Event
}

func (b *recordBus) Publish(e events.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = append(b.events, e)
}

func (b *recordBus) Subscribe(ctx context.Context) <-chan events.Event {
	return events.Discard{}.Subscribe(ctx)
}

func (b *recordBus) count(kind events.Kind, id uuid.UUID) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, e := range b.events {
		if e.Kind == kind && e.ID == id {
			n++
		}
	}
	return n
}

type fakeStopper struct {
	mu    sync.Mutex
	calls []uuid.UUID
	err   error
}

func (s *fakeStopper) StopRunByUser(_ context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, id)
	return s.err
}

// sessionAuth accepts one cookie.
type sessionAuth struct{}

func (sessionAuth) CheckSession(context.Context, string) error {
	return nil
}

func (sessionAuth) Authenticate(_ context.Context, tok string) (auth.User, uuid.UUID, error) {
	if tok != sessionCookie {
		return auth.User{}, uuid.Nil, auth.ErrUnauthenticated
	}
	return auth.User{Login: "tester"}, uuid.Nil, nil
}

func (sessionAuth) SessionCookieName() string { return "__Host-session" }

// env is a server with the hub, the handlers and a real PostgreSQL.
type env struct {
	t       *testing.T
	pool    *pgxpool.Pool
	hub     *runnerhub.Hub
	store   *runnerhub.Store
	reports *fakeReports
	bus     *recordBus
	clock   *fakeClock
	stopper *fakeStopper
	srv     *httptest.Server
	logs    *syncBuffer
	// failedAuth is the limiter of the failed token checks.
	runnerID uuid.UUID
	token    string
	// shutdown ends the connections when it is closed.
	shutdown chan struct{}
	// handled gets a value after the hub handled a frame of a runner.
	handled chan uuid.UUID
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newEnv(t *testing.T) *env { return newEnvWith(t, 0, nil) }

// newEnvWith builds an env. A limit above zero is the number of bytes the
// store keeps per run, instead of 50 MiB.
func newEnvWith(t *testing.T, limit int64, mutate func(*runnerhub.Options)) *env {
	t.Helper()
	pool, err := db.Connect(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	var store *runnerhub.Store
	if limit > 0 {
		store, err = runnerhub.OpenStoreLimit(t.TempDir(), limit)
	} else {
		store, err = runnerhub.OpenStore(t.TempDir())
	}
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	e := &env{
		t: t, pool: pool, store: store, reports: newFakeReports(), bus: &recordBus{},
		clock: newFakeClock(), stopper: &fakeStopper{}, logs: &syncBuffer{}, shutdown: make(chan struct{}),
	}
	logger := slog.New(slog.NewJSONHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.handled = make(chan uuid.UUID, 256)
	opts := runnerhub.Options{
		Pool: pool, Reports: e.reports, Store: store, Bus: e.bus, Logger: logger, Clock: e.clock, Shutdown: e.shutdown,
		FrameHandled: func(id uuid.UUID) {
			select {
			case e.handled <- id:
			default:
			}
		},
	}
	if mutate != nil {
		mutate(&opts)
	}
	e.hub, err = runnerhub.New(opts)
	if err != nil {
		t.Fatalf("runnerhub.New: %v", err)
	}
	handlers := runnerhub.NewHandlers(runnerhub.HandlerOptions{
		Pool: pool, Store: store, Stopper: e.stopper, AllowedOrigins: []string{webOrigin}, Shutdown: e.shutdown,
	})
	svc := engine.NewService(engine.Options{Pool: pool, Bus: e.bus, Logger: logger})
	api, err := httpserver.NewAPI(pool, nil, logger, svc, httpserver.WithRunHandlers(handlers), httpserver.WithRunnerHub(e.hub))
	if err != nil {
		t.Fatalf("NewAPI: %v", err)
	}
	h, err := httpserver.New(httpserver.Options{
		Logger: logger, Metrics: httpserver.NewMetrics(), Database: pool,
		AllowedOrigins: []string{webOrigin}, AllowedHosts: []string{"127.0.0.1", apiHost},
		API: api, Sessions: sessionAuth{}, RunnerAuth: e.hub, RunReadAuth: e.hub,
		Routes: []httpserver.Route{
			{Pattern: "GET /v1/runner/connect", Handler: e.hub.ServeConnect()},
			{Pattern: "GET /v1/runs/{run_id}/terminal", Handler: handlers.ServeTerminal()},
		},
	})
	if err != nil {
		t.Fatalf("httpserver.New: %v", err)
	}
	e.srv = httptest.NewServer(h)
	t.Cleanup(e.srv.Close)
	e.runnerID, e.token = e.addRunner("r1", true)
	return e
}

// append writes bytes to the store as the hub does.
func (e *env) append(run uuid.UUID, offset int64, data []byte) {
	e.t.Helper()
	if _, err := e.store.Append(run, 0, offset, data); err != nil {
		e.t.Fatalf("Append: %v", err)
	}
}

// recording reads the stored bytes of a run from the start.
func (e *env) recording(run uuid.UUID) []byte {
	e.t.Helper()
	rd, _, err := e.store.Reader(run, 0)
	if err != nil {
		e.t.Fatalf("Reader: %v", err)
	}
	defer func() { _ = rd.Close() }()
	data, err := io.ReadAll(rd)
	if err != nil {
		e.t.Fatalf("read: %v", err)
	}
	return data
}

// waitSize waits until the store counted n bytes of a run.
func (e *env) waitSize(run uuid.UUID, n int64) {
	e.t.Helper()
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if got, err := e.store.Received(run, 0); err == nil && got >= n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatalf("the store did not reach %d bytes", n)
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), sql, args...); err != nil {
		e.t.Fatalf("exec %q: %v", sql, err)
	}
}

func (e *env) queryID(sql string, args ...any) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(e.t.Context(), sql, args...).Scan(&id); err != nil {
		e.t.Fatalf("query %q: %v", sql, err)
	}
	return id
}

func (e *env) addRunner(name string, enabled bool) (uuid.UUID, string) {
	e.t.Helper()
	tok, hash, err := token.Generate()
	if err != nil {
		e.t.Fatalf("token: %v", err)
	}
	id := e.queryID(`INSERT INTO runners (name, enabled, token_hash) VALUES ($1, $2, $3) RETURNING id`, name, enabled, hash)
	return id, tok
}

// seeded is a task with a session and a run on a runner.
type seeded struct {
	TaskID, SessionID, RunID uuid.UUID
	Number                   int64
}

func (e *env) seedRun(runner uuid.UUID, state string) seeded {
	e.t.Helper()
	var s seeded
	wf := e.queryID(`INSERT INTO workflows (name) VALUES ('w') RETURNING id`)
	revision := e.queryID(`INSERT INTO workflow_revisions (workflow_id, number, document) VALUES ($1, 1, '{"shape":1,"steps":[{}]}') RETURNING id`, wf)
	e.exec(`UPDATE workflows SET revision_id = $2 WHERE id = $1`, wf, revision)
	project := e.queryID(`INSERT INTO projects (name, repository_url, workflow_id) VALUES ('p', 'https://github.com/o/r', $1) RETURNING id`, wf)
	s.TaskID = e.queryID(`INSERT INTO tasks (project_id, title, state, created_by) VALUES ($1, 'A task', 'new', 'agent') RETURNING id`, project)
	if err := e.pool.QueryRow(e.t.Context(), `SELECT number FROM tasks WHERE id = $1`, s.TaskID).Scan(&s.Number); err != nil {
		e.t.Fatalf("number: %v", err)
	}
	s.SessionID = e.queryID(`INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model)
		VALUES ($1, 'implement', 'Implement', $2, 'p', 'claude', 'm') RETURNING id`, s.TaskID, runner)
	endedAt := "NULL"
	if state != "starting" && state != "running" {
		endedAt = "now()"
	}
	s.RunID = e.queryID(`INSERT INTO runs (session_id, attempt, state, ended_at) VALUES ($1, 1, $2, `+endedAt+`) RETURNING id`, s.SessionID, state)
	return s
}

// client is a scripted runner on the websocket.
type client struct {
	t   *testing.T
	ws  *websocket.Conn
	ctx context.Context
}

func (e *env) wsURL(path string) string { return "ws" + e.srv.URL[len("http"):] + path }

// dial opens the connection with a token. A failed upgrade returns the HTTP status.
func (e *env) dial(tok string) (*client, int, error) {
	e.t.Helper()
	header := http.Header{}
	if tok != "" {
		header.Set("Authorization", "Bearer "+tok)
	}
	ws, resp, err := websocket.Dial(e.t.Context(), e.wsURL("/v1/runner/connect"), &websocket.DialOptions{HTTPHeader: header})
	status := 0
	if resp != nil {
		status = resp.StatusCode
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
	}
	if err != nil {
		return nil, status, err
	}
	ws.SetReadLimit(wire.MaxTextFrame)
	e.t.Cleanup(func() { _ = ws.CloseNow() })
	return &client{t: e.t, ws: ws, ctx: e.t.Context()}, status, nil
}

// connect dials with the token of the runner of the env and sends a hello.
func (e *env) connect(hello wire.Hello) (*client, wire.Welcome) {
	e.t.Helper()
	c, _, err := e.dial(e.token)
	if err != nil {
		e.t.Fatalf("dial: %v", err)
	}
	if hello.Type == "" {
		hello.Type = wire.TypeHello
	}
	if hello.Protocol == 0 {
		hello.Protocol = wire.Protocol
	}
	c.sendJSON(hello)
	w := expect[*wire.Welcome](c)
	return c, *w
}

// waitReady waits until the runner of the env counts as connected. That is after
// the engine took its hello, so a little after the test sees the hello.
func (e *env) waitReady() {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !slices.ContainsFunc(e.hub.Connected(), func(r engine.ConnectedRunner) bool { return r.ID == e.runnerID }) {
		if time.Now().After(deadline) {
			e.t.Fatal("the runner never counted as connected")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (c *client) sendJSON(v any) {
	c.t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		c.t.Fatalf("marshal: %v", err)
	}
	if err := c.ws.Write(c.ctx, websocket.MessageText, data); err != nil {
		c.t.Fatalf("write: %v", err)
	}
}

func (c *client) sendOutput(run uuid.UUID, offset int64, data []byte) {
	c.t.Helper()
	frame, err := wire.EncodeOutput(run, offset, data)
	if err != nil {
		c.t.Fatalf("encode: %v", err)
	}
	if err := c.ws.Write(c.ctx, websocket.MessageBinary, frame); err != nil {
		c.t.Fatalf("write: %v", err)
	}
}

// next reads the next frame of the server.
func (c *client) next() (any, error) {
	ctx, cancel := context.WithTimeout(c.ctx, wait)
	defer cancel()
	_, data, err := c.ws.Read(ctx)
	if err != nil {
		return nil, err
	}
	return wire.Parse(data)
}

func expect[T any](c *client) T {
	c.t.Helper()
	f, err := c.next()
	if err != nil {
		c.t.Fatalf("read a frame: %v", err)
	}
	v, ok := f.(T)
	if !ok {
		var zero T
		c.t.Fatalf("got frame %T, want %T", f, zero)
	}
	return v
}

// closeCode reads until the connection ends and returns its close code.
func (c *client) closeCode() int {
	c.t.Helper()
	code, _ := c.closeFrame()
	return code
}

// closeFrame reads until the server closes and returns the code and the reason.
func (c *client) closeFrame() (int, string) {
	c.t.Helper()
	for {
		ctx, cancel := context.WithTimeout(c.ctx, wait)
		_, _, err := c.ws.Read(ctx)
		cancel()
		if err != nil {
			var closed websocket.CloseError
			if !errors.As(err, &closed) {
				c.t.Fatalf("the connection ended without a close code: %v", err)
			}
			return int(closed.Code), closed.Reason
		}
	}
}

func recv[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(wait):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

// noRecv proves that nothing arrives for a short while.
func noRecv[T any](t *testing.T, ch <-chan T, what string) {
	t.Helper()
	select {
	case <-ch:
		t.Fatalf("unexpected %s", what)
	case <-time.After(150 * time.Millisecond):
	}
}

var errTest = errors.New("simulated failure")
