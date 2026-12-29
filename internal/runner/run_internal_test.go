// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func newTestRun(t *testing.T, limit int64) *run {
	t.Helper()
	u := newRun(uuid.New(), uuid.New(), uuid.New(), 1, limit, slog.New(slog.DiscardHandler))
	if err := u.setDir(filepath.Join(t.TempDir(), "run")); err != nil {
		t.Fatal(err)
	}
	return u
}

func TestAppendOutputLimit(t *testing.T) {
	t.Parallel()
	u := newTestRun(t, 10)
	if err := u.appendOutput([]byte("12345678"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := u.appendOutput([]byte("abc"), time.Now()); err == nil {
		t.Fatal("output above the limit accepted")
	}
	if u.outputSize() != 8 || !u.stopRequested() || u.stopReason() != stopOutput || u.outputFailure() == "" {
		t.Fatalf("size %d, stop %v, failure %q", u.outputSize(), u.stopRequested(), u.outputFailure())
	}
	// Later bytes are dropped and the offsets stay.
	if err := u.appendOutput([]byte("z"), time.Now()); err != nil || u.outputSize() != 8 {
		t.Fatalf("size %d, %v", u.outputSize(), err)
	}
	data, err := os.ReadFile(u.spoolPath())
	if err != nil || string(data) != "12345678" {
		t.Fatalf("spool %q %v", data, err)
	}
}

func TestAppendOutputWriteFailure(t *testing.T) {
	t.Parallel()
	u := newTestRun(t, 1<<20)
	if err := u.appendOutput([]byte("abc"), time.Now()); err != nil {
		t.Fatal(err)
	}
	// A spool that cannot be written: replace it with a read-only handle.
	ro, err := os.Open(u.spoolPath())
	if err != nil {
		t.Fatal(err)
	}
	u.mu.Lock()
	_ = u.spool.Close()
	u.spool = ro
	u.mu.Unlock()

	if err := u.appendOutput([]byte("def"), time.Now()); err == nil {
		t.Fatal("a failed write was not reported")
	}
	if u.outputSize() != 3 || u.stopReason() != stopOutput {
		t.Fatalf("size %d, reason %v: the size must not move and the run must stop", u.outputSize(), u.stopReason())
	}
	if !strings.Contains(u.outputFailure(), "could not be stored") {
		t.Fatalf("failure %q", u.outputFailure())
	}
}

func TestFinishNeverLeavesARunUnreported(t *testing.T) {
	t.Parallel()
	u := newTestRun(t, 1<<20)
	huge := strings.Repeat("\x00", wire.MaxResultSize) // every byte becomes six in JSON
	u.finish(wire.Finished{Result: &huge})
	size, fin, _, _ := u.snapshot()
	if fin == nil || fin.Result != nil || fin.Error == nil || !strings.Contains(*fin.Error, "cannot be sent") {
		t.Fatalf("got %+v", fin)
	}
	if size != 0 {
		t.Fatal("size")
	}
	if _, err := wire.Marshal(fin); err != nil {
		t.Fatalf("the stored frame does not encode: %v", err)
	}
}

func TestHeartbeatIntervalIsClamped(t *testing.T) {
	t.Parallel()
	for in, want := range map[int]time.Duration{-5: time.Second, 0: time.Second, 1: time.Second, 15: 15 * time.Second, 300: 300 * time.Second, 100000: 300 * time.Second} {
		if got := heartbeatInterval(in); got != want {
			t.Errorf("heartbeatInterval(%d) = %v, want %v", in, got, want)
		}
	}
}

func envValue(env []string, name string) (string, int) {
	value, n := "", 0
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, name+"="); ok {
			value, n = v, n+1
		}
	}
	return value, n
}

