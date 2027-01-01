// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/app"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/provider"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	rconfig "github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

const (
	origin  = "http://app.test"
	repoURL = "https://github.com/example/shop"
	wait    = 60 * time.Second
)

// allowAll is the session helper of the tests: every request is the same user.
type allowAll struct{ user auth.User }

func (allowAll) CheckSession(context.Context, string) error {
	return nil
}

func (a allowAll) Authenticate(context.Context, string) (auth.User, uuid.UUID, error) {
	return a.user, uuid.Nil, nil
}

func (allowAll) SessionCookieName() string { return "__Host-session" }

// clock is the time of the engine and the runner. A test moves it.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) AfterFunc(d time.Duration, f func()) func() bool {
	return time.AfterFunc(d, f).Stop
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// syncBuffer is a log buffer the server and the test share.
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

// fakeAdapter starts the fake agent program of the runner tests and says how it
// was started in its arguments.
type fakeAdapter struct {
	bin string
	// agentType is the program the fake stands for. Empty is claude.
	agentType gen.AgentType
	// login is the login directory of an account beside the default one.
	login string
}

// ForLogin and LoginEnv make the fake a program with several accounts.
func (a fakeAdapter) ForLogin(dir string) agent.Adapter {
	a.login = filepath.Base(dir)
	return a
}

func (a fakeAdapter) LoginEnv(env []string) []string { return env }

func (a fakeAdapter) Type() gen.AgentType {
	if a.agentType == "" {
		return gen.Claude
	}
	return a.agentType
}
func (a fakeAdapter) PluginBinary() string { return string(a.Type()) }
func (a fakeAdapter) Program() string      { return a.bin }
func (fakeAdapter) Probe() error           { return nil }
func (fakeAdapter) Resumable() bool        { return true }
func (fakeAdapter) EnvVars() []string      { return agent.Claude{}.EnvVars() }
func (a fakeAdapter) Command(spec agent.Spec) (agent.Command, error) {
	return agent.Command{Path: a.bin, Args: []string{"--model", spec.Model, "--session", spec.SessionID, fmt.Sprintf("--resume=%v", spec.Resume), "--login=" + a.login}}, nil
}

func (fakeAdapter) Limits(context.Context) []agent.Limit { return nil }
func (fakeAdapter) Startup(screen []byte) agent.Startup  { return agent.Claude{}.Startup(screen) }

func (fakeAdapter) DetectUsageLimit(tail []byte, now time.Time) agent.UsageLimit {
	return agent.DetectUsageLimit(tail, now)
}

// server is one run of the server stack.
type server struct {
	app    *app.App
	cancel context.CancelFunc
	done   chan error
}

// ghLogin is what the runner takes for the login of gh of its host.
const ghLogin = "value-of-the-gh-login-of-the-test"

// world is the whole system of one test.
type world struct {
	t        *testing.T
	pool     *pgxpool.Pool
	logs     *syncBuffer
	logger   *slog.Logger
	user     auth.User
	tokens   *auth.Service
	clock    *clock
	hubClock *clock
	dataDir  string
	addr     string
	srv      *server
	// version is the release of the server. A test of the host setup sets one and restarts.
	version string
	// githubChecksApp is the App of the server. A test of the default branch sets one and restarts.
	githubChecksApp config.GitHubChecksApp
	// publicURL is the public address of the server. A test with hosts sets one and restarts.
	publicURL string

	agentDir   string
	ghDir      string
	ghExec     checks.Exec
	bare       string
	workDir    string
	boxed      bool
	runnerHome string
	fakeBin    string
	program    gen.AgentType

	project gen.Project
	runner  gen.Runner
	token   string

	// settle is how long the result file stays unchanged before the runner ends the agent.
	settle time.Duration
	// repositories is the list of allowed repositories of the runner. A test sets one and restarts it.
	repositories []string

	run *runnerProc

	// webhook receives the webhooks of the person.
	webhook *receiver
}

// runnerProc is one start of the real runner.
type runnerProc struct {
	cancel context.CancelFunc
	done   chan error
	ws     *workspace.Workspace
}

// newWorld builds the system: a database, the server, a local git remote, a
// fake gh, the fake agent, a project of the default workflow and a runner that
// is connected. The test must not run in parallel, because it sets the
// environment.
func newWorld(t *testing.T, slots int) *world { return newWorldOf(t, slots, gen.Claude) }

