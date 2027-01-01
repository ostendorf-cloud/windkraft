// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func named(taskID uuid.UUID, number int64, branch string, pushed bool) workspace.PrepareInput {
	in := input(taskID, number)
	in.Branch, in.BranchPushed = branch, pushed
	return in
}

func TestPushSkipsAnEmptyBranchAndPushesOneWithWork(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	ctx := context.Background()
	taskID := uuid.New()
	p, err := ws.Prepare(ctx, named(taskID, 21, "windkraft/21", false))
	if err != nil {
		t.Fatal(err)
	}
	pushed, err := ws.Push(ctx, taskID, "windkraft/21", "main", nil, nil)
	if err != nil || pushed {
		t.Fatalf("an empty branch: pushed %v, error %v", pushed, err)
	}
	if out := h.git(t, h.remote, "branch", "--list", "windkraft/21"); strings.TrimSpace(out) != "" {
		t.Fatalf("an empty branch reached the remote: %q", out)
	}

	h.git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
	pushed, err = ws.Push(ctx, taskID, "windkraft/21", "main", nil, nil)
	if err != nil || !pushed {
		t.Fatalf("a branch with a commit: pushed %v, error %v", pushed, err)
	}
	if got := h.git(t, h.remote, "log", "--format=%s", "-1", "windkraft/21"); strings.TrimSpace(got) != "feat: work" {
		t.Fatalf("remote branch has %q", got)
	}
	// Once it is on the remote, a branch without new commits is pushed again.
	pushed, err = ws.Push(ctx, taskID, "windkraft/21", "main", nil, nil)
	if err != nil || !pushed {
		t.Fatalf("a branch on the remote: pushed %v, error %v", pushed, err)
	}
}

func TestPushWithoutADefaultBranchPushes(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	ctx := context.Background()
	taskID := uuid.New()
	if _, err := ws.Prepare(ctx, named(taskID, 22, "windkraft/22", false)); err != nil {
		t.Fatal(err)
	}
	// A meta file of an older runner has no default branch.
	pushed, err := ws.Push(ctx, taskID, "windkraft/22", "", nil, nil)
	if err != nil || !pushed {
		t.Fatalf("pushed %v, error %v", pushed, err)
	}
	if out := h.git(t, h.remote, "branch", "--list", "windkraft/22"); strings.TrimSpace(out) == "" {
		t.Fatal("the branch did not reach the remote")
	}
}

func TestPushRefusesAnInvalidBranch(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	taskID := uuid.New()
	if _, err := ws.Prepare(context.Background(), input(taskID, 23)); err != nil {
		t.Fatal(err)
	}
	for _, branch := range []string{"main", "--force", "feat/Upper", ""} {
		if _, err := ws.Push(context.Background(), taskID, branch, "main", nil, nil); err == nil {
			t.Errorf("the branch %q was accepted", branch)
		}
	}
}

