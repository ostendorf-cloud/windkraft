// SPDX-License-Identifier: Elastic-2.0

package runner_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func TestMain(m *testing.M) {
	runner.RunGitHook()
	testutil.Main(m)
}

const (
	testToken = "test-token-value"
	ghLogin   = "value-of-the-gh-login-of-the-test"
)

// fakeAdapter starts the fake agent program. The brief picks its mode.
type fakeAdapter struct {
	bin string
	// fresh makes it an agent that cannot resume a session.
	fresh bool
}

func (fakeAdapter) Type() gen.AgentType    { return gen.Claude }
func (a fakeAdapter) Program() string      { return a.bin }
func (fakeAdapter) Probe() error           { return nil }
func (a fakeAdapter) Resumable() bool      { return !a.fresh }
func (a fakeAdapter) PluginBinary() string { return a.bin }
func (fakeAdapter) EnvVars() []string      { return agent.Claude{}.EnvVars() }
func (a fakeAdapter) Command(spec agent.Spec) (agent.Command, error) {
	args := []string{"--model", spec.Model, "--session", spec.SessionID, fmt.Sprintf("--resume=%v", spec.Resume)}
	for _, dir := range spec.AddDirs {
		args = append(args, "--add-dir", dir)
	}
	return agent.Command{Path: a.bin, Args: args}, nil
}

func (fakeAdapter) Limits(context.Context) []agent.Limit { return nil }
func (fakeAdapter) Startup(screen []byte) agent.Startup  { return agent.Claude{}.Startup(screen) }

func (fakeAdapter) DetectUsageLimit(tail []byte, now time.Time) agent.UsageLimit {
	return agent.DetectUsageLimit(tail, now)
}

// conn is one connection of a runner to the fake server.
type conn struct {
	ws    *websocket.Conn
	ctx   context.Context
	hello wire.Hello
}

// server is a fake windkraft server for the runner endpoint.
type server struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	cond     chan struct{}
	gone     chan struct{} // closed at the end of the test
	conns    []*conn
	received map[uuid.UUID][]byte // contiguous output per run
	finished map[uuid.UUID][]wire.Finished
	warnings []wire.TokenWarning
	started  map[uuid.UUID]int
	refused  map[uuid.UUID][]wire.Refused
	ready    int
	// offline refuses every connection, rejected counts them.
	offline  bool
	rejected int
	// notReady is what the welcome says the server holds of the runner.
	notReady      *wire.NotReadyCheck
	frames        []string // kind and ID of the frames whose order a test checks, as they arrived
	checkFinished []wire.CheckFinished
	checkRepeats  []wire.CheckRepeat
	// checkLimits holds the check_limits of the last heartbeat.
	checkLimits []wire.CheckLimit
	// confirms are the confirm frames of the runner. confirmAnswer decides the answer, nil says
	// yes. With silence set no answer is sent at all.
	confirms        []wire.Confirm
	confirmAnswer   func(wire.Confirm) bool
	silence         bool
	cleanupFinished []uuid.UUID
	cleanupKept     []uuid.UUID
	signInStatuses  []wire.SignInStatus
	signInPrompts   []wire.SignInPrompt
	signInFinished  []wire.SignInFinished
	indexes         []wire.RepositoryIndex
	caught          []wire.SecretCaught
	heartbeats      int
	badToken        int
	// onOutput runs after bytes of a run arrived, with the connection that got them.
	onOutput func(c *conn, run uuid.UUID, total int)
	// closeCode closes every new connection right after the hello with this code, when not zero.
	closeCode int
	// silent makes the server stop reading after the welcome, so no ping gets an answer.
	silent bool
}

func newServer(t *testing.T) *server {
	t.Helper()
	s := &server{
		t: t, cond: make(chan struct{}), gone: make(chan struct{}),
		received: map[uuid.UUID][]byte{}, finished: map[uuid.UUID][]wire.Finished{}, started: map[uuid.UUID]int{}, refused: map[uuid.UUID][]wire.Refused{},
	}
	s.srv = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.srv.Close)
	t.Cleanup(func() { close(s.gone) })
	return s
}