// newWorldOf is a world whose only runner holds one account of the program.
func newWorldOf(t *testing.T, slots int, program gen.AgentType) *world {
	return newWorldWithClock(t, slots, program, nil)
}

func newWorldWithClock(t *testing.T, slots int, program gen.AgentType, shared *clock, configure ...func(*world)) *world {
	t.Helper()
	w := &world{t: t, program: program, logs: &syncBuffer{}, clock: &clock{t: time.Now().UTC()}, settle: 300 * time.Millisecond}
	if shared != nil {
		w.clock = shared
		w.hubClock = shared
	}
	w.logger = slog.New(slog.NewJSONHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	pool, err := db.Connect(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	w.pool = pool
	w.user = auth.User{ID: uuid.New(), Login: "tester"}
	w.exec(`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES ($1, 1, 'tester', 'https://example.com/a.png', now(), now())`, w.user.ID)
	if err := workflow.Install(t.Context(), pool, w.logger, "dev"); err != nil {
		t.Fatalf("Install: %v", err)
	}

	// The fake gh sets the git configuration first, the local remote overrides it.
	w.ghDir = testutil.FakeGH(t, ghScript(openPR(), openPR(), openPR(), mergedPR()), false)
	w.ghExec = checks.OSExec(t.TempDir())
	for _, setup := range configure {
		setup(w)
	}
	w.bare = testutil.GitRemote(t, "example", "shop")
	w.agentDir = t.TempDir()
	t.Setenv("FAKE_AGENT_DIR", w.agentDir)
	w.fakeBin = testutil.BuildTool(t, "fakeagent")
	w.workDir = t.TempDir()
	w.runnerHome = t.TempDir()
	t.Setenv("FAKE_AGENT_ROOT", w.workDir)
	w.dataDir = t.TempDir()

	w.webhook = newReceiver(t)
	w.exec(`INSERT INTO user_webhooks (user_id, url, secret, enabled) VALUES ($1, $2, 's', true)`, w.user.ID, w.webhook.srv.URL)

	w.startServer("127.0.0.1:0")

	var wfs struct {
		Items []gen.Workflow `json:"items"`
	}
	mustJSON(t, w.list("/workflows"), &wfs)
	var wf gen.Workflow
	for _, item := range wfs.Items {
		if item.Name == workflow.DefaultWorkflowName {
			wf = item
		}
	}
	if wf.Name == "" {
		t.Fatal("no default workflow")
	}
	w.project = post[gen.Project](w, "/projects", map[string]any{"name": "shop", "repository_url": repoURL, "workflow_id": wf.Id}, http.StatusCreated)
	// The account comes first: a new capacity takes the only one of its program.
	family := provider.DefaultFamily(string(program))
	w.exec("INSERT INTO provider_accounts (name, family) VALUES ('personal', $1) ON CONFLICT (name) DO NOTHING", family)
	created := post[gen.RunnerWithToken](w, "/runners", map[string]any{
		"name": "local", "enabled": true, "read_access": true,
		"capacity": []map[string]any{{"agent_type": string(program), "slots": slots}},
	}, http.StatusCreated)
	w.runner, w.token = created.Runner, created.Token
	// The scheduler parks an account whose billing is unknown. A new account serves public projects by default.
	w.exec("UPDATE provider_accounts SET billing = 'subscription' WHERE name = 'personal'")
	w.startRunner(w.token)
	w.waitConnected(true)
	return w
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.t.Context(), sql, args...); err != nil {
		w.t.Fatalf("exec %q: %v", sql, err)
	}
}

func mustJSON(t *testing.T, raw []byte, out any) {
	t.Helper()
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}

// startServer starts the whole server stack on an address. The first start uses
// port 0, a restart the address of the first.
func (w *world) startServer(addr string) {
	w.t.Helper()
	cfg := config.Config{
		AllowedOrigins: []string{origin}, AllowedHosts: []string{"127.0.0.1"},
		GitHubChecksApp: w.githubChecksApp,
		Auth:            config.Auth{WebPath: "/app", PublicURL: w.publicURL},
		Recordings:      config.Recordings{DataDir: w.dataDir, Retention: config.DefaultRecordingRetention},
		Usage:           config.Usage{Retention: config.DefaultUsageRetention},
		// The hosts feature is on: the master key is made for this test and is never used elsewhere.
		Hosts: config.Hosts{Secret: config.Secret(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, config.HostsSecretLen)))},
		// The tests of a retry and of a repeated step expect the session to resume. Off is the default.
		ResumeSessions: true,
	}
	lifecycle := httpserver.NewLifecycle()
	// The sessions are a stub; the service of the sign-in only checks API tokens.
	tokens, err := auth.New(auth.Options{
		Config: config.Auth{
			GitHubClientID: "e2e", GitHubClientSecret: "e2e-secret", AllowedLogins: []string{"tester"}, PublicURL: "http://localhost:8080",
			SessionLifetime: config.DefaultSessionLifetime, SessionIdleTimeout: config.DefaultSessionIdleTimeout, InsecureCookies: true,
		},
		Origin: origin, DB: w.pool, Logger: w.logger,
	})
	if err != nil {
		w.t.Fatalf("auth.New: %v", err)
	}
	w.tokens = tokens
	opts := app.Options{
		Config: cfg, Pool: w.pool, Logger: w.logger, Auth: tokens, Sessions: allowAll{user: w.user}, Lifecycle: lifecycle,
		Now: w.clock.Now, Tick: 50 * time.Millisecond, Version: w.version, WebhookClient: w.webhook.srv.Client(),
	}
	if w.hubClock != nil {
		opts.HubClock = w.hubClock
	}
	a, err := app.New(opts)
	if err != nil {
		w.t.Fatalf("app.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(w.t.Context()))
	// After a restart the old listener may need a moment to let go of the port.
	var api httpserver.Service
	deadline := time.Now().Add(10 * time.Second)
	for {
		api, err = httpserver.Listen(ctx, httpserver.NewServer(addr, a.Handler))
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			w.t.Fatalf("listen: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	w.addr = api.Listener.Addr().String()
	a.Start(ctx)
	done := make(chan error, 1)
	go func() { done <- httpserver.Run(ctx, w.logger, 10*time.Second, 0, lifecycle, api) }()
	w.srv = &server{app: a, cancel: cancel, done: done}
	w.t.Cleanup(w.stopServer)
}

// stopServer shuts the server down like a signal does and waits for it.
func (w *world) stopServer() {
	s := w.srv
	if s == nil {
		return
	}
	w.srv = nil
	s.cancel()
	select {
	case <-s.done: //nolint:errcheck // The result of Run is the shutdown, not a fault of the test.
	case <-time.After(30 * time.Second):
		w.t.Error("the server did not stop")
	}
	if err := s.app.Close(w.t.Context()); err != nil {
		w.t.Errorf("close the server: %v", err)
	}
}

func (w *world) base() string { return "http://" + w.addr + "/v1" }

// do sends a request as the signed-in user.
func (w *world) do(method, path string, body any) (int, []byte) {
	w.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			w.t.Fatalf("encode: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(w.t.Context(), method, w.base()+path, reader)
	if err != nil {
		w.t.Fatalf("request: %v", err)
	}
	req.Header.Set("Origin", origin)
	req.AddCookie(&http.Cookie{Name: "__Host-session", Value: "test"}) //nolint:gosec // A test cookie.
	if reader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		w.t.Fatalf("read: %v", err)
	}
	return resp.StatusCode, data
}

func (w *world) list(path string) []byte {
	w.t.Helper()
	status, data := w.do(http.MethodGet, path, nil)
	if status != http.StatusOK {
		w.t.Fatalf("GET %s = %d: %s", path, status, data)
	}
	return data
}

func post[T any](w *world, path string, body any, want int) T {
	w.t.Helper()
	status, data := w.do(http.MethodPost, path, body)
	if status != want {
		w.t.Fatalf("POST %s = %d, want %d: %s", path, status, want, data)
	}
	var out T
	if len(data) > 0 {
		mustJSON(w.t, data, &out)
	}
	return out
}

func get[T any](w *world, path string) T {
	w.t.Helper()
	var out T
	mustJSON(w.t, w.list(path), &out)
	return out
}

// startRunner starts the real runner against the server with the fake agent.
func (w *world) startRunner(token string) {
	w.t.Helper()
	w.startWithAdapter(token, fakeAdapter{bin: w.fakeBin, agentType: w.program})
}

func (w *world) startWithAdapter(token string, a agent.Adapter) {
	w.t.Helper()
	ws, err := workspace.New(w.workDir)
	if err != nil {
		w.t.Fatal(err)
	}
	ws.Environ = func() []string { return testutil.RunnerEnv(w.runnerHome) }
	var sandbox boundary.Boundary = boundary.None{}
	if w.boxed {
		sandbox = boundary.New()
		if err := sandbox.Probe(w.t.Context()); err != nil {
			if os.Getenv("CI") != "" && runtime.GOOS == "linux" {
				w.t.Fatal(err)
			}
			w.t.Skipf("publication assistance needs a sandbox: %v", err)
		}
	}
	r, err := runner.New(runner.Options{
		Home:       w.runnerHome,
		ConnectURL: "ws://" + w.addr + "/v1/runner/connect", Token: rconfig.Secret(token), Version: "0.0.1-e2e", Workspace: ws,
		Boundary: sandbox,
		BoxExtra: func(b *boundary.Box) {
			b.Write = append(b.Write, w.agentDir, filepath.Dir(filepath.Dir(w.bare)))
		},
		// The disk of the host never decides about a test.
		DiskSpace: func(string) (uint64, uint64, error) { return 1 << 40, 1 << 40, nil },
		Adapters:  []agent.Adapter{a},
		PluginExec: func(string) checks.Exec {
			return func(_ context.Context, binary string, args ...string) (checks.Output, error) {
				if binary != string(w.program) || !strings.HasPrefix(strings.Join(args, " "), "plugin list --json") {
					return checks.Output{}, fmt.Errorf("unexpected plugin command %s %v", binary, args)
				}
				if w.program == gen.Codex {
					return checks.Output{Stdout: `{"installed":[{"pluginId":"conventions@example","enabled":true,"installed":true,"version":"1.2.3"}]}`}, nil
				}
				return checks.Output{Stdout: "[]"}, nil
			}
		},
		AgentEnv: []string{"FAKE_AGENT_DIR", "FAKE_AGENT_ROOT"},
		Policy:   wire.Policy{Repositories: w.repositories},
		// The login of gh of the host never enters a test.
		GitHubToken: func(context.Context) (string, error) { return ghLogin, nil },
		Checker: &checks.Checker{
			Exec: w.ghExec,
			Opts: checks.Options{Poll: 20 * time.Millisecond, NoChecksGrace: 50 * time.Millisecond, MaxErrors: 3},
		},
		Logger: w.logger, Now: w.clock.Now,
		Settle: w.settle, TermGrace: 600 * time.Millisecond, ShutdownGrace: 10 * time.Second,
		ReadyInterval: 100 * time.Millisecond,
		Usage:         true, UsageGrace: time.Second,
		QuietLimit: 300 * time.Millisecond, BackoffMin: 20 * time.Millisecond, BackoffMax: 100 * time.Millisecond,
	})
	if err != nil {
		w.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(w.t.Context()))
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	p := &runnerProc{cancel: cancel, done: done, ws: ws}
	w.run = p
	w.t.Cleanup(func() { w.stopRunnerProc(p) })
}

// stopRunner stops the runner like a signal does.
func (w *world) stopRunner() { w.stopRunnerProc(w.run) }

func (w *world) stopRunnerProc(p *runnerProc) {
	if p == nil || p.cancel == nil {
		return
	}
	p.cancel()
	p.cancel = nil
	select {
	case <-p.done: //nolint:errcheck // The runner ends with nil or the context error.
	case <-time.After(30 * time.Second):
		w.t.Error("the runner did not stop")
	}
}

// eventually polls until the condition holds.
func (w *world) eventually(what string, cond func() bool) {
	w.t.Helper()
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("timed out waiting for %s\nlog:\n%s", what, tail(w.logs.String(), 6000))
}

// tail is the end of the log without the lines of requests.
func tail(s string, n int) string {
	var keep []string
	for _, l := range strings.Split(s, "\n") {
		if !strings.Contains(l, `"msg":"request"`) {
			keep = append(keep, l)
		}
	}
	s = strings.Join(keep, "\n")
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

func (w *world) waitConnected(want bool) {
	w.t.Helper()
	w.eventually(fmt.Sprintf("the runner connected=%v", want), func() bool {
		return get[gen.Runner](w, "/runners/"+w.runner.Id.String()).Connected == want
	})
}

func (w *world) task(id uuid.UUID) gen.Task { return get[gen.Task](w, "/tasks/"+id.String()) }

func stepOf(t gen.Task) string {
	if t.StepKey == nil {
		return ""
	}
	return *t.StepKey
}

func statusOf(t gen.Task) string {
	if t.StepStatus == nil {
		return ""
	}
	return string(*t.StepStatus)
}

// waitAt waits until the active task stands on a step with a status.
func (w *world) waitAt(id uuid.UUID, step, status string) gen.Task {
	w.t.Helper()
	var got gen.Task
	w.eventually(fmt.Sprintf("task at active/%s/%s", step, status), func() bool {
		got = w.task(id)
		return string(got.State) == "active" && stepOf(got) == step && statusOf(got) == status
	})
	return got
}

func (w *world) waitState(id uuid.UUID, state string) gen.Task {
	w.t.Helper()
	var got gen.Task
	w.eventually("task in state "+state, func() bool {
		got = w.task(id)
		return string(got.State) == state
	})
	return got
}

// newTask creates a task of the person through the API.
func (w *world) newTask(title string) gen.Task {
	w.t.Helper()
	return post[gen.Task](w, "/tasks", map[string]any{"project_id": w.project.Id, "title": title, "description": "Please."}, http.StatusCreated)
}

// These scenarios script the entire Open PR agent. Pin them to a revision
// from before runner publication, the same way a task survives an upgrade.
func (w *world) useLegacyPublication() {
	w.t.Helper()
	w.exec(`WITH previous AS (
 INSERT INTO workflow_revisions (workflow_id, number, document, release)
 SELECT workflow_id, number + 1, replace(replace(r.document::text, 'Publication v1.', ''), '"runner_publication": true, ', '')::jsonb, '0.17.0'
 FROM workflow_revisions r JOIN workflows w ON w.revision_id=r.id
 WHERE w.builtin IS NOT NULL AND r.document::text LIKE '%Publication v1.%'
 RETURNING workflow_id, id
 )
 UPDATE workflows w SET revision_id=previous.id FROM previous WHERE previous.workflow_id=w.id`)
}

// script puts the results of the next starts of the agent into the queue.
func (w *world) script(entries ...agentEntry) {
	w.t.Helper()
	// Agents of the runs before may still take their entries.
	unlock, err := testutil.LockAgentDir(w.agentDir)
	if err != nil {
		w.t.Fatal(err)
	}
	defer unlock()
	path := filepath.Join(w.agentDir, "queue.json")
	var queue []agentEntry
	if data, err := os.ReadFile(path); err == nil { //nolint:gosec // A path of the test.
		_ = json.Unmarshal(data, &queue)
	}
	queue = append(queue, entries...)
	raw, err := json.Marshal(queue)
	if err != nil {
		w.t.Fatal(err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		w.t.Fatal(err)
	}
}

type agentEntry struct {
	Mode   string `json:"mode,omitempty"`
	Result string `json:"result,omitempty"`
	Output string `json:"output,omitempty"`
	// NoCommit is set for every step but implement: the other steps may not push, so they leave no commit.
	NoCommit bool `json:"no_commit,omitempty"`
}

func ok(result string) agentEntry {
	return agentEntry{Result: result, NoCommit: !strings.Contains(result, `"implemented"`)}
}

func result(outcome, comment string) string {
	return fmt.Sprintf(`{"outcome":%q,"comment":%q}`, outcome, comment)
}

// starts counts the starts of the agent so far.
func (w *world) starts() int {
	n := 0
	for {
		if _, err := os.Stat(filepath.Join(w.agentDir, fmt.Sprintf("brief-%d.txt", n+1))); err != nil {
			return n
		}
		n++
	}
}

func (w *world) args(n int) string {
	w.t.Helper()
	b, err := os.ReadFile(filepath.Join(w.agentDir, fmt.Sprintf("args-%d.txt", n))) //nolint:gosec // A path of the test.
	if err != nil {
		w.t.Fatalf("args of start %d: %v", n, err)
	}
	return string(b)
}

func (w *world) brief(n int) string {
	w.t.Helper()
	b, err := os.ReadFile(filepath.Join(w.agentDir, fmt.Sprintf("brief-%d.txt", n))) //nolint:gosec // A path of the test.
	if err != nil {
		w.t.Fatalf("brief of start %d: %v", n, err)
	}
	return string(b)
}

// ghStep is one answer of the fake gh.
type ghStep = testutil.GHStep

func prState(state string) ghStep {
	b, _ := json.Marshal(map[string]string{"state": state, "headRefOid": "abc123", "body": "Why.", "title": "feat: x"})
	return ghStep{Stdout: string(b)}
}

func openPR() ghStep   { return prState("OPEN") }
func mergedPR() ghStep { return prState("MERGED") }

func ghScript(view ...ghStep) testutil.GHScript {
	green := ghStep{Stdout: `[{"name":"build","bucket":"pass"}]`}
	return testutil.WithGHDefaults(testutil.GHScript{View: view, Checks: []ghStep{green}, Merge: []ghStep{{}}})
}

func (w *world) ghCalls() string {
	b, _ := os.ReadFile(filepath.Join(w.ghDir, "calls.log")) //nolint:gosec // A path of the test.
	return string(b)
}

// branchOnRemote reports whether the branch of the task is on the local remote.
func (w *world) branchOnRemote(number int) bool {
	cmd := fmt.Sprintf("windkraft/%d", number)
	out := testutil.Git(w.t, w.bare, "branch", "--list", cmd)
	return strings.Contains(out, cmd)
}

// remoteBranches lists the branches on the local remote except the default branch.
func (w *world) remoteBranches() []string {
	var out []string
	for line := range strings.SplitSeq(testutil.Git(w.t, w.bare, "branch", "--list"), "\n") {
		if name := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "*")); name != "" && name != "main" {
			out = append(out, name)
		}
	}
	return out
}

func (fakeAdapter) TelemetryEnv(endpoint string) []string {
	return agent.Claude{}.TelemetryEnv(endpoint)
}

// replaceLostRunner disconnects the first runner while Git still waits for the
// remote hook. Its finished frame can no longer reach the server.
func (w *world) replaceLostRunner(task gen.Task, release func()) {
	w.t.Helper()
	first := w.task(task.Id)
	if status, _ := w.do(http.MethodPut, "/runners/"+w.runner.Id.String(), map[string]any{"name": "local", "enabled": false, "read_access": true, "capacity": []map[string]any{{"agent_type": string(w.program), "slots": 1}}}); status != http.StatusOK {
		w.t.Fatalf("pause: %d", status)
	}
	if first.CurrentRunId == nil {
		w.t.Fatal("no live run at the push barrier")
	}
	post[gen.RunnerWithToken](w, "/runners/"+w.runner.Id.String()+"/rotate-token", nil, http.StatusOK)
	w.waitConnected(false)
	release()
	w.stopRunner()
	if err := w.srv.app.Engine.LoseRun(w.t.Context(), *first.CurrentRunId, "lost after push", engine.LossNotReported); err != nil {
		w.t.Fatal(err)
	}
	other := post[gen.RunnerWithToken](w, "/runners", map[string]any{
		"name": "replacement", "enabled": true, "read_access": true,
		"capacity": []map[string]any{{"agent_type": string(w.program), "slots": 1}},
	}, http.StatusCreated)
	post[gen.Task](w, "/tasks/"+task.Id.String()+"/rebind", map[string]any{"runner_id": other.Runner.Id}, http.StatusOK)
	w.runner, w.token = other.Runner, other.Token
	w.workDir = w.t.TempDir()
	w.t.Setenv("FAKE_AGENT_ROOT", w.workDir)
	w.startRunner(w.token)
	w.waitConnected(true)
}

func (w *world) waitBranchFailure(task uuid.UUID, detail string) {
	w.t.Helper()
	w.eventually("refusal with "+detail, func() bool {
		var found bool
		err := w.pool.QueryRow(w.t.Context(), "SELECT EXISTS(SELECT 1 FROM runs r JOIN sessions s ON s.id=r.session_id WHERE s.task_id=$1 AND r.failure_detail LIKE $2)", task, "%"+detail+"%").Scan(&found)
		if err != nil {
			w.t.Fatal(err)
		}
		return found
	})
}