func TestARenameBetweenTwoRunsMovesTheLocalBranchAndTheMeta(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	ctx := context.Background()
	taskID := uuid.New()
	p, err := ws.Prepare(ctx, named(taskID, 24, "windkraft/24", false))
	if err != nil {
		t.Fatal(err)
	}
	h.git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "docs: unpushed")

	p2, err := ws.Prepare(ctx, named(taskID, 24, "feat/some-change", false))
	if err != nil {
		t.Fatal(err)
	}
	if p2.Worktree != p.Worktree {
		t.Fatal("the worktree was recreated")
	}
	if got := strings.TrimSpace(h.git(t, p2.Worktree, "rev-parse", "--abbrev-ref", "HEAD")); got != "feat/some-change" {
		t.Fatalf("branch %q", got)
	}
	if got := strings.TrimSpace(h.git(t, p2.Worktree, "log", "--format=%s", "-1")); got != "docs: unpushed" {
		t.Fatalf("the commit is gone: %q", got)
	}
	repo := filepath.Join(ws.Root(), "mirrors", "example__shop")
	if out := h.git(t, repo, "branch", "--list", "windkraft/24"); strings.TrimSpace(out) != "" {
		t.Fatalf("the old branch stays: %q", out)
	}
	branch, base, ok := ws.TaskBranch(taskID)
	if !ok || branch != "feat/some-change" || base != "main" {
		t.Fatalf("meta: %q %q %v", branch, base, ok)
	}

	pushed, err := ws.Push(ctx, taskID, "feat/some-change", "main", nil, nil)
	if err != nil || !pushed {
		t.Fatalf("pushed %v, error %v", pushed, err)
	}
	if got := h.git(t, h.remote, "log", "--format=%s", "-1", "feat/some-change"); strings.TrimSpace(got) != "docs: unpushed" {
		t.Fatalf("remote branch has %q", got)
	}
	if out := h.git(t, h.remote, "branch", "--list", "windkraft/24"); strings.TrimSpace(out) != "" {
		t.Fatalf("the old name reached the remote: %q", out)
	}
}

func TestARenameToAnExistingLocalBranchFails(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	ctx := context.Background()
	first, second := uuid.New(), uuid.New()
	if _, err := ws.Prepare(ctx, named(first, 25, "feat/taken", false)); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Prepare(ctx, named(second, 26, "windkraft/26", false)); err != nil {
		t.Fatal(err)
	}
	_, err := ws.Prepare(ctx, named(second, 26, "feat/taken", false))
	if err == nil || !strings.Contains(err.Error(), "change the branch of the task") {
		t.Fatalf("error %v", err)
	}
}