func (s *server) url() string {
	return "ws" + strings.TrimPrefix(s.srv.URL, "http") + "/v1/runner/connect"
}

func (s *server) broadcast() {
	close(s.cond)
	s.cond = make(chan struct{})
}

func (s *server) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/runner/connect" || r.Header.Get("Authorization") != "Bearer "+testToken {
		s.mu.Lock()
		s.badToken++
		s.broadcast()
		s.mu.Unlock()
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	offline := s.offline
	if offline {
		s.rejected++
		s.broadcast()
	}
	s.mu.Unlock()
	if offline {
		http.Error(w, "offline", http.StatusServiceUnavailable)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(wire.MaxTextFrame + 4096)
	ctx := r.Context()
	_, raw, err := ws.Read(ctx)
	if err != nil {
		return
	}
	var hello wire.Hello
	if err := json.Unmarshal(raw, &hello); err != nil {
		_ = ws.Close(websocket.StatusProtocolError, "bad hello")
		return
	}
	c := &conn{ws: ws, ctx: ctx, hello: hello}

	s.mu.Lock()
	closeCode := s.closeCode
	notReady := s.notReady
	offsets := make([]wire.RunOffset, 0, len(hello.Runs))
	for _, run := range hello.Runs {
		offsets = append(offsets, wire.RunOffset{RunID: run.RunID, ReceivedOffset: int64(len(s.received[run.RunID]))})
	}
	if closeCode != 0 {
		s.conns = append(s.conns, c)
		s.broadcast()
	}
	s.mu.Unlock()

	if closeCode != 0 {
		_ = ws.Close(websocket.StatusCode(closeCode), "refused")
		return
	}
	welcome, _ := json.Marshal(wire.Welcome{Type: wire.TypeWelcome, HeartbeatSeconds: 1, Runs: offsets, NotReady: notReady})
	if err := ws.Write(ctx, websocket.MessageText, welcome); err != nil {
		return
	}
	// The connection counts as open only after the welcome, so a test never sends before it.
	s.mu.Lock()
	s.conns = append(s.conns, c)
	silent := s.silent
	s.broadcast()
	s.mu.Unlock()
	if silent {
		<-s.gone
		return
	}
	for {
		typ, raw, err := ws.Read(ctx)
		if err != nil {
			return
		}
		s.receive(c, typ, raw)
	}
}