func TestAgentEnvWithAReadToken(t *testing.T) {
	t.Parallel()
	prep := workspace.Prepared{BriefFile: "/run/brief.md", ResultFile: "/run/result.json"}
	base := []string{
		"PATH=/usr/bin", "TERM=dumb", "WINDKRAFT_RUNNER_TOKEN=secret",
		agent.EnvServerURL + "=https://inherited.example.com", agent.EnvServer + "=https://inherited.example.com", agent.EnvToken + "=wkt_inherited", agent.EnvTokenFile + "=/home/me/personal-token",
		agent.EnvContext + "=personal", agent.EnvNoConfig + "=",
	}
	env := agentEnv(base, claudeAllow, prep, "https://api.example.com", "wkt_run", uuid.Nil)

	for name, want := range map[string]string{
		agent.EnvServerURL: "https://api.example.com", agent.EnvServer: "https://api.example.com", agent.EnvToken: "wkt_run",
		agent.EnvBriefFile: "/run/brief.md", agent.EnvResultFile: "/run/result.json", "TERM": "xterm-256color",
		agent.EnvNoConfig: "1",
	} {
		if got, n := envValue(env, name); got != want || n != 1 {
			t.Errorf("%s = %q (set %d times), want %q once", name, got, n, want)
		}
	}
	for _, name := range []string{agent.EnvTokenFile, agent.EnvContext} {
		if got, n := envValue(env, name); n != 0 {
			t.Errorf("%s = %q, want it dropped", name, got)
		}
	}
	if _, n := envValue(env, "WINDKRAFT_RUNNER_TOKEN"); n != 0 {
		t.Error("a setting of the runner reached the agent")
	}
	if got, _ := envValue(env, "PATH"); got != "/usr/bin" {
		t.Errorf("PATH = %q", got)
	}
}

func TestAgentEnvWithoutAReadTokenSetsNeitherVariable(t *testing.T) {
	t.Parallel()
	prep := workspace.Prepared{BriefFile: "/run/brief.md", ResultFile: "/run/result.json"}
	base := []string{"PATH=/usr/bin", agent.EnvServerURL + "=https://inherited.example.com", agent.EnvServer + "=https://inherited.example.com", agent.EnvToken + "=wkt_inherited", agent.EnvTokenFile + "=/home/me/personal-token", agent.EnvContext + "=personal"}
	env := agentEnv(base, claudeAllow, prep, "https://api.example.com", "", uuid.Nil)

	if got, n := envValue(env, agent.EnvNoConfig); got != "1" || n != 1 {
		t.Errorf("%s = %q (set %d times), want 1 once", agent.EnvNoConfig, got, n)
	}
	for _, name := range []string{agent.EnvServerURL, agent.EnvServer, agent.EnvToken, agent.EnvTokenFile, agent.EnvContext} {
		if got, n := envValue(env, name); n != 0 {
			t.Errorf("%s = %q, want it unset", name, got)
		}
	}
	if got, n := envValue(env, agent.EnvBriefFile); got != "/run/brief.md" || n != 1 {
		t.Errorf("brief file = %q (%d)", got, n)
	}
}

func newTurnRunner(t *testing.T) (*Runner, *workspace.Workspace) {
	t.Helper()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return newWithoutBox(t, Options{Workspace: ws}), ws
}

func newTurnDir(t *testing.T, ws *workspace.Workspace) (initiativeID, runID uuid.UUID, dir string) {
	t.Helper()
	initiativeID, runID = uuid.New(), uuid.New()
	p, err := ws.PrepareScratch(initiativeID, runID, "brief")
	if err != nil {
		t.Fatal(err)
	}
	return initiativeID, runID, p.RunDir
}

func TestAnAcknowledgedTurnIsForgotten(t *testing.T) {
	t.Parallel()
	r, ws := newTurnRunner(t)
	for range 3 {
		initiativeID, runID, dir := newTurnDir(t, ws)
		u := newRun(runID, uuid.Nil, uuid.New(), 0, 1<<20, r.log)
		u.initiativeID = initiativeID
		if err := u.setDir(dir); err != nil {
			t.Fatal(err)
		}
		u.finish(wire.Finished{})
		r.runs[runID] = u

		r.handleAck(&wire.FinishedAck{RunID: runID})
	}
	if n := len(r.runs); n != 0 {
		t.Errorf("%d turns stay in memory", n)
	}
}

