// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func TestMain(m *testing.M) { testutil.Main(m) }

const repoURL = "https://github.com/example/shop"

func input(taskID uuid.UUID, number int64) workspace.PrepareInput {
	return workspace.PrepareInput{
		TaskID: taskID, RunID: uuid.New(), TaskNumber: number,
		RepositoryURL: repoURL, DefaultBranch: "main", Brief: "# brief\n",
	}
}

func TestPrepareCreatesBranchFromDefault(t *testing.T) {
	remote := testutil.GitRemote(t, "example", "shop")
	_ = remote
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	taskID := uuid.New()
	p, err := ws.Prepare(context.Background(), input(taskID, 12))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(testutil.Git(t, p.Worktree, "rev-parse", "--abbrev-ref", "HEAD")); got != "windkraft/12" {
		t.Fatalf("branch %q", got)
	}
	if _, err := os.Stat(filepath.Join(p.Worktree, "README.md")); err != nil {
		t.Fatal("worktree lacks the files of the default branch")
	}
	brief, err := os.ReadFile(p.BriefFile)
	if err != nil || string(brief) != "# brief\n" {
		t.Fatalf("brief %q %v", brief, err)
	}
	if strings.HasPrefix(p.RunDir, p.Worktree+string(os.PathSeparator)) {
		t.Fatal("run directory lies inside the worktree")
	}
	if !slices.Contains(ws.Tasks(), taskID) {
		t.Fatal("task not listed")
	}
	// A second run reuses the worktree and keeps its state.
	if err := os.WriteFile(filepath.Join(p.Worktree, "work.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	p2, err := ws.Prepare(context.Background(), input(taskID, 12))
	if err != nil {
		t.Fatal(err)
	}
	if p2.Worktree != p.Worktree || p2.RunDir == p.RunDir {
		t.Fatal("second run must share the worktree and have its own run directory")
	}
	if _, err := os.Stat(filepath.Join(p2.Worktree, "work.txt")); err != nil {
		t.Fatal("worktree was recreated")
	}
}

func TestPushAndFetchExistingBranch(t *testing.T) {
	remote := testutil.GitRemote(t, "example", "shop")
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	taskID := uuid.New()
	p, err := ws.Prepare(ctx, input(taskID, 3))
	if err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
	if err := ws.Push(ctx, taskID, 3); err != nil {
		t.Fatal(err)
	}
	if got := testutil.Git(t, remote, "log", "--format=%s", "-1", "windkraft/3"); strings.TrimSpace(got) != "feat: work" {
		t.Fatalf("remote branch has %q", got)
	}

	// Another runner (rebind) fetches the branch from the remote.
	other, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p2, err := other.Prepare(ctx, input(uuid.New(), 3))
	if err != nil {
		t.Fatal(err)
	}
	if got := testutil.Git(t, p2.Worktree, "log", "--format=%s", "-1"); strings.TrimSpace(got) != "feat: work" {
		t.Fatalf("fetched branch has %q", got)
	}
}

func TestPushReplacesARewrittenBranchButNotTheWorkOfSomebodyElse(t *testing.T) {
	remote := testutil.GitRemote(t, "example", "shop")
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	taskID := uuid.New()
	p, err := ws.Prepare(ctx, input(taskID, 5))
	if err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "style: work")
	if err := ws.Push(ctx, taskID, 5); err != nil {
		t.Fatal(err)
	}

	// The agent rewords its commit: the branch no longer contains the remote one.
	testutil.Git(t, p.Worktree, "commit", "--quiet", "--amend", "--allow-empty", "-m", "fix: work")
	if err := ws.Push(ctx, taskID, 5); err != nil {
		t.Fatalf("push of the rewritten branch: %v", err)
	}
	if got := testutil.Git(t, remote, "log", "--format=%s", "-1", "windkraft/5"); strings.TrimSpace(got) != "fix: work" {
		t.Fatalf("remote branch has %q", got)
	}

	// Somebody else pushes to the branch. The runner has not seen that commit, so its
	// next rewritten push must not remove it.
	other, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	otherID := uuid.New()
	p2, err := other.Prepare(ctx, input(otherID, 5))
	if err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, p2.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: of somebody else")
	if err := other.Push(ctx, otherID, 5); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, p.Worktree, "commit", "--quiet", "--amend", "--allow-empty", "-m", "fix: work again")
	if err := ws.Push(ctx, taskID, 5); err == nil {
		t.Fatal("the push removed a commit the runner had not seen")
	}
	if got := testutil.Git(t, remote, "log", "--format=%s", "-1", "windkraft/5"); strings.TrimSpace(got) != "feat: of somebody else" {
		t.Fatalf("remote branch has %q", got)
	}
}

