// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package agent_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

const (
	realStartLimit = 45 * time.Second // below the start-up window of the runner, 60 s
	realQuiet      = 300 * time.Millisecond
	realSettle     = 3 * time.Second
)

var escapes = regexp.MustCompile(`\x1b\[[0-9;?<>=]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][A-Za-z0-9]|\x1b.`)

// TestRealClaudeStartup starts the real Claude Code and checks that a start ends one of three
// ways within the limit: the session works, a known dialog gets its answer, or the start is
// blocked. A new version of Claude Code that draws other screens fails here, with the screen.
// It needs no login and calls no model: no API key reaches the program.
func TestRealClaudeStartup(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	path, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("claude is not on PATH")
	}
	if out, err := exec.CommandContext(t.Context(), path, "--version").CombinedOutput(); err == nil { //nolint:gosec // the program of the test
		t.Logf("claude --version: %s", strings.TrimSpace(string(out)))
	}

	tests := []struct {
		name    string
		config  string // the content of .claude.json, "" for a fresh config
		dialogs []string
	}{
		{"fresh config", "", []string{"theme"}},
		{"onboarding done", `{"hasCompletedOnboarding":true,"theme":"dark"}`, []string{"workspace trust", "bypass permissions"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			if tt.config != "" {
				if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(tt.config), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			dialogs, end, screen := startRealClaude(t, path, home, home)
			t.Logf("dialogs seen: %v, end: %s", dialogs, end)
			// Only a machine whose CLI finds a login (the keychain of macOS) ends in a session that holds.
			if !slices.Equal(dialogs, tt.dialogs) || (end != "blocked: not logged in" && end != "working") {
				t.Fatalf("dialogs %v, end %q, want dialogs %v and a missing login; the last screen:\n%s", dialogs, end, tt.dialogs, screen)
			}
		})
	}
}

// startRealClaude starts Claude Code in a pseudo terminal the way the runner does: it answers
// each known dialog once after a quiet moment and stops on a working session or on a blocked
// screen that stays. It returns the dialogs seen, how the start ended and the last screen.
func startRealClaude(t *testing.T, binary, home, config string) (dialogs []string, end, screen string) {
	t.Helper()
	cmdline, err := agent.Claude{Binary: binary}.Command(agent.Spec{Model: "sonnet", SessionID: uuid.NewString()})
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(home, "work")
	if err := os.Mkdir(work, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), cmdline.Path, cmdline.Args...) //nolint:gosec // the program of the test
	cmd.Dir = work
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"TERM=xterm-256color",
		"HOME=" + home,
		"CLAUDE_CONFIG_DIR=" + config,
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
	}
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 50, Cols: 200})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // the process group
		_ = ptmx.Close()
		_ = cmd.Wait()
	})

	var (
		mu   sync.Mutex
		buf  bytes.Buffer
		last = time.Now()
	)
	go func() {
		chunk := make([]byte, 32<<10)
		for {
			n, err := ptmx.Read(chunk)
			if n > 0 {
				mu.Lock()
				buf.Write(chunk[:n])
				last = time.Now()
				mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	snapshot := func() ([]byte, time.Time) {
		mu.Lock()
		defer mu.Unlock()
		return bytes.Clone(buf.Bytes()), last
	}

	began := time.Now()
	answered := map[string]bool{}
	var blocked string
	var blockedSince, workingSince time.Time
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for now := range tick.C {
		raw, lastWrite := snapshot()
		screen = lastScreen(raw)
		if now.Sub(began) > realStartLimit {
			t.Fatalf("no end within %s, dialogs seen %v; the last screen:\n%s", realStartLimit, dialogs, screen)
		}
		st := agent.Claude{}.Startup(raw)
		switch {
		case st.Working:
			// Like the runner: the mode line shows before the footer of a missing login, so
			// a session counts only when it keeps working for the settle time.
			if workingSince.IsZero() {
				workingSince = now
			}
			if now.Sub(workingSince) >= realSettle {
				return dialogs, "working", screen
			}
		case st.Dialog != "":
			blocked, workingSince = "", time.Time{}
			if answered[st.Dialog] || now.Sub(lastWrite) < realQuiet {
				continue
			}
			answered[st.Dialog] = true
			dialogs = append(dialogs, st.Dialog)
			go func() {
				for _, k := range st.Keys {
					time.Sleep(k.Pause)
					_, _ = ptmx.Write(k.Keys)
				}
			}()
		case st.Blocked != "":
			workingSince = time.Time{}
			if st.Blocked != blocked {
				blocked, blockedSince = st.Blocked, now
			}
			if now.Sub(blockedSince) >= realSettle {
				if strings.Contains(st.Blocked, "not logged in") {
					return dialogs, "blocked: not logged in", screen
				}
				return dialogs, "blocked: " + st.Blocked, screen
			}
		default:
			blocked = ""
		}
	}
	return dialogs, "", screen
}

// lastScreen is the output without escape sequences, for the message of a failure.
func lastScreen(raw []byte) string {
	text := escapes.ReplaceAllString(string(raw), " ")
	text = strings.ReplaceAll(text, "\r", "")
	var rows []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			rows = append(rows, line)
		}
	}
	if len(rows) > 25 {
		rows = rows[len(rows)-25:]
	}
	return strings.Join(rows, "\n")
}