func TestAnAcknowledgedTurnLeftOnDiskIsRemovedAtStart(t *testing.T) {
	t.Parallel()
	r, ws := newTurnRunner(t)
	_, _, dir := newTurnDir(t, ws)
	if err := os.WriteFile(filepath.Join(dir, ackedName), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	r.recoverRuns(t.Context())

	if n := len(r.runs); n != 0 {
		t.Errorf("%d turns in memory", n)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the directory of the turn stays: %v", err)
	}
}

// boxedHost is a host whose agents run in a box, without one being built.
type boxedHost struct{ boundary.None }

func (boxedHost) Boxed() bool { return true }

func TestOnlyARunnerWithoutABoxWarnsOfLongTemporaryFolders(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("no agent starts on Windows")
	}
	for name, c := range map[string]struct {
		box  boundary.Boundary
		want int
	}{
		"box":    {boxedHost{}, 0},
		"no box": {boundary.None{}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ws, err := workspace.New(filepath.Join(t.TempDir(), strings.Repeat("w", maxTempDirLen)))
			if err != nil {
				t.Fatal(err)
			}
			var log bytes.Buffer
			r, err := New(Options{Logger: slog.New(slog.NewTextHandler(&log, nil)), Workspace: ws, Boundary: c.box})
			if err != nil {
				t.Fatal(err)
			}
			r.warnLongTempDir()
			if n := strings.Count(log.String(), "long paths"); n != c.want {
				t.Errorf("warned %d times, want %d:\n%s", n, c.want, log.String())
			}
		})
	}
}

func TestCodexHomeIgnoresRunEnvironment(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"default", "custom", "named"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			w, err := workspace.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			home, added := t.TempDir(), t.TempDir()
			base := []string{"HOME=" + home}
			dir := filepath.Join(home, ".codex")
			var adapter agent.Codex
			if kind != "default" {
				dir = t.TempDir()
				base = append(base, "CODEX_HOME="+dir)
			}
			if kind == "named" {
				dir = t.TempDir()
				adapter.Dir = dir
			}
			w.Environ = func() []string { return base }
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"auth_mode":"chatgpt"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			r := &Runner{o: Options{Workspace: w}, log: slog.New(slog.DiscardHandler)}
			prep := workspace.Prepared{Worktree: home, EnvFileVar: "CODEX_HOME", EnvFile: added}
			start := &wire.Start{AgentType: "codex", RunID: uuid.New(), ReadToken: "synthetic"}
			box := &runBox{sandbox: boundary.None{}, realHome: home, taskHome: t.TempDir()}
			command := agent.Command{Path: "codex"}
			boxed, closeBox, _, err := r.agentCommand(t.Context(), newTestRun(t, 10), start, adapter, prep, box, command, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer closeBox()
			if agent.CodexHome(boxed.Env) != dir {
				t.Fatal("run environment redirected the boxed command")
			}

			var cred launchCredential
			cmd, done, _, err := r.agentCommand(t.Context(), newTestRun(t, 10), start, adapter, prep, nil, command, &cred)
			if err != nil {
				t.Fatal(err)
			}
			defer done()
			local := agent.CodexHome(cmd.Env)
			if !cred.incomplete || local == added || local == dir {
				t.Fatal("command did not check a private copy of the runner login")
			}
			if _, err := os.Stat(filepath.Join(local, "auth.json")); err != nil {
				t.Fatal(err)
			}
			if entries, err := os.ReadDir(added); err != nil || len(entries) != 0 {
				t.Fatal("run environment redirected login preparation")
			}
		})
	}
}

func TestFallbackKeepsFirstUsageFlag(t *testing.T) {
	t.Parallel()
	u := newTestRun(t, 10)
	if !u.markStartedOnce(false) || u.markStartedOnce(true) {
		t.Fatal("only the first launch should announce the start")
	}
	if report := u.report(); report.UsageEnabled == nil || *report.UsageEnabled {
		t.Fatal("reconnect lost the disabled flag from the first launch")
	}
}
