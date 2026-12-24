// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package agent_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

// realProgram looks for a program on the PATH and skips the test when it is not there or in short mode.
// It turns the self-update of agy off for the rest of the test, so the program stays at the pinned
// version and the test cannot run in parallel.
func realProgram(t *testing.T, name string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("short mode")
	}
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s is not on PATH", name)
	}
	t.Setenv(agent.EnvAgyNoUpdate, agent.AgyNoUpdateValue)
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

// startEnv is an environment with the given, empty HOME and no API key.
func startEnv(home string) []string {
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "CODEX_HOME=" + filepath.Join(home, ".codex"), "TERM=xterm-256color", agent.EnvAgyNoUpdate + "=" + agent.AgyNoUpdateValue}
}

// TestRealAntigravityTakesTheOptions starts the real agy without a sign-in and reads until it
// asks for the login: it takes the options of the adapter up to there. It does not wait for the
// end of the run, which comes after 60 seconds and is recorded as headless-signed-out.
func TestRealAntigravityTakesTheOptions(t *testing.T) {
	path := realProgram(t, "agy")
	a := agent.Antigravity{Binary: path}
	realVersion(t, path, a)
	command, err := a.HeadlessCommand(agent.Spec{Model: "test-model", Thinking: "low", AddDirs: []string{t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, path, command.Args...) //nolint:gosec // the program of the test
	c.Dir = t.TempDir()
	c.Env = startEnv(t.TempDir())
	c.WaitDelay = time.Second
	stderr, w := io.Pipe()
	c.Stderr = w
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = c.Wait()
		_ = w.Close()
	}()
	var seen strings.Builder
	asked := false
	for lines := bufio.NewScanner(stderr); !asked && lines.Scan(); {
		seen.WriteString(lines.Text() + "\n")
		asked = strings.Contains(lines.Text(), "Authentication required")
	}
	cancel()
	_ = stderr.Close()
	<-ended
	if !asked {
		t.Fatalf("agy did not ask for a login:\n%s", seen.String())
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

// TestRealAntigravityFindsItsLoginInTheBox gives the real agy a home that holds only the files
// BoxFiles names, copied from a host with a made-up login. agy must find that login: it then
// says that it cannot use the saved credentials, not only that nobody is signed in.
func TestRealAntigravityFindsItsLoginInTheBox(t *testing.T) {
	path := realProgram(t, "agy")
	a := agent.Antigravity{Binary: path}
	realVersion(t, path, a)
	const login = `{"token":{"access_token":"fake","token_type":"Bearer","refresh_token":"fake","expiry":"2020-01-01T00:00:00Z"},"auth_method":"consumer"}`
	for name, host := range map[string]map[string]string{
		"unified":  {"antigravity-oauth-token-unified": login, "antigravity-oauth-token-unified-session": ""},
		"old name": {"antigravity-oauth-token": login},
	} {
		t.Run(name, func(t *testing.T) {
			hostHome, boxHome := t.TempDir(), t.TempDir()
			put := func(file, data string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(data), 0o600); err != nil { //nolint:gosec // a file of the test
					t.Fatal(err)
				}
			}
			for file, data := range host {
				put(filepath.Join(hostHome, ".gemini", "antigravity-cli", file), data)
			}
			files := a.BoxFiles(hostHome, func(string) string { return "" })
			for _, file := range slices.Concat(files.Login, files.Copy) {
				data, err := os.ReadFile(file) //nolint:gosec // a file of the test
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				put(filepath.Join(boxHome, strings.TrimPrefix(file, hostHome)), string(data))
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			c := exec.CommandContext(ctx, path, "login", "--status") //nolint:gosec // the program of the test
			// A box has no session bus of the host. With one, agy asks the keyring first and,
			// without a secret service there, does not read the new token file. An empty
			// runtime directory keeps agy from the bus below /run/user.
			c.Env = append(startEnv(boxHome), "XDG_RUNTIME_DIR="+t.TempDir())
			out, _ := c.CombinedOutput() // it fails: the login is made up
			if !strings.Contains(string(out), "saved credentials") {
				t.Fatalf("agy finds no login in the box: %s", out)
			}
		})
	}
}
