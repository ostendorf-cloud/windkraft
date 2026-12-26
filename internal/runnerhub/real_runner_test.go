// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
)

// fakeAdapter starts the fake agent program of the runner tests.
type fakeAdapter struct{ bin string }

func (fakeAdapter) Type() gen.AgentType { return gen.Claude }
func (a fakeAdapter) Program() string   { return a.bin }
func (fakeAdapter) Probe() error        { return nil }
func (fakeAdapter) Resumable() bool     { return true }
func (fakeAdapter) EnvVars() []string   { return agent.Claude{}.EnvVars() }
func (a fakeAdapter) Command(spec agent.Spec) (agent.Command, error) {
	return agent.Command{Path: a.bin, Args: []string{"--model", spec.Model, "--session", spec.SessionID, fmt.Sprintf("--resume=%v", spec.Resume)}}, nil
}

func (fakeAdapter) Limits(context.Context) []agent.Limit { return nil }
func (fakeAdapter) Startup(screen []byte) agent.Startup  { return agent.Claude{}.Startup(screen) }

func (fakeAdapter) DetectUsageLimit(tail []byte, now time.Time) agent.UsageLimit {
	return agent.DetectUsageLimit(tail, now)
}

// buildFakeAgent builds the fake agent of the runner tests into a directory of the test.
func buildFakeAgent(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
	out := filepath.Join(t.TempDir(), "fakeagent")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", out, "./internal/runner/testdata/fakeagent") //nolint:gosec // A fixed program of the tests.
	cmd.Dir = dir
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the fake agent: %v\n%s", err, b)
	}
	return out
}