func (s *server) receive(c *conn, typ websocket.MessageType, raw []byte) {
	if typ == websocket.MessageBinary {
		run, offset, data, err := wire.DecodeOutput(raw)
		if err != nil {
			s.t.Errorf("bad output frame: %v", err)
			return
		}
		s.mu.Lock()
		have := s.received[run]
		switch {
		case offset > int64(len(have)):
			s.t.Errorf("gap in the output of %s: got offset %d, have %d", run, offset, len(have))
		case offset+int64(len(data)) > int64(len(have)):
			s.received[run] = append(have, data[int64(len(have))-offset:]...)
		}
		total := len(s.received[run])
		hook := s.onOutput
		s.broadcast()
		s.mu.Unlock()
		if hook != nil {
			hook(c, run, total)
		}
		return
	}
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		s.t.Errorf("bad frame: %v", err)
		return
	}
	if head.Type == wire.TypeConfirm {
		s.answerConfirm(c, raw)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.broadcast()
	switch head.Type {
	case wire.TypeHeartbeat:
		var f wire.Heartbeat
		_ = json.Unmarshal(raw, &f)
		s.checkLimits = f.CheckLimits
		s.heartbeats++
	case wire.TypeTokenWarning:
		var f wire.TokenWarning
		if err := json.Unmarshal(raw, &f); err != nil {
			s.t.Errorf("bad warning: %v", err)
		}
		s.warnings = append(s.warnings, f)
		s.frames = append(s.frames, "token_warning "+f.RunID.String())
	case wire.TypeStarted:
		var f wire.Started
		_ = json.Unmarshal(raw, &f)
		s.started[f.RunID]++
		s.frames = append(s.frames, "started "+f.RunID.String())
	case wire.TypeRepositoryIndex:
		var f wire.RepositoryIndex
		_ = json.Unmarshal(raw, &f)
		s.indexes = append(s.indexes, f)
		s.frames = append(s.frames, "repository_index "+f.RunID.String())
	case wire.TypeReady:
		s.ready++
	case wire.TypeSecretCaught:
		var f wire.SecretCaught
		_ = json.Unmarshal(raw, &f)
		s.caught = append(s.caught, f)
		s.frames = append(s.frames, "secret_caught "+f.RunID.String())
	case wire.TypeRefused:
		var f wire.Refused
		_ = json.Unmarshal(raw, &f)
		s.refused[f.RunID] = append(s.refused[f.RunID], f)
		s.frames = append(s.frames, "refused "+f.RunID.String())
	case wire.TypeFinished:
		var f wire.Finished
		if err := json.Unmarshal(raw, &f); err != nil {
			s.t.Errorf("bad finished frame: %v", err)
			return
		}
		if f.OutputSize != int64(len(s.received[f.RunID])) {
			s.t.Errorf("finished before the last output frame: size %d, received %d", f.OutputSize, len(s.received[f.RunID]))
		}
		s.finished[f.RunID] = append(s.finished[f.RunID], f)
		s.frames = append(s.frames, "finished "+f.RunID.String())
	case wire.TypeCheckRepeat:
		var f wire.CheckRepeat
		_ = json.Unmarshal(raw, &f)
		s.checkRepeats = append(s.checkRepeats, f)
	case wire.TypeCheckFinished:
		var f wire.CheckFinished
		_ = json.Unmarshal(raw, &f)
		s.checkFinished = append(s.checkFinished, f)
	case wire.TypeCleanupFinished:
		var f wire.CleanupFinished
		_ = json.Unmarshal(raw, &f)
		s.cleanupFinished = append(s.cleanupFinished, f.TaskID)
		if f.Kept {
			s.cleanupKept = append(s.cleanupKept, f.TaskID)
		}
		s.frames = append(s.frames, "cleanup_finished "+f.TaskID.String())
	case wire.TypeSignInStatus:
		var f wire.SignInStatus
		_ = json.Unmarshal(raw, &f)
		s.signInStatuses = append(s.signInStatuses, f)
	case wire.TypeSignInPrompt:
		var f wire.SignInPrompt
		_ = json.Unmarshal(raw, &f)
		s.signInPrompts = append(s.signInPrompts, f)
	case wire.TypeSignInFinished:
		var f wire.SignInFinished
		_ = json.Unmarshal(raw, &f)
		s.signInFinished = append(s.signInFinished, f)
	default:
		s.t.Errorf("unexpected frame %q", head.Type)
	}
}

// answerConfirm records a confirm frame and answers it, unless the test asks for silence.
func (s *server) answerConfirm(c *conn, raw []byte) {
	var f wire.Confirm
	if err := json.Unmarshal(raw, &f); err != nil {
		s.t.Errorf("bad confirm frame: %v", err)
		return
	}
	s.mu.Lock()
	s.confirms = append(s.confirms, f)
	answer, silent := s.confirmAnswer, s.silence
	s.broadcast()
	s.mu.Unlock()
	if silent {
		return
	}
	ok := answer == nil || answer(f)
	reason := ""
	if !ok {
		reason = "the lease of the task changed"
	}
	data, _ := json.Marshal(wire.Confirmed{Type: wire.TypeConfirmed, ConfirmID: f.ConfirmID, OK: ok, Reason: reason})
	if err := c.ws.Write(c.ctx, websocket.MessageText, data); err != nil {
		s.t.Logf("answer a confirm frame: %v", err)
	}
}

// confirmsOf lists the confirm frames of a task.
func (s *server) confirmsOf(task uuid.UUID) []wire.Confirm {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []wire.Confirm
	for _, f := range s.confirms {
		if f.TaskID == task {
			out = append(out, f)
		}
	}
	return out
}

