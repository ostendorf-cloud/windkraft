// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func TestPushReturnsTheCommitAndDoesNotRepeatAPushThatIsDone(t *testing.T) {
	remote := testutil.GitRemote(t, "example", "shop")
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	taskID := uuid.New()
	p, err := ws.Prepare(ctx, input(taskID, 8))
	if err != nil {
		t.Fatal(err)
	}
	start, err := ws.Head(ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := ws.NewCommits(ctx, taskID, branchOf(8), "main", start); err != nil || n != 0 {
		t.Fatalf("commits before the work: %d, %v", n, err)
	}
	testutil.Git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
	head := strings.TrimSpace(testutil.Git(t, p.Worktree, "rev-parse", "HEAD"))
	if n, err := ws.NewCommits(ctx, taskID, branchOf(8), "main", start); err != nil || n != 1 {
		t.Fatalf("commits after the work: %d, %v", n, err)
	}
	// The agent writes its clone: a default branch moved there hides nothing.
	before := strings.TrimSpace(testutil.Git(t, p.Worktree, "rev-parse", "refs/remotes/origin/main"))
	testutil.Git(t, p.Worktree, "update-ref", "refs/remotes/origin/main", "HEAD")
	if n, err := ws.NewCommits(ctx, taskID, branchOf(8), "main", start); err != nil || n != 1 {
		t.Fatalf("commits with a moved default branch in the clone: %d, %v", n, err)
	}
	testutil.Git(t, p.Worktree, "update-ref", "refs/remotes/origin/main", before)
	if _, err := ws.NewCommits(ctx, taskID, branchOf(8), "main", "--output=x"); err == nil {
		t.Error("a start commit that looks like an option")
	}
	got, err := ws.Push(ctx, taskID, branchOf(8), "main", nil, nil)
	if err != nil || !got {
		t.Fatalf("Push() = %v, %v", got, err)
	}
	if remoteHead := strings.TrimSpace(testutil.Git(t, remote, "rev-parse", "windkraft/8")); remoteHead != head {
		t.Fatalf("remote has %q", remoteHead)
	}

	// A second push has nothing to send. A hook that fails every push shows that none ran.
	hook := filepath.Join(remote, "hooks", "pre-receive")
	if err := os.MkdirAll(filepath.Dir(hook), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil { //nolint:gosec // a hook of a test must be executable
		t.Fatal(err)
	}
	if got, err := ws.Push(ctx, taskID, branchOf(8), "main", nil, nil); err != nil || !got {
		t.Fatalf("second Push() = %v, %v", got, err)
	}
}

func TestPushThatFailedButArrivedCounts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test uses a shell hook")
	}
	remote := testutil.GitRemote(t, "example", "shop")
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	taskID := uuid.New()
	p, err := ws.Prepare(ctx, input(taskID, 9))
	if err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
	head := strings.TrimSpace(testutil.Git(t, p.Worktree, "rev-parse", "HEAD"))

	// The hook of the mirror, from which the runner pushes, puts the branch on the remote and then
	// fails the push, as a push does whose answer is lost on the way.
	gitDir := filepath.Join(ws.Root(), "mirrors", "example__shop")
	hook := filepath.Join(gitDir, "hooks", "pre-push")
	script := "#!/bin/sh\ngit --git-dir='" + remote + "' fetch --quiet '" + gitDir + "' refs/heads/windkraft/9:refs/heads/windkraft/9\nexit 1\n"
	if err := os.MkdirAll(filepath.Dir(hook), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte(script), 0o700); err != nil { //nolint:gosec // a hook of a test must be executable
		t.Fatal(err)
	}
	got, err := ws.Push(ctx, taskID, branchOf(9), "main", nil, nil)
	if err != nil || !got {
		t.Fatalf("Push() = %v, %v", got, err)
	}
	if remoteHead := strings.TrimSpace(testutil.Git(t, remote, "rev-parse", "windkraft/9")); remoteHead != head {
		t.Fatalf("remote has %q", remoteHead)
	}
}

func TestPushThatFailedAndDidNotArriveIsAnError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test uses a shell hook")
	}
	remote := testutil.GitRemote(t, "example", "shop")
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	taskID := uuid.New()
	p, err := ws.Prepare(ctx, input(taskID, 10))
	if err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
	hook := filepath.Join(remote, "hooks", "pre-receive")
	if err := os.MkdirAll(filepath.Dir(hook), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil { //nolint:gosec // a hook of a test must be executable
		t.Fatal(err)
	}
	if got, err := ws.Push(ctx, taskID, branchOf(10), "main", nil, nil); err == nil {
		t.Fatalf("Push() = %v, want an error", got)
	}
}

func TestPushUsesTheConfirmedObjectWhenTheMirrorRefMoves(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	id := uuid.New()
	ctx := t.Context()
	p, err := ws.Prepare(ctx, input(id, 55))
	if err != nil {
		t.Fatal(err)
	}
	h.git(t, p.Worktree, "commit", "--allow-empty", "-m", "fix: work")
	tip := headOf(t, h, p.Worktree)
	ok, err := ws.Push(ctx, id, branchOf(55), "main", nil, func(_ context.Context, commit, old string) error {
		if commit != tip || old != "" {
			t.Fatalf("confirm %s over %s", commit, old)
		}
		h.git(t, p.Mirror, "update-ref", p.Ref, "refs/remotes/origin/main")
		return nil
	})
	if !ok || err != nil || strings.TrimSpace(h.git(t, h.remote, "rev-parse", p.Ref)) != tip {
		t.Fatalf("push: %v, %v", ok, err)
	}
}