func TestAForeignRemoteBranchWithTheNameOfAnUnpushedTaskFails(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	ctx := context.Background()

	// Somebody else made feat/foreign on the remote.
	other := h.workspace(t)
	otherID := uuid.New()
	pp, err := other.Prepare(ctx, named(otherID, 27, "feat/foreign", false))
	if err != nil {
		t.Fatal(err)
	}
	h.git(t, pp.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: of somebody else")
	if pushed, err := other.Push(ctx, otherID, "feat/foreign", "main", nil, nil); err != nil || !pushed {
		t.Fatalf("pushed %v, error %v", pushed, err)
	}
	if out := h.git(t, h.remote, "branch", "--list", "feat/foreign"); strings.TrimSpace(out) == "" {
		t.Fatal("setup: the branch is not on the remote")
	}

	_, err = ws.Prepare(ctx, named(uuid.New(), 28, "feat/foreign", false))
	if err == nil || !strings.Contains(err.Error(), "feat/foreign") || !strings.Contains(err.Error(), "does not belong to this task") {
		t.Fatalf("error %v", err)
	}
	// A task whose branch was pushed adopts it, as a rebind does.
	if _, err := ws.Prepare(ctx, named(uuid.New(), 29, "feat/foreign", true)); err != nil {
		t.Fatalf("a pushed branch: %v", err)
	}
}

func TestATaskKeepsItsOwnPushedBranchWhenTheServerNeverLearnedOfThePush(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	ctx := context.Background()
	taskID := uuid.New()
	p, err := ws.Prepare(ctx, named(taskID, 30, "feat/own", false))
	if err != nil {
		t.Fatal(err)
	}
	h.git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: own")
	if pushed, err := ws.Push(ctx, taskID, "feat/own", "main", nil, nil); err != nil || !pushed {
		t.Fatalf("pushed %v, error %v", pushed, err)
	}
	if _, err := ws.Prepare(ctx, named(taskID, 30, "feat/own", false)); err != nil {
		t.Fatalf("the next run: %v", err)
	}
}

func TestCleanupDeletesTheRenamedBranchAndAnOldMetaFallsBack(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	ctx := context.Background()
	taskID := uuid.New()
	if _, err := ws.Prepare(ctx, named(taskID, 31, "windkraft/31", false)); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Prepare(ctx, named(taskID, 31, "fix/renamed", false)); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(ws.Root(), "mirrors", "example__shop")
	if out := h.git(t, repo, "branch", "--list", "fix/renamed"); strings.TrimSpace(out) == "" {
		t.Fatal("setup: the renamed branch is missing")
	}
	// The branch of the frame is not the one of the meta: the meta wins.
	if err := ws.Cleanup(ctx, taskID, "windkraft/31"); err != nil {
		t.Fatal(err)
	}
	if out := h.git(t, repo, "branch", "--list", "fix/renamed"); strings.TrimSpace(out) != "" {
		t.Fatalf("the renamed branch stays: %q", out)
	}

	// A meta file of an older runner has no branch: it falls back to windkraft/<number>.
	old := uuid.New()
	if _, err := ws.Prepare(ctx, named(old, 32, "windkraft/32", true)); err != nil {
		t.Fatal(err)
	}
	metaPath := filepath.Join(ws.Root(), "tasks", old.String(), "meta.json")
	if err := os.WriteFile(metaPath, []byte(`{"repository":"example__shop","task_number":32}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if branch, _, ok := ws.TaskBranch(old); !ok || branch != "windkraft/32" {
		t.Fatalf("fallback %q %v", branch, ok)
	}
	if err := ws.Cleanup(ctx, old, "windkraft/32"); err != nil {
		t.Fatal(err)
	}
	if out := h.git(t, repo, "branch", "--list", "windkraft/32"); strings.TrimSpace(out) != "" {
		t.Fatalf("the legacy branch stays: %q", out)
	}
}

func TestPrepareRefusesAnInvalidBranch(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	for _, branch := range []string{"", "main", "-x", "feat/Upper", "windkraft/x"} {
		if _, err := ws.Prepare(context.Background(), named(uuid.New(), 33, branch, true)); err == nil {
			t.Errorf("the branch %q was accepted", branch)
		}
	}
}

// pushMain adds a commit with one file to main on the remote, as somebody else
// does, and returns the new commit.
func pushMain(t *testing.T, h *host, name, content string) string {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other")
	h.git(t, ".", "clone", "--quiet", h.remote, other)
	writeAll(t, other, map[string]string{name: content})
	h.git(t, other, "add", "--force", "-A")
	h.git(t, other, "commit", "--quiet", "-m", "chore: move main")
	h.git(t, other, "push", "--quiet", "origin", "HEAD:main")
	return headOf(t, h, other)
}

func headOf(t *testing.T, h *host, dir string) string {
	t.Helper()
	return strings.TrimSpace(h.git(t, dir, "rev-parse", "HEAD"))
}

func TestPrepareMovesOnlyAnEmptyBranchToTheDefaultBranch(t *testing.T) {
	t.Parallel()
	const branch = "windkraft/40"
	commit := func(t *testing.T, h *host, worktree string) {
		h.git(t, worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: own")
	}
	push := func(t *testing.T, h *host, worktree string) {
		commit(t, h, worktree)
		h.git(t, worktree, "push", "--quiet", "origin", branch)
	}
	pushEmpty := func(t *testing.T, h *host, worktree string) {
		h.git(t, worktree, "push", "--quiet", "origin", branch)
	}
	tests := []struct {
		name string
		// between changes the worktree of the first run.
		between func(t *testing.T, h *host, worktree string)
		pushed  bool
		rename  string
		// remove deletes the worktree directory between the runs.
		remove bool
		moved  bool
	}{
		{name: "empty, worktree kept", moved: true},
		{name: "empty, worktree removed", moved: true, remove: true},
		{name: "empty, renamed", moved: true, rename: "feat/renamed"},
		{name: "own commit", between: commit},
		{name: "pushed, the server knows", between: push, pushed: true},
		{name: "pushed, the server does not know", between: push},
		{name: "own commit on the remote, local branch reset to before it", between: func(t *testing.T, h *host, worktree string) {
			push(t, h, worktree)
			h.git(t, worktree, "reset", "--quiet", "--hard", "HEAD~1")
		}, pushed: true},
		// The server may name a branch as pushed that the remote does not have.
		{name: "empty, gone from the remote", moved: true, pushed: true},
		{name: "empty, gone from the remote, worktree removed", moved: true, pushed: true, remove: true},
		{name: "own commit, gone from the remote", between: commit, pushed: true},
		{name: "empty, on the remote", moved: true, between: pushEmpty},
		{name: "empty, on the remote, the server knows", moved: true, between: pushEmpty, pushed: true},
		{name: "empty, on the remote, worktree removed", moved: true, between: pushEmpty, pushed: true, remove: true},
		{name: "detached HEAD", between: func(t *testing.T, h *host, worktree string) {
			h.git(t, worktree, "checkout", "--quiet", "--detach")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHost(t)
			ws := h.workspace(t)
			ctx := context.Background()
			taskID := uuid.New()
			p, err := ws.Prepare(ctx, named(taskID, 40, branch, false))
			if err != nil {
				t.Fatal(err)
			}
			if tt.between != nil {
				tt.between(t, h, p.Worktree)
			}
			before := headOf(t, h, p.Worktree)
			if tt.remove {
				if err := os.RemoveAll(p.Worktree); err != nil {
					t.Fatal(err)
				}
			}
			main := pushMain(t, h, "new.txt", "new\n")
			name := branch
			if tt.rename != "" {
				name = tt.rename
			}
			p, err = ws.Prepare(ctx, named(taskID, 40, name, tt.pushed))
			if err != nil {
				t.Fatal(err)
			}
			want := before
			if tt.moved {
				want = main
				if got := strings.TrimSpace(h.git(t, p.Worktree, "rev-parse", "--abbrev-ref", "HEAD")); got != name {
					t.Errorf("branch %q, want %q", got, name)
				}
			}
			if got := headOf(t, h, p.Worktree); got != want {
				t.Errorf("HEAD %s, want %s (before %s, main %s)", got, want, before, main)
			}
			if p.StaleBase != "" {
				t.Errorf("StaleBase %q", p.StaleBase)
			}
		})
	}
}

func TestPrepareKeepsLeftoverFilesWhenItMovesTheBranch(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// left are the files the first run leaves uncommitted.
		left map[string]string
		// incoming is the file the new commit of main writes.
		incoming string
		// ignored is a pattern git ignores in the worktree.
		ignored string
		// onRemote pushes the empty branch after the first run.
		onRemote bool
		moved    bool
	}{
		{name: "unrelated files", left: map[string]string{"README.md": "changed\n", "note.txt": "note\n"}, incoming: "new.txt", moved: true},
		{name: "modified file in the way", left: map[string]string{"README.md": "changed\n"}, incoming: "README.md"},
		{name: "untracked file in the way", left: map[string]string{"new.txt": "mine\n"}, incoming: "new.txt"},
		{name: "ignored file in the way", left: map[string]string{"local.env": "mine\n"}, incoming: "local.env", ignored: "*.env"},
		{name: "empty on the remote, file in the way", left: map[string]string{"new.txt": "mine\n"}, incoming: "new.txt", onRemote: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHost(t)
			ws := h.workspace(t)
			ctx := context.Background()
			taskID := uuid.New()
			p, err := ws.Prepare(ctx, named(taskID, 41, "windkraft/41", false))
			if err != nil {
				t.Fatal(err)
			}
			before := headOf(t, h, p.Worktree)
			if tt.onRemote {
				h.git(t, p.Worktree, "push", "--quiet", "origin", "windkraft/41")
			}
			writeAll(t, p.Worktree, tt.left)
			if tt.ignored != "" {
				dir := strings.TrimSpace(h.git(t, p.Worktree, "rev-parse", "--git-common-dir"))
				if !filepath.IsAbs(dir) {
					dir = filepath.Join(p.Worktree, dir)
				}
				writeAll(t, dir, map[string]string{"info/exclude": tt.ignored + "\n"})
				for name := range tt.left {
					h.git(t, p.Worktree, "check-ignore", "--quiet", name)
				}
			}
			main := pushMain(t, h, tt.incoming, "theirs\n")

			p, err = ws.Prepare(ctx, named(taskID, 41, "windkraft/41", false))
			if err != nil {
				t.Fatal(err)
			}
			want := before
			if tt.moved {
				want = main
			}
			if got := headOf(t, h, p.Worktree); got != want {
				t.Errorf("HEAD %s, want %s", got, want)
			}
			if (p.StaleBase == "") != tt.moved {
				t.Errorf("StaleBase %q, moved %v", p.StaleBase, tt.moved)
			}
			for name, content := range tt.left {
				got, err := os.ReadFile(filepath.Join(p.Worktree, name)) //nolint:gosec // a path of the test
				if err != nil || string(got) != content {
					t.Errorf("%s holds %q, %v, want %q", name, got, err, content)
				}
			}
		})
	}
}

func TestPrepareTakesACommitPushedToTheOldRemoteBranchOfAMovedEmptyBranch(t *testing.T) {
	t.Parallel()
	const branch = "windkraft/42"
	tests := []struct {
		name string
		// left are the files the second run leaves uncommitted.
		left map[string]string
	}{
		{name: "clean worktree"},
		{name: "uncommitted change", left: map[string]string{"README.md": "changed\n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHost(t)
			ws := h.workspace(t)
			ctx := context.Background()
			taskID := uuid.New()
			p, err := ws.Prepare(ctx, named(taskID, 42, branch, false))
			if err != nil {
				t.Fatal(err)
			}
			h.git(t, p.Worktree, "push", "--quiet", "origin", branch)
			main := pushMain(t, h, "new.txt", "new\n")
			p, err = ws.Prepare(ctx, named(taskID, 42, branch, true))
			if err != nil {
				t.Fatal(err)
			}
			if got := headOf(t, h, p.Worktree); got != main {
				t.Fatalf("setup: HEAD %s, want %s", got, main)
			}
			writeAll(t, p.Worktree, tt.left)

			// Somebody else commits on the old remote branch: the two sides diverge.
			other := filepath.Join(t.TempDir(), "other")
			h.git(t, ".", "clone", "--quiet", "--branch", branch, h.remote, other)
			h.git(t, other, "commit", "--quiet", "--allow-empty", "-m", "feat: theirs")
			h.git(t, other, "push", "--quiet", "origin", branch)

			_, err = ws.Prepare(ctx, named(taskID, 42, branch, true))
			want := headOf(t, h, other)
			if tt.left != nil {
				want = main
				if err == nil || !strings.Contains(err.Error(), "not committed") {
					t.Errorf("error %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if got := headOf(t, h, p.Worktree); got != want {
				t.Errorf("HEAD %s, want %s", got, want)
			}
			for name, content := range tt.left {
				got, err := os.ReadFile(filepath.Join(p.Worktree, name)) //nolint:gosec // a path of the test
				if err != nil || string(got) != content {
					t.Errorf("%s holds %q, %v, want %q", name, got, err, content)
				}
			}
		})
	}
}

func TestPendingPushRequiresTheExactTipBeforeCheckout(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	a, b := h.workspace(t), h.workspace(t)
	ctx := t.Context()
	id := uuid.New()
	const branch = "fix/resume"
	in := named(id, 53, branch, false)
	in.PendingPushCommit = strings.Repeat("a", 40)
	p, err := a.Prepare(ctx, in)
	if err != nil || p.RemoteTip != "" {
		t.Fatalf("missing ref: %q, %v", p.RemoteTip, err)
	}
	for range 2 {
		h.git(t, p.Worktree, "commit", "--allow-empty", "-m", "fix: work")
	}
	h.git(t, p.Worktree, "push", "origin", branch)
	tip := headOf(t, h, p.Worktree)
	next := named(id, 53, branch, false)
	next.PendingPushCommit = tip
	resumed, err := b.Prepare(ctx, next)
	if err != nil || headOf(t, h, resumed.Worktree) != tip {
		t.Fatalf("exact tip: %v", err)
	}
	h.git(t, p.Worktree, "commit", "--allow-empty", "-m", "fix: later")
	h.git(t, p.Worktree, "push", "origin", branch)
	later := headOf(t, h, p.Worktree)
	for _, owned := range []bool{false, true} {
		retry := named(id, 53, branch, owned)
		retry.PendingPushCommit = tip
		_, err = b.Prepare(ctx, retry)
		if err == nil || !strings.Contains(err.Error(), tip) || !strings.Contains(err.Error(), later) || !strings.Contains(err.Error(), "preserve") {
			t.Fatalf("changed tip: %v", err)
		}
		if headOf(t, h, resumed.Worktree) != tip || strings.TrimSpace(h.git(t, h.remote, "rev-parse", branch)) != later {
			t.Fatal("the refusal moved a branch")
		}
	}
}

func TestRenameRefusesForeignTipBeforeMovingLocalWork(t *testing.T) {
	t.Parallel()
	for _, position := range []string{"equal", "behind"} {
		t.Run(position, func(t *testing.T) {
			h := newHost(t)
			ws := h.workspace(t)
			id := uuid.New()
			const target = "fix/save-draft"
			h.git(t, h.remote, "branch", target, "main")
			tip := h.git(t, h.remote, "rev-parse", target)
			if position == "behind" {
				dir := t.TempDir()
				h.git(t, ".", "clone", "--quiet", "--branch", "main", h.remote, dir)
				h.git(t, dir, "commit", "--allow-empty", "-m", "docs: advance main")
				h.git(t, dir, "push", "origin", "main")
			}
			p, err := ws.Prepare(t.Context(), named(id, 24, "windkraft/24", false))
			if err != nil {
				t.Fatal(err)
			}
			h.git(t, p.Worktree, "commit", "--allow-empty", "-m", "docs: local work")
			local := headOf(t, h, p.Worktree)
			for range 2 {
				_, err = ws.Prepare(t.Context(), named(id, 24, target, false))
				if err == nil || !strings.Contains(err.Error(), "does not belong to this task") {
					t.Fatalf("expected foreign branch refusal, got %v", err)
				}
				if h.git(t, h.remote, "rev-parse", target) != tip || headOf(t, h, p.Worktree) != local ||
					strings.TrimSpace(h.git(t, p.Worktree, "branch", "--show-current")) != "windkraft/24" {
					t.Fatal("refusal moved a branch or lost local work")
				}
			}
		})
	}
}

func TestCleanupWithoutReliableMetadata(t *testing.T) {
	t.Parallel()
	for name, data := range map[string]string{"missing": "", "empty repository": "{}", "partial": `{"repository":"example__shop","branch":"fix/keep","task_number":"bad"}`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHost(t)
			ws := h.workspace(t)
			id := uuid.New()
			if _, err := ws.Prepare(t.Context(), named(id, 31, "fix/keep", false)); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(ws.Root(), "tasks", id.String())
			path := filepath.Join(dir, "meta.json")
			if data == "" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			if key, ok := ws.TaskRepository(id); ok || key != "" {
				t.Fatalf("got %q, %v", key, ok)
			}
			if err := ws.Cleanup(t.Context(), id, "fix/keep"); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("task directory: %v", err)
			}
			if strings.TrimSpace(h.git(t, filepath.Join(ws.Root(), "mirrors", "example__shop"), "branch", "--list", "fix/keep")) == "" {
				t.Fatal("cleanup removed mirror branch")
			}
		})
	}
}
