// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package workspace_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// refuseWIP is a commit-msg hook that refuses a message that starts with "wip".
const refuseWIP = "#!/bin/sh\nif grep -q '^wip' \"$1\"; then echo 'no wip commits' >&2; exit 1; fi\n"

// pushHooks commits executable files to hooks/git on the default branch.
func pushHooks(t *testing.T, h *host, hooks map[string]string) {
	t.Helper()
	seed := filepath.Join(t.TempDir(), "seed")
	h.git(t, t.TempDir(), "clone", "--quiet", h.remote, seed)
	dir := filepath.Join(seed, "hooks", "git")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, script := range hooks {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil { //nolint:gosec // git runs only an executable hook
			t.Fatal(err)
		}
	}
	h.git(t, seed, "add", "hooks")
	h.git(t, seed, "commit", "--quiet", "-m", "chore: add hooks")
	h.git(t, seed, "push", "--quiet", "origin", "HEAD:main")
}

// hooksPath is every value of core.hooksPath in the configuration of a clone,
// joined by commas. It is empty when the key is not set.
func hooksPath(t *testing.T, h *host, worktree string) string {
	t.Helper()
	var values []string
	for line := range strings.Lines(h.git(t, worktree, "config", "--local", "--list")) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "core.hookspath="); ok {
			values = append(values, v)
		}
	}
	return strings.Join(values, ",")
}

func prepare(t *testing.T, ws *workspace.Workspace, taskID uuid.UUID) workspace.Prepared {
	t.Helper()
	p, err := ws.Prepare(context.Background(), input(taskID, 12))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestACommitTheHookOfTheRepositoryRefusesFails(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	pushHooks(t, h, map[string]string{"commit-msg": refuseWIP})
	p := prepare(t, h.workspace(t), uuid.New())

	// Run directly: h.git ends the test on an error.
	cmd := exec.CommandContext(context.Background(), "git", "commit", "--quiet", "--allow-empty", "-m", "wip")
	cmd.Dir, cmd.Env = p.Worktree, append(os.Environ(), h.env...)
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || !strings.Contains(string(out), "no wip commits") {
		t.Fatalf("commit the hook refuses = %v, %q", err, out)
	}
	h.git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
}

func TestWithoutHooksInTheRepositoryTheConfigurationStays(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	taskID := uuid.New()
	p := prepare(t, ws, taskID)
	if got := hooksPath(t, h, p.Worktree); got != "" {
		t.Fatalf("core.hooksPath = %q, want it unset", got)
	}
	h.git(t, p.Worktree, "config", "--local", "core.hooksPath", "tools/hooks")
	prepare(t, ws, taskID)
	if got := hooksPath(t, h, p.Worktree); got != "tools/hooks" {
		t.Errorf("core.hooksPath = %q, want the value set before", got)
	}
}

func TestEveryPrepareSetsTheHooksPathAgain(t *testing.T) {
	t.Parallel()
	tests := map[string][][]string{
		"unset":      {{"--unset", "core.hooksPath"}},
		"two values": {{"--replace-all", "core.hooksPath", "a"}, {"--add", "core.hooksPath", "b"}},
	}
	for name, changes := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHost(t)
			pushHooks(t, h, map[string]string{"commit-msg": refuseWIP})
			ws := h.workspace(t)
			taskID := uuid.New()
			p := prepare(t, ws, taskID)
			for _, change := range changes {
				h.git(t, p.Worktree, append([]string{"config", "--local"}, change...)...)
			}
			prepare(t, ws, taskID)
			if got := hooksPath(t, h, p.Worktree); got != "hooks/git" {
				t.Errorf("core.hooksPath = %q, want hooks/git once", got)
			}
		})
	}
}

func TestAnExistingCloneGetsTheHooksPathWhenTheDirectoryArrives(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	taskID := uuid.New()
	p := prepare(t, ws, taskID)
	pushHooks(t, h, map[string]string{"commit-msg": refuseWIP})
	prepare(t, ws, taskID)
	if got := hooksPath(t, h, p.Worktree); got != "hooks/git" {
		t.Errorf("core.hooksPath = %q, want hooks/git", got)
	}
}

func TestTheGitCallsOfTheRunnerRunNoHookWithoutABox(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	marker := filepath.Join(t.TempDir(), "ran")
	script := "#!/bin/sh\necho \"$0\" >>'" + marker + "'\n"
	pushHooks(t, h, map[string]string{"post-checkout": script, "reference-transaction": script})
	ws := h.workspace(t)
	taskID := uuid.New()
	p := prepare(t, ws, taskID)
	tip := pushMain(t, h, "later.txt", "later\n")
	prepare(t, ws, taskID)
	if got := h.git(t, p.Worktree, "rev-parse", "HEAD"); strings.TrimSpace(got) != strings.TrimSpace(tip) {
		t.Fatalf("HEAD = %q, want the new default branch %q", got, tip)
	}
	if ran, err := os.ReadFile(marker); !os.IsNotExist(err) { //nolint:gosec // a file of this test
		t.Fatalf("a hook ran for a git call of the runner: %q %v", ran, err)
	}
	// The control: the same hooks run for git that is not the runner's.
	h.git(t, p.Worktree, "checkout", "--quiet", "-b", "control")
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the hooks of the test do not run at all: %v", err)
	}
}