// TestRealRunnerAgainstTheHub runs the runner of this repository with its
// fake agent against the hub: the hello, a run with real terminal output, the
// result, the acknowledgment and the hello of the reconnect.
//
// It stays serial: testutil.GitRemote sets the environment.
func TestRealRunnerAgainstTheHub(t *testing.T) {
	e := newEnv(t)
	testutil.GitRemote(t, "example", "shop")
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_AGENT_ROOT", ws.Root())
	r, err := runner.New(runner.Options{
		AgentEnv:    []string{"FAKE_AGENT_ROOT"},
		GitHubToken: func(context.Context) (string, error) { return "", nil },
		ConnectURL:  e.wsURL("/v1/runner/connect"), Token: config.Secret(e.token), Version: "0.0.1-test", Workspace: ws,
		Boundary:  boundary.None{},
		DiskSpace: plentyOfSpace,
		Adapters:  []agent.Adapter{fakeAdapter{bin: buildFakeAgent(t)}},
		Checker:   &checks.Checker{Exec: checks.OSExec(t.TempDir()), Opts: checks.Options{Poll: 20 * time.Millisecond, NoChecksGrace: 50 * time.Millisecond, MaxErrors: 3}},
		Settle:    400 * time.Millisecond, TermGrace: 600 * time.Millisecond, ShutdownGrace: 10 * time.Second,
		QuietLimit: 300 * time.Millisecond, BackoffMin: 20 * time.Millisecond, BackoffMax: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Logf("the runner ended with %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("the runner did not stop")
		}
	})

	hello := recvWithin(t, e.reports.hellos, 30*time.Second, "the hello of the runner")
	if hello.Version != "0.0.1-test" || len(hello.AgentTypes) != 1 || hello.AgentTypes[0] != "claude" {
		t.Fatalf("hello = %+v", hello)
	}

	e.reports.setConfirmAnswer(true)
	s := e.seedRun(e.runnerID, "starting")
	e.waitReady()
	err = e.hub.StartRun(t.Context(), e.runnerID, engine.RunStart{
		RunID: s.RunID, Lease: 1, Push: true, SessionID: s.SessionID, TaskID: s.TaskID, TaskNumber: s.Number, Branch: fmt.Sprintf("windkraft/%d", s.Number), StepKey: "implement",
		RepositoryURL: "https://github.com/example/shop", DefaultBranch: "main", AgentType: "claude", Model: "sonnet",
		Brief: "mode=ok\n", TimeoutSeconds: 60, Cols: 200, Rows: 50,
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	if got := recvWithin(t, e.reports.started, 30*time.Second, "RunStarted"); got != s.RunID {
		t.Errorf("started = %v", got)
	}
	call := recvWithin(t, e.reports.finished, 60*time.Second, "RunFinished")
	if call.RunID != s.RunID || call.Info.Result == nil || !strings.Contains(*call.Info.Result, "all good") || call.Info.OutputSize == 0 {
		t.Fatalf("RunFinished = %+v", call)
	}
	recorded := e.recording(s.RunID)
	if int64(len(recorded)) != call.Info.OutputSize || !strings.Contains(string(recorded), "agent start mode=ok") {
		t.Errorf("recording of %d bytes does not match the output size %d", len(recorded), call.Info.OutputSize)
	}

	// The runner got the acknowledgment: after a reconnect it lists the run
	// as finished no more. The acknowledgment travels while the first drop
	// happens, so the runner may need a reconnect or two to have seen it.
	var again engine.Hello
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		e.hub.Drop(e.runnerID)
		again = recvWithin(t, e.reports.hellos, 30*time.Second, "the hello after the reconnect")
		if len(again.FinishedRuns) == 0 {
			break
		}
		// The runner sends the finished frame again. Wait until the hub handled it.
		recvWithin(t, e.handled, 30*time.Second, "the repeated finished frame to be handled")
		time.Sleep(200 * time.Millisecond) // Polling with a deadline: the acknowledgment is on its way.
	}
	if len(again.FinishedRuns) != 0 || len(again.LiveRuns) != 0 {
		t.Errorf("hello after the acknowledgment = %+v", again)
	}
	// A frame sent again after the first drop is acknowledged without a second report.
	noRecv(t, e.reports.finished, "a second finished report")
}

func recvWithin[T any](t *testing.T, ch <-chan T, d time.Duration, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(d):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

func (fakeAdapter) TelemetryEnv(endpoint string) []string {
	return agent.Claude{}.TelemetryEnv(endpoint)
}

// A check of a real runner that meets the API limit of GitHub: the wait reaches
// the database and the task, and ends again.
func TestRealRunnerReportsAWaitForTheLimit(t *testing.T) {
	e := newEnvWith(t, 0, func(o *runnerhub.Options) {
		// The runner names real times, so the hub cannot run on the fake clock.
		o.HeartbeatInterval, o.Clock = time.Second, nil
	})
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{
		View: []testutil.GHStep{
			{Stderr: "GraphQL: API rate limit already exceeded for user ID 1", Exit: 1},
			{Stdout: `{"state":"MERGED"}`},
		},
		RateLimit: []testutil.GHStep{{Stdout: `{"resources":{"graphql":{"remaining":0,"reset":1}}}`}},
	}), false)
	// The reset above is over, so LimitMinWait alone sets the length of the wait. It must last several
	// heartbeats and must not depend on how long the runner takes to start.
	r, err := runner.New(runner.Options{
		ConnectURL: e.wsURL("/v1/runner/connect"), Token: config.Secret(e.token), Version: "0.0.1-test", Workspace: ws,
		Boundary:   boundary.None{},
		DiskSpace:  plentyOfSpace,
		Adapters:   []agent.Adapter{fakeAdapter{bin: buildFakeAgent(t)}},
		Checker:    &checks.Checker{Exec: checks.OSExec(t.TempDir()), Opts: checks.Options{Poll: 20 * time.Millisecond, MaxErrors: 3, LimitMinWait: 5 * time.Second}},
		BackoffMin: 20 * time.Millisecond, BackoffMax: 100 * time.Millisecond, ShutdownGrace: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Logf("the runner ended with %v", err)
		}
	})
	recvWithin(t, e.reports.hellos, 30*time.Second, "the hello of the runner")

	s := e.seedRun(e.runnerID, "running")
	check := e.queryID(`INSERT INTO checks (task_id, runner_id, step_key, action, timeout_seconds) VALUES ($1, $2, 'ci', 'wait_for_ci', 60) RETURNING id`, s.TaskID, e.runnerID)
	err = e.hub.StartCheck(t.Context(), e.runnerID, engine.CheckStart{CheckID: check, TaskID: s.TaskID, Action: "wait_for_ci", RepositoryURL: "https://github.com/example/shop", PullRequestURL: "https://github.com/example/shop/pull/1", TimeoutSeconds: 60})
	if err != nil {
		t.Fatalf("StartCheck: %v", err)
	}
	var waited int
	deadline := time.Now().Add(30 * time.Second)
	for waited == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the wait did not reach the database")
		}
		if err := e.pool.QueryRow(t.Context(), "SELECT limit_waited_seconds FROM checks WHERE id = $1", check).Scan(&waited); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got := recvWithin(t, e.reports.checksFinished, 30*time.Second, "CheckFinished"); got.CheckID != check || got.Outcome != "ok" {
		t.Errorf("CheckFinished = %+v", got)
	}
}

// plentyOfSpace keeps the disk of the host out of the test.
func plentyOfSpace(string) (free, total uint64, err error) { return 1 << 40, 1 << 40, nil }
