// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package agent_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

// agy replaces its own file with a newer release unless this variable is exactly "true": "1"
// does not work. Every start of the real agy sets it, so the program stays at the pinned version.
const (
	agyNoUpdateName  = "AGY_CLI_DISABLE_AUTO_UPDATE"
	agyNoUpdateValue = "true"
)

// realProgram looks for a program on the PATH and skips the test when it is not there or in short mode.
// It turns the self-update of agy off for the rest of the test, so the test cannot run in parallel.
func realProgram(t *testing.T, name string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("short mode")
	}
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s is not on PATH", name)
	}
	t.Setenv(agyNoUpdateName, agyNoUpdateValue)
	return path
}

// realVersion fails the test when the program is not the version the adapter was verified with:
// a new version may draw other screens or take other options.
func realVersion(t *testing.T, path string, a agent.Versioned) {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), path, "--version").CombinedOutput() //nolint:gosec // the program of the test
	if err != nil {
		t.Fatalf("--version: %v: %s", err, out)
	}
	if !strings.Contains(string(out), a.VerifiedVersion()) {
		t.Fatalf("version %q, the adapter was verified with %s: record the fixtures again and update the adapter", strings.TrimSpace(string(out)), a.VerifiedVersion())
	}
}

// startEnv is the environment of startReal: an empty HOME and no API key.
func startEnv(home string) []string {
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "CODEX_HOME=" + filepath.Join(home, ".codex"), "TERM=xterm-256color", agyNoUpdateName + "=" + agyNoUpdateValue}
}

// startReal starts the command of an adapter in a pseudo terminal with an empty HOME and no
// API key, so that no model is called, and collects the output for the given time.
func startReal(t *testing.T, a agent.Adapter, path string, window time.Duration) []byte {
	t.Helper()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd, err := a.Command(agent.Spec{Model: "test-model"})
	if err != nil {
		t.Fatal(err)
	}
	c := exec.CommandContext(t.Context(), path, cmd.Args...) //nolint:gosec // the program of the test
	c.Dir = t.TempDir()
	c.Env = startEnv(home)
	f, err := pty.StartWithSize(c, &pty.Winsize{Rows: 50, Cols: 200})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var out bytes.Buffer
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := f.Read(buf)
			mu.Lock()
			out.Write(buf[:n])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	time.Sleep(window)
	_ = c.Process.Kill()
	_ = c.Wait()
	_ = f.Close()
	mu.Lock()
	defer mu.Unlock()
	return bytes.Clone(out.Bytes())
}

// TestRealCodexStartup starts the real Codex and checks that it takes the options of the
// adapter, answers `--version` with the verified version and is no usage limit. It needs no
// login and calls no model.
func TestRealCodexStartup(t *testing.T) {
	path := realProgram(t, "codex")
	a := agent.Codex{Binary: path}
	realVersion(t, path, a)
	screen := startReal(t, a, path, 6*time.Second)
	if bytes.Contains(bytes.ToLower(screen), []byte("unexpected argument")) {
		t.Fatalf("Codex refused an option of the adapter:\n%s", screen)
	}
	if got := a.Startup(screen); got.Working {
		t.Fatalf("Startup = %+v on an empty HOME", got)
	}
	if limit := a.DetectUsageLimit(screen, time.Now()); limit.Hit {
		t.Fatalf("DetectUsageLimit = %+v on an empty HOME", limit)
	}
}

// TestRealAntigravityStartup starts the real agy and checks that, without a sign-in, the start
// is blocked on the sign-in screen and the options of the adapter are known to the program.
func TestRealAntigravityStartup(t *testing.T) {
	path := realProgram(t, "agy")
	a := agent.Antigravity{Binary: path}
	realVersion(t, path, a)
	screen := startReal(t, a, path, 6*time.Second)
	if bytes.Contains(bytes.ToLower(screen), []byte("unexpected argument")) || bytes.Contains(bytes.ToLower(screen), []byte("flag provided but not defined")) {
		t.Fatalf("agy refused an option of the adapter:\n%s", screen)
	}
	got := a.Startup(screen)
	if got.Blocked == "" || got.Working {
		t.Fatalf("Startup = %+v, want a start blocked at the sign-in; the screen:\n%s", got, screen)
	}
}