// waitFor polls a condition under the lock until it holds.
func (s *server) waitFor(what string, cond func() bool) {
	s.t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		s.mu.Lock()
		ok := cond()
		wait := s.cond
		s.mu.Unlock()
		if ok {
			return
		}
		select {
		case <-wait:
		case <-deadline:
			s.t.Fatalf("timeout waiting for %s", what)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (s *server) current() *conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.conns) == 0 {
		return nil
	}
	return s.conns[len(s.conns)-1]
}

func (s *server) connCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

// send writes a frame to the newest connection.
func (s *server) send(frame any) {
	s.t.Helper()
	s.waitFor("a connection", func() bool { return len(s.conns) > 0 })
	c := s.current()
	data, err := json.Marshal(frame)
	if err != nil {
		s.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.ws.Write(ctx, websocket.MessageText, data); err != nil {
		s.t.Fatalf("send: %v", err)
	}
}

func (s *server) dropCurrent() {
	if c := s.current(); c != nil {
		_ = c.ws.CloseNow()
	}
}

func (s *server) waitConns(n int) {
	s.t.Helper()
	s.waitFor(fmt.Sprintf("%d connections", n), func() bool { return len(s.conns) >= n })
}

func (s *server) waitFinished(run uuid.UUID, count int) wire.Finished {
	s.t.Helper()
	s.waitFor("finished frame", func() bool { return len(s.finished[run]) >= count })
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.finished[run][count-1]
}

func (s *server) output(run uuid.UUID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(bytes.Clone(s.received[run]))
}

// forget drops the output the server holds of a run, as a storage loss would.
func (s *server) forget(run uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.received, run)
}

func (s *server) ack(run uuid.UUID) {
	s.t.Helper()
	s.send(wire.FinishedAck{Type: wire.TypeFinishedAck, RunID: run})
}

// rig is a runner with its server, workspace and fake remote.
type rig struct {
	t      *testing.T
	srv    *server
	ws     *workspace.Workspace
	runner *runner.Runner
	// options built the runner: a test starts a second one with them.
	options runner.Options
	remote  string
	// env selects the git configuration of the rig. The workspace of the rig
	// adds it to the environment of this process.
	env    []string
	cancel context.CancelFunc
	done   chan error
}

type rigOption func(*runner.Options)

// setRunnerToken puts a token into the environment of the test binary, after
// testutil.Main cleared it, so the tests prove that it does not reach the agent.
// It is set once: a test that runs in parallel cannot use t.Setenv.
var setRunnerToken = sync.OnceValue(func() error {
	return os.Setenv("WINDKRAFT_RUNNER_TOKEN", "secret-token-of-the-runner") //nolint:usetesting // one value for the process, set once
})

func newRig(t *testing.T, opts ...rigOption) *rig {
	t.Helper()
	return newRigAt(t, shortDir(t), opts...)
}

func newRigAt(t *testing.T, root string, opts ...rigOption) *rig {
	t.Helper()
	remote, env := testutil.GitRemoteEnv(t, "example", "shop")
	if err := setRunnerToken(); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.New(root)
	if err != nil {
		t.Fatal(err)
	}
	g := &rig{t: t, srv: newServer(t), ws: ws, remote: remote, env: env}
	o := runner.Options{
		Home:       t.TempDir(),
		ConnectURL: g.srv.url(), Token: "", Version: "0.0.1-test", Workspace: ws,
		Boundary: boundary.None{},
		// The disk of the host never decides about a test.
		DiskSpace: plentyOfSpace,
		Adapters:  []agent.Adapter{fakeAdapter{bin: testutil.BuildTool(t, "fakeagent")}},
		// The variables of the fake agent are none of the list every agent gets.
		AgentEnv: []string{"FAKE_AGENT_DIR", "FAKE_AGENT_ROOT", "FAKE_GH_DIR", "FAKE_LINGER_IGNORE_TERM", "FAKE_PLUGIN_LIST"},
		Checker:  &checks.Checker{Exec: checks.OSExec(t.TempDir()), Opts: checks.Options{Poll: 20 * time.Millisecond, NoChecksGrace: 50 * time.Millisecond, MaxErrors: 3}},
		Settle:   400 * time.Millisecond, TermGrace: 600 * time.Millisecond, ShutdownGrace: 10 * time.Second,
		QuietLimit: 300 * time.Millisecond, BackoffMin: 20 * time.Millisecond, BackoffMax: 100 * time.Millisecond,
	}
	o.Token = config.Secret(testToken)
	// The login of gh of the host never enters a test.
	o.GitHubToken = func(context.Context) (string, error) { return ghLogin, nil }
	for _, opt := range opts {
		opt(&o)
	}
	// Read the environment on each call so serial tests can still set variables.
	home := o.Home
	ws.Environ = func() []string {
		return append(append(testutil.RunnerEnv(home), env...), "FAKE_AGENT_ROOT="+ws.Root())
	}
	g.options = o
	r, err := runner.New(o)
	if err != nil {
		t.Fatal(err)
	}
	g.runner = r
	return g
}