func TestFetchKeepsUnpushedWork(t *testing.T) {
	testutil.GitRemote(t, "example", "shop")
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	taskID := uuid.New()
	p, err := ws.Prepare(ctx, input(taskID, 4))
	if err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: local only")
	if _, err := ws.Prepare(ctx, input(taskID, 4)); err != nil {
		t.Fatal(err)
	}
	if got := testutil.Git(t, p.Worktree, "log", "--format=%s", "-1"); strings.TrimSpace(got) != "feat: local only" {
		t.Fatalf("local commit lost: %q", got)
	}
}

func TestCleanup(t *testing.T) {
	testutil.GitRemote(t, "example", "shop")
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	taskID := uuid.New()
	p, err := ws.Prepare(ctx, input(taskID, 5))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.RunDir, "output.spool"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ws.Cleanup(ctx, taskID, 5); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{p.Worktree, p.RunDir} {
		if _, err := os.Stat(path); !workspace.IsNotExist(err) {
			t.Fatalf("%s still exists", path)
		}
	}
	if slices.Contains(ws.Tasks(), taskID) {
		t.Fatal("task still listed")
	}
	repo := filepath.Join(ws.Root(), "repos", "example__shop")
	if out := testutil.Git(t, repo, "branch", "--list", "windkraft/5"); strings.TrimSpace(out) != "" {
		t.Fatalf("local branch kept: %q", out)
	}
	// Idempotent.
	if err := ws.Cleanup(ctx, taskID, 5); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareErrors(t *testing.T) {
	testutil.GitRemote(t, "example", "shop")
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		mutate func(*workspace.PrepareInput)
	}{
		{"unknown default branch", func(in *workspace.PrepareInput) { in.DefaultBranch = "nope" }},
		{"option as branch", func(in *workspace.PrepareInput) { in.DefaultBranch = "--upload-pack=x" }},
		{"foreign host", func(in *workspace.PrepareInput) { in.RepositoryURL = "https://example.org/a/b" }},
		{"dots as repository", func(in *workspace.PrepareInput) { in.RepositoryURL = "https://github.com/example/.." }},
		{"unknown repository", func(in *workspace.PrepareInput) { in.RepositoryURL = "https://github.com/example/missing" }},
		{"zero number", func(in *workspace.PrepareInput) { in.TaskNumber = 0 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := input(uuid.New(), 9)
			tt.mutate(&in)
			if _, err := ws.Prepare(context.Background(), in); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
	// Nothing leaked outside the root.
	entries, err := os.ReadDir(filepath.Dir(ws.Root()))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() == ".." {
			t.Fatal("escaped")
		}
	}
}

func TestSafeJoin(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	tests := []struct {
		name  string
		elems []string
		ok    bool
	}{
		{"plain", []string{"tasks", "abc"}, true},
		{"parent", []string{"tasks", ".."}, false},
		{"parent in element", []string{"tasks", "../x"}, false},
		{"absolute element", []string{"/etc/passwd"}, false},
		{"separator", []string{"a/b"}, false},
		{"backslash", []string{`a\b`}, false},
		{"empty", []string{""}, false},
		{"dot", []string{"."}, false},
		{"nul", []string{"a\x00b"}, false},
		{"nothing", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := workspace.SafeJoin(root, tt.elems...)
			if (err == nil) != tt.ok {
				t.Fatalf("SafeJoin(%q) = %q, %v", tt.elems, got, err)
			}
			if err != nil && !errors.Is(err, workspace.ErrOutside) {
				t.Fatalf("error %v is not ErrOutside", err)
			}
		})
	}
}

func TestAgentSessionMapping(t *testing.T) {
	t.Parallel()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	task, session := uuid.New(), uuid.New()
	if _, ok := ws.StoredAgentSession(task, session); ok {
		t.Fatal("a session is stored before any run")
	}
	agentID := uuid.NewString()
	if err := ws.StoreAgentSession(task, session, agentID); err != nil {
		t.Fatal(err)
	}
	if got, ok := ws.StoredAgentSession(task, session); !ok || got != agentID {
		t.Fatalf("got %q %v", got, ok)
	}
	if _, ok := ws.StoredAgentSession(task, uuid.New()); ok {
		t.Fatal("another session shares the mapping")
	}
}
