// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func TestPrepareConvertsTheWorktreeOfAnEarlierReleaseAndKeepsItsWork(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	taskID := uuid.New()
	old, worktree, head := oldLayout(t, h, ws, taskID)
	// The converted worktree has the hooks of the repository.
	if err := os.MkdirAll(filepath.Join(worktree, "hooks", "git"), 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "ran")
	if err := os.WriteFile(filepath.Join(old, "hooks", "reference-transaction"), []byte("#!/bin/sh\necho ran >>'"+marker+"'\n"), 0o700); err != nil { //nolint:gosec // a hook must run to fail the test
		t.Fatal(err)
	}

	next := input(taskID, 12)
	next.BranchPushed = false
	p2, err := ws.Prepare(context.Background(), next)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(filepath.Join(p2.Worktree, ".git")); err != nil || !st.IsDir() {
		t.Fatalf("the worktree is no clone of its own: %v", err)
	}
	if got := h.git(t, p2.Worktree, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD = %q, want %q", got, head)
	}
	if status := h.git(t, p2.Worktree, "status", "--porcelain"); !strings.Contains(status, "README.md") || strings.Contains(status, "work.txt") {
		t.Errorf("status = %q", status)
	}
	if got := hooksPath(t, h, p2.Worktree); got != "hooks/git" {
		t.Errorf("core.hooksPath = %q, want hooks/git", got)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("the shared clone is still there: %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a hook of the shared clone ran")
	}
	if err := push(context.Background(), ws, taskID, 12); err != nil {
		t.Fatal(err)
	}
	if got := h.git(t, h.remote, "rev-parse", "refs/heads/windkraft/12"); got != head {
		t.Errorf("remote = %q, want %q", got, head)
	}
}

// oldLayout puts a task in place as an earlier release left it: a shared bare
// clone and a worktree of it with a commit that is not pushed and a changed file.
func oldLayout(t *testing.T, h *host, ws *workspace.Workspace, taskID uuid.UUID) (old, worktree, head string) {
	t.Helper()
	p, err := ws.Prepare(context.Background(), input(taskID, 12))
	if err != nil {
		t.Fatal(err)
	}
	old = filepath.Join(ws.Root(), "repos", filepath.Base(p.Mirror))
	h.git(t, ws.Root(), "init", "--quiet", "--bare", old)
	h.git(t, old, "remote", "add", "origin", repoURL)
	h.git(t, old, "fetch", "--quiet", "origin")
	// A clone may name the default branch of its remote, as a symbolic ref.
	h.git(t, old, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	for _, dir := range []string{p.Worktree, filepath.Join(ws.Root(), "mirrors")} {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	h.git(t, old, "worktree", "add", "--quiet", "--no-track", "-b", "windkraft/12", p.Worktree, "origin/main")
	write(t, filepath.Join(p.Worktree, "work.txt"), "committed, not pushed\n")
	h.git(t, p.Worktree, "add", "work.txt")
	h.git(t, p.Worktree, "commit", "--quiet", "-m", "feat: not pushed")
	head = h.git(t, p.Worktree, "rev-parse", "HEAD")
	write(t, filepath.Join(p.Worktree, "README.md"), "changed, not committed\n")
	return old, p.Worktree, head
}

// Right after an upgrade the runner finishes what a run left: there is no mirror
// yet and the worktree still belongs to the shared clone.
func TestAnOldWorktreeIsPushedAndReadWithoutARunFirst(t *testing.T) {
	t.Parallel()
	for name, first := range map[string]func(*workspace.Workspace, uuid.UUID) error{
		"push": func(ws *workspace.Workspace, id uuid.UUID) error { return push(context.Background(), ws, id, 12) },
		"unpushed": func(ws *workspace.Workspace, id uuid.UUID) error {
			unpushed, err := ws.Unpushed(context.Background(), id, "windkraft/12", "main")
			if err == nil && !unpushed {
				t.Error("unpushed = false")
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHost(t)
			ws := h.workspace(t)
			taskID := uuid.New()
			_, worktree, head := oldLayout(t, h, ws, taskID)
			if err := first(ws, taskID); err != nil {
				t.Fatal(err)
			}
			if got := h.git(t, worktree, "rev-parse", "HEAD"); got != head {
				t.Errorf("HEAD = %q, want %q", got, head)
			}
		})
	}
}

func TestAnOldCloneThatNamesAnotherRepositoryIsNotPushed(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	taskID := uuid.New()
	old, _, _ := oldLayout(t, h, ws, taskID)
	h.git(t, old, "remote", "set-url", "origin", "https://github.com/example/other")
	if err := push(context.Background(), ws, taskID, 12); err == nil || !strings.Contains(err.Error(), "does not name the repository") {
		t.Errorf("push = %v", err)
	}
}

func TestAStoppedConversionLosesNoWork(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	taskID := uuid.New()
	_, worktree, head := oldLayout(t, h, ws, taskID)
	// Stopped after the .git file was moved aside.
	if err := os.Rename(filepath.Join(worktree, ".git"), filepath.Join(worktree, ".git-old")); err != nil {
		t.Fatal(err)
	}
	next := input(taskID, 12)
	next.BranchPushed = false
	p, err := ws.Prepare(context.Background(), next)
	if err != nil {
		t.Fatal(err)
	}
	if got := h.git(t, p.Worktree, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD = %q, want %q", got, head)
	}
}

// git names a worktree by its real path, also where the work directory is
// reached through a link.
func TestAnOldWorktreeIsConvertedWhereTheWorkDirectoryIsALink(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	if err := os.Mkdir(filepath.Join(dir, "work"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("work", link); err != nil {
		t.Skipf("no links on this system: %v", err)
	}
	ws := h.workspaceAt(t, link)
	taskID := uuid.New()
	_, worktree, head := oldLayout(t, h, ws, taskID)
	if err := push(context.Background(), ws, taskID, 12); err != nil {
		t.Fatal(err)
	}
	if got := h.git(t, worktree, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD = %q, want %q", got, head)
	}
}