// runRealHeadless starts the headless command of an adapter the way the runner does:
// standard input closed, pipes for the output. It returns what the program printed and
// its exit code, and kills it after the window.
func runRealHeadless(t *testing.T, a agent.Headless, path string, spec agent.Spec, env []string, window time.Duration) (stdout, stderr string, code int) {
	t.Helper()
	command, err := a.HeadlessCommand(spec)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), window)
	defer cancel()
	c := exec.CommandContext(ctx, path, command.Args...) //nolint:gosec // the program of the test
	c.Dir = t.TempDir()
	c.Env = env
	var out, errOut bytes.Buffer
	c.Stdout, c.Stderr = &out, &errOut
	err = c.Run()
	if ctx.Err() != nil {
		t.Fatalf("the program did not end within %s:\nstdout:\n%s\nstderr:\n%s", window, out.String(), errOut.String())
	}
	code = 0
	if exit := (&exec.ExitError{}); errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), errOut.String(), code
}

// TestRealCodexHeadlessSignedOut starts the real Codex without a terminal and without a sign-in:
// it must end by itself with an error and print no event, so a missing sign-in never hangs a run.
func TestRealCodexHeadlessSignedOut(t *testing.T) {
	path := realProgram(t, "codex")
	a := agent.Codex{Binary: path}
	realVersion(t, path, a)
	home := t.TempDir()
	codexHome := filepath.Join(home, ".codex")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "CODEX_HOME=" + codexHome}
	stdout, stderr, code := runRealHeadless(t, a, path, agent.Spec{Model: "test-model"}, env, 60*time.Second)
	if code == 0 || !strings.Contains(stderr, "Not logged in") {
		t.Fatalf("exit code %d, want an error that says Codex is not logged in:\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	for line := range strings.SplitSeq(stdout, "\n") {
		if e := a.ReadEvent([]byte(line), time.Now()); e.Final || e.SessionID != "" {
			t.Fatalf("a signed-out run printed the event %q", line)
		}
	}
}

// TestRealCodexHeadlessRun runs one tiny turn of the real Codex on a host that is signed in
// and reads the session ID, the usage and the end of the turn from its stream. It skips on a host
// that is not signed in. It calls a model once.
func TestRealCodexHeadlessRun(t *testing.T) {
	path := realProgram(t, "codex")
	a := agent.Codex{Binary: path}
	realVersion(t, path, a)
	if err := exec.CommandContext(t.Context(), path, "login", "status").Run(); err != nil { //nolint:gosec // the program of the test
		t.Skip("codex is not signed in on this host")
	}
	model := os.Getenv("WINDKRAFT_REAL_CODEX_MODEL")
	if model == "" {
		t.Skip("set WINDKRAFT_REAL_CODEX_MODEL to a model of the subscription")
	}
	stdout, stderr, code := runRealHeadless(t, a, path, agent.Spec{Model: model}, os.Environ(), 5*time.Minute)
	if code != 0 {
		t.Fatalf("exit code %d:\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	var session string
	var final, usage bool
	for line := range strings.SplitSeq(stdout, "\n") {
		e := a.ReadEvent([]byte(line), time.Now())
		if e.SessionID != "" {
			session = e.SessionID
		}
		final = final || e.Final
		usage = usage || len(e.Usage) > 0
	}
	if session == "" || !final || !usage || !a.ResumeWith(session) {
		t.Fatalf("session %q, final %v, usage %v in:\n%s", session, final, usage, stdout)
	}
}

// TestRealAntigravityHeadlessRun runs one tiny turn of the real agy on a host that is signed in
// and checks that it ends with a result that is no error and holds no denied action. It skips
// on a host that is not signed in: a signed-out agy prints an ERROR result and waits 60 seconds
// for a login first. It calls a model once.
func TestRealAntigravityHeadlessRun(t *testing.T) {
	path := realProgram(t, "agy")
	a := agent.Antigravity{Binary: path}
	realVersion(t, path, a)
	model := os.Getenv("WINDKRAFT_REAL_ANTIGRAVITY_MODEL")
	if model == "" {
		t.Skip("set WINDKRAFT_REAL_ANTIGRAVITY_MODEL to a model of the subscription, on a host that is signed in to agy")
	}
	stdout, stderr, code := runRealHeadless(t, a, path, agent.Spec{Model: model}, os.Environ(), 5*time.Minute)
	if code != 0 {
		t.Fatalf("exit code %d:\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	var final bool
	for line := range strings.SplitSeq(stdout, "\n") {
		e := a.ReadEvent([]byte(line), time.Now())
		if e.Failure != "" {
			t.Fatalf("the run failed: %s\n%s", e.Failure, stdout)
		}
		final = final || e.Final
	}
	if !final {
		t.Fatalf("no result in:\n%s", stdout)
	}
}