// plentyOfSpace is the disk of a test that does not look at it.
func plentyOfSpace(string) (free, total uint64, err error) { return 1 << 40, 1 << 40, nil }

// start runs the runner in the background. stop ends it and returns its error.
func (g *rig) start() {
	g.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	g.cancel = cancel
	done, run := make(chan error, 1), g.runner
	g.done = done
	go func() { done <- run.Run(ctx) }()
	g.t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				g.t.Logf("the runner ended with %v", err)
			}
		case <-time.After(30 * time.Second):
			g.t.Error("the runner did not stop")
		}
	})
}

func (g *rig) stop() error {
	g.t.Helper()
	g.cancel()
	select {
	case err := <-g.done:
		g.done <- err
		return err
	case <-time.After(30 * time.Second):
		g.t.Fatal("the runner did not stop")
		return nil
	}
}

// expectedBrief is the brief file of a run that got the body mode=ok: the
// runner writes it as the server sent it.
func (g *rig) expectedBrief() string { return "mode=ok\n" }

// git runs git with the git configuration of the rig.
func (g *rig) git(dir string, args ...string) string {
	g.t.Helper()
	return testutil.GitEnv(g.t, g.env, dir, args...)
}

// gitConfig is the git configuration file of the rig.
func (g *rig) gitConfig() string {
	g.t.Helper()
	for _, kv := range g.env {
		if value, ok := strings.CutPrefix(kv, "GIT_CONFIG_GLOBAL="); ok {
			return value
		}
	}
	g.t.Fatal("the rig has no git configuration")
	return ""
}

// setGitEnv puts the git configuration of the rig into the environment of the
// process, for a test that stays serial and runs programs that use git.
func (g *rig) setGitEnv() {
	g.t.Helper()
	for _, kv := range g.env {
		name, value, _ := strings.Cut(kv, "=")
		g.t.Setenv(name, value)
	}
}

type startOption func(*wire.Start)

func newStart(brief string, opts ...startOption) wire.Start {
	s := wire.Start{
		Type: wire.TypeStart, RunID: uuid.New(), Lease: 1, Push: true, PushRule: wire.PushRule{BlockedPaths: []string{}}, SessionID: uuid.New(), TaskID: uuid.New(), TaskNumber: 7, Branch: "windkraft/7",
		StepKey: "implement", RepositoryURL: "https://github.com/example/shop", DefaultBranch: "main",
		AgentType: gen.Claude, Model: "sonnet", Brief: brief,
		TimeoutSecs: 60, Cols: 200, Rows: 50,
	}
	for _, o := range opts {
		o(&s)
	}
	return s
}

func (fakeAdapter) TelemetryEnv(endpoint string) []string {
	return agent.Claude{}.TelemetryEnv(endpoint)
}

// shortDir is a directory of this test with a short path. The runner puts a unix socket below its
// work directory, and t.TempDir holds the name of the test, which makes the path too long.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ws") //nolint:usetesting // t.TempDir is too long, see above
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("remove the work directory: %v", err)
		}
	})
	return dir
}
