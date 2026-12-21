// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package agent_test

import (
	"bytes"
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

// realProgram looks for a program on the PATH and skips the test when it is not there or in short mode.
func realProgram(t *testing.T, name string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("short mode")
	}
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s is not on PATH", name)
	}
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
	c.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "CODEX_HOME=" + filepath.Join(home, ".codex"), "TERM=xterm-256color"}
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
