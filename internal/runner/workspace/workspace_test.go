// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func TestMain(m *testing.M) { testutil.Main(m) }

const repoURL = "https://github.com/example/shop"

func branchOf(number int64) string { return fmt.Sprintf("windkraft/%d", number) }

// input is a run of a task whose branch is on the remote, when it exists there.
func input(taskID uuid.UUID, number int64) workspace.PrepareInput {
	return workspace.PrepareInput{
		TaskID: taskID, RunID: uuid.New(), TaskNumber: number, Branch: branchOf(number), BranchPushed: true,
		RepositoryURL: repoURL, DefaultBranch: "main", Brief: "# brief\n",
	}
}

// push pushes the branch windkraft/<number> of a task against the default branch main.
func push(ctx context.Context, ws *workspace.Workspace, taskID uuid.UUID, number int64) error {
	_, err := ws.Push(ctx, taskID, branchOf(number), "main", nil)
	return err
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

func TestHeadIsTheTipOfTheWorktree(t *testing.T) {
	testutil.GitRemote(t, "example", "shop")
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
	before, err := ws.Head(ctx, taskID)
	if err != nil || len(before) != 40 {
		t.Fatalf("Head = %q, %v", before, err)
	}
	if again, err := ws.Head(ctx, taskID); err != nil || again != before {
		t.Fatalf("Head without a commit = %q, %v, want %q", again, err, before)
	}
	testutil.Git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
	after, err := ws.Head(ctx, taskID)
	if err != nil || after == before || after != strings.TrimSpace(testutil.Git(t, p.Worktree, "rev-parse", "HEAD")) {
		t.Fatalf("Head after a commit = %q, %v, before %q", after, err, before)
	}
}

func TestUnpushedSeesCommitsThatTheRemoteBranchLacks(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, ws *workspace.Workspace, taskID uuid.UUID, worktree string)
		want  bool
	}{
		{"a fresh branch", func(*testing.T, *workspace.Workspace, uuid.UUID, string) {}, false},
		{"a commit on a branch the remote lacks", func(t *testing.T, _ *workspace.Workspace, _ uuid.UUID, wt string) {
			testutil.Git(t, wt, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
		}, true},
		{"a pushed branch", func(t *testing.T, ws *workspace.Workspace, id uuid.UUID, wt string) {
			testutil.Git(t, wt, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
			if _, err := ws.Push(context.Background(), id, branchOf(3), "main", nil); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"a pushed branch and one more commit", func(t *testing.T, ws *workspace.Workspace, id uuid.UUID, wt string) {
			testutil.Git(t, wt, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
			if _, err := ws.Push(context.Background(), id, branchOf(3), "main", nil); err != nil {
				t.Fatal(err)
			}
			testutil.Git(t, wt, "commit", "--quiet", "--allow-empty", "-m", "feat: more")
		}, true},
		{"an empty branch on the remote, moved to a newer default branch", func(t *testing.T, _ *workspace.Workspace, _ uuid.UUID, wt string) {
			testutil.Git(t, wt, "push", "--quiet", "origin", branchOf(3))
			testutil.Git(t, wt, "commit", "--quiet", "--allow-empty", "-m", "chore: move main")
			testutil.Git(t, wt, "push", "--quiet", "origin", "HEAD:main")
		}, false},
		{"commits on the remote, local branch reset to the default branch", func(t *testing.T, _ *workspace.Workspace, _ uuid.UUID, wt string) {
			testutil.Git(t, wt, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
			testutil.Git(t, wt, "push", "--quiet", "origin", branchOf(3))
			testutil.Git(t, wt, "reset", "--quiet", "--hard", "origin/main")
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.GitRemote(t, "example", "shop")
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
			tt.setup(t, ws, taskID, p.Worktree)
			got, err := ws.Unpushed(ctx, taskID, branchOf(3), "main")
			if err != nil || got != tt.want {
				t.Fatalf("Unpushed = %v, %v, want %v", got, err, tt.want)
			}
		})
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
	if err := push(ctx, ws, taskID, 3); err != nil {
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
	if err := push(ctx, ws, taskID, 5); err != nil {
		t.Fatal(err)
	}

	// The agent rewords its commit: the branch no longer contains the remote one.
	testutil.Git(t, p.Worktree, "commit", "--quiet", "--amend", "--allow-empty", "-m", "fix: work")
	if err := push(ctx, ws, taskID, 5); err != nil {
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
	if err := push(ctx, other, otherID, 5); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, p.Worktree, "commit", "--quiet", "--amend", "--allow-empty", "-m", "fix: work again")
	if err := push(ctx, ws, taskID, 5); err == nil {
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
	if err := ws.Cleanup(ctx, taskID, branchOf(5)); err != nil {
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
	repo := filepath.Join(ws.Root(), "mirrors", "example__shop")
	if out := testutil.Git(t, repo, "branch", "--list", "windkraft/5"); strings.TrimSpace(out) != "" {
		t.Fatalf("local branch kept: %q", out)
	}
	// Idempotent.
	if err := ws.Cleanup(ctx, taskID, branchOf(5)); err != nil {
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

func TestStoredAgentSessionTakesATokenAndNothingElse(t *testing.T) {
	t.Parallel()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		id   string
		want bool
	}{
		{uuid.NewString(), true},
		{"thread_01-abc", true},
		{strings.Repeat("a", 128), true},
		{strings.Repeat("a", 129), false},
		{"--last", false},
		{"a b", false},
		{"../../etc/passwd", false},
		{"a;rm", false},
	}
	for _, tt := range tests {
		task, session := uuid.New(), uuid.New()
		if err := ws.StoreAgentSession(task, session, tt.id); err != nil {
			t.Fatal(err)
		}
		if got, ok := ws.StoredAgentSession(task, session); ok != tt.want || (ok && got != tt.id) {
			t.Errorf("%q: got %q %v, want stored %v", tt.id, got, ok, tt.want)
		}
	}
}

func TestUsageTotalMapping(t *testing.T) {
	t.Parallel()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	task, session := uuid.New(), uuid.New()
	if _, ok := ws.StoredUsageTotal(task, session); ok {
		t.Fatal("a total is stored before any run")
	}
	want := workspace.UsageTotal{AgentSession: "thread-1", InputTokens: 5, OutputTokens: 2, CacheReadTokens: 3, CacheCreationTokens: 1}
	if err := ws.StoreUsageTotal(task, session, want); err != nil {
		t.Fatal(err)
	}
	if got, ok := ws.StoredUsageTotal(task, session); !ok || got != want {
		t.Fatalf("got %+v %v", got, ok)
	}
	if _, ok := ws.StoredAgentSession(task, session); ok {
		t.Fatal("the total is read as an agent session")
	}
	if err := ws.StoreUsageTotal(task, session, workspace.UsageTotal{AgentSession: "--bad id"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := ws.StoredUsageTotal(task, session); ok {
		t.Fatal("a total with a session ID that is no token was read")
	}
}

func readonlyRepos(names ...string) []wire.ReadonlyRepository {
	var out []wire.ReadonlyRepository
	for _, n := range names {
		out = append(out, wire.ReadonlyRepository{RepositoryURL: "https://github.com/example/" + n, DefaultBranch: "main"})
	}
	return out
}

func TestPrepareChecksOutReadonlyRepositories(t *testing.T) {
	testutil.GitRemote(t, "example", "shop")
	billing := testutil.AddGitRemote(t, "example", "billing")
	testutil.AddGitRemote(t, "example", "web")
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	taskID := uuid.New()
	in := input(taskID, 7)
	in.Readonly = readonlyRepos("billing", "web", "shop", "web")
	p, err := ws.Prepare(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.ReadonlySkipped) != 0 {
		t.Fatalf("skipped %v", p.ReadonlySkipped)
	}
	if p.ReadonlyDir != filepath.Join(ws.Root(), "tasks", taskID.String(), "readonly") {
		t.Fatalf("readonly dir %q", p.ReadonlyDir)
	}
	entries, err := os.ReadDir(p.ReadonlyDir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	// The own repository and the duplicate are not checked out again.
	if !slices.Equal(names, []string{"example__billing", "example__web"}) {
		t.Fatalf("checkouts %v", names)
	}
	dir := filepath.Join(p.ReadonlyDir, "example__billing")
	data, err := os.ReadFile(filepath.Join(dir, "README.md")) //nolint:gosec // The path lies in the temporary work directory of the test.
	if err != nil || !strings.Contains(string(data), "example/billing") {
		t.Fatalf("README %q %v", data, err)
	}
	if got := strings.TrimSpace(testutil.Git(t, dir, "rev-parse", "--abbrev-ref", "HEAD")); got != "HEAD" {
		t.Fatalf("checkout is not detached: %q", got)
	}

	// A new commit in the remote shows up in the next run.
	seed := t.TempDir()
	testutil.Git(t, seed, "clone", "--quiet", billing, ".")
	if err := os.WriteFile(filepath.Join(seed, "NEW.md"), []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, seed, "add", "NEW.md")
	testutil.Git(t, seed, "commit", "--quiet", "-m", "feat: new")
	testutil.Git(t, seed, "push", "--quiet", "origin", "main")
	in2 := input(taskID, 7)
	in2.Readonly = readonlyRepos("billing")
	if _, err := ws.Prepare(ctx, in2); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "NEW.md")); err != nil {
		t.Fatal("the second run shows the old state")
	}
	if _, err := os.Stat(filepath.Join(p.ReadonlyDir, "example__web")); !workspace.IsNotExist(err) {
		t.Fatal("a repository the second run does not list is still there")
	}

	if err := ws.Cleanup(ctx, taskID, branchOf(7)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.ReadonlyDir); !workspace.IsNotExist(err) {
		t.Fatal("the read-only directory is still there")
	}
	for _, key := range []string{"example__billing", "example__web", "example__shop"} {
		list := testutil.Git(t, filepath.Join(ws.Root(), "mirrors", key), "worktree", "list")
		if strings.Count(strings.TrimSpace(list), "\n") != 0 {
			t.Fatalf("worktrees of %s remain:\n%s", key, list)
		}
	}
}

func TestPrepareSkipsAReadonlyRepositoryThatFails(t *testing.T) {
	testutil.GitRemote(t, "example", "shop")
	testutil.AddGitRemote(t, "example", "billing")
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	in := input(uuid.New(), 8)
	in.Readonly = append(readonlyRepos("missing"), wire.ReadonlyRepository{RepositoryURL: "https://github.com/example/billing", DefaultBranch: "develop"})
	p, err := ws.Prepare(context.Background(), in)
	if err != nil {
		t.Fatalf("the run must not fail: %v", err)
	}
	if len(p.ReadonlySkipped) != 2 || !strings.Contains(p.ReadonlySkipped[0], "example/missing") || !strings.Contains(p.ReadonlySkipped[1], "develop") {
		t.Fatalf("skipped %v", p.ReadonlySkipped)
	}
	if p.ReadonlyDir != "" {
		t.Fatalf("dir %q although every checkout failed", p.ReadonlyDir)
	}
	if _, err := os.Stat(filepath.Join(p.Worktree, "README.md")); err != nil {
		t.Fatal("the own worktree is missing")
	}
}

func TestPrepareWithoutReadonlyRepositoriesHasNoReadonlyDir(t *testing.T) {
	testutil.GitRemote(t, "example", "shop")
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := ws.Prepare(context.Background(), input(uuid.New(), 9))
	if err != nil {
		t.Fatal(err)
	}
	if p.ReadonlyDir != "" {
		t.Fatalf("readonly dir %q", p.ReadonlyDir)
	}
}

// A person rewrites or extends the branch of a task on the remote. The next run
// must start from that state, or the push after the run would undo it.
func TestPrepareTakesTheRemoteBranchWhenSomebodyElseChangedIt(t *testing.T) {
	remote := testutil.GitRemote(t, "example", "shop")
	ctx := context.Background()
	subject := func(t *testing.T, dir string) string {
		t.Helper()
		return strings.TrimSpace(testutil.Git(t, dir, "log", "--format=%s", "-1"))
	}
	// start gives a runner whose task branch is pushed, and a second workspace that
	// plays the person with the same branch checked out.
	start := func(t *testing.T, number int64) (ws *workspace.Workspace, taskID uuid.UUID, p workspace.Prepared, person *workspace.Workspace, personID uuid.UUID, pp workspace.Prepared) {
		t.Helper()
		ws, err := workspace.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		taskID = uuid.New()
		if p, err = ws.Prepare(ctx, input(taskID, number)); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(p.Worktree, "work.txt"), "work")
		testutil.Git(t, p.Worktree, "add", "work.txt")
		testutil.Git(t, p.Worktree, "commit", "--quiet", "-m", "style: work")
		if err := push(ctx, ws, taskID, number); err != nil {
			t.Fatal(err)
		}
		if person, err = workspace.New(t.TempDir()); err != nil {
			t.Fatal(err)
		}
		personID = uuid.New()
		if pp, err = person.Prepare(ctx, input(personID, number)); err != nil {
			t.Fatal(err)
		}
		return ws, taskID, p, person, personID, pp
	}

	t.Run("a rewrite with the same files replaces the local commits", func(t *testing.T) {
		ws, taskID, p, person, personID, pp := start(t, 11)
		testutil.Git(t, pp.Worktree, "commit", "--quiet", "--amend", "-m", "fix: work")
		if err := push(ctx, person, personID, 11); err != nil {
			t.Fatal(err)
		}
		if _, err := ws.Prepare(ctx, input(taskID, 11)); err != nil {
			t.Fatal(err)
		}
		if got := subject(t, p.Worktree); got != "fix: work" {
			t.Fatalf("the worktree has %q", got)
		}
		// The push after the run keeps the rewrite.
		if err := push(ctx, ws, taskID, 11); err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(testutil.Git(t, remote, "log", "--format=%s", "-1", "windkraft/11")); got != "fix: work" {
			t.Fatalf("the remote has %q", got)
		}
	})

	t.Run("a new commit on the remote moves the worktree forward", func(t *testing.T) {
		ws, taskID, p, person, personID, pp := start(t, 12)
		testutil.Git(t, pp.Worktree, "commit", "--quiet", "--allow-empty", "-m", "fix: of a person")
		if err := push(ctx, person, personID, 12); err != nil {
			t.Fatal(err)
		}
		if _, err := ws.Prepare(ctx, input(taskID, 12)); err != nil {
			t.Fatal(err)
		}
		if got := subject(t, p.Worktree); got != "fix: of a person" {
			t.Fatalf("the worktree has %q", got)
		}
	})

	t.Run("other files on both sides fail the run and keep both", func(t *testing.T) {
		ws, taskID, p, person, personID, pp := start(t, 13)
		write(t, filepath.Join(pp.Worktree, "work.txt"), "work of a person")
		testutil.Git(t, pp.Worktree, "commit", "--quiet", "--all", "--amend", "-m", "fix: work of a person")
		if err := push(ctx, person, personID, 13); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(p.Worktree, "local.txt"), "local")
		testutil.Git(t, p.Worktree, "add", "local.txt")
		testutil.Git(t, p.Worktree, "commit", "--quiet", "-m", "feat: local only")
		_, err := ws.Prepare(ctx, input(taskID, 13))
		if err == nil || !strings.Contains(err.Error(), "changed on the remote") {
			t.Fatalf("got %v", err)
		}
		if got := subject(t, p.Worktree); got != "feat: local only" {
			t.Fatalf("the worktree has %q", got)
		}
	})
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareScratchMakesAnEmptyDirectoryWithoutGit(t *testing.T) {
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	initiativeID, runID := uuid.New(), uuid.New()
	p, err := ws.PrepareScratch(initiativeID, runID, "# turn\n")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(p.Worktree)
	if err != nil || len(entries) != 0 {
		t.Fatalf("scratch directory = %v, %v: want it empty", entries, err)
	}
	want := filepath.Join(ws.Root(), "initiatives", initiativeID.String(), "runs", runID.String())
	if p.RunDir != want || p.Worktree != filepath.Join(want, "work") {
		t.Errorf("paths = %q and %q, want the run directory %q", p.RunDir, p.Worktree, want)
	}
	for _, name := range []string{".git", "mirrors", "tasks"} {
		if _, err := os.Stat(filepath.Join(p.Worktree, name)); err == nil {
			t.Errorf("the scratch directory has %s", name)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(ws.Root(), "mirrors")); len(entries) != 0 {
		t.Errorf("a turn made a clone: %v", entries)
	}
	if len(ws.Tasks()) != 0 {
		t.Errorf("a turn is listed as a task: %v", ws.Tasks())
	}
	if got, err := os.ReadFile(p.BriefFile); err != nil || string(got) != "# turn\n" {
		t.Errorf("brief = %q, %v", got, err)
	}
	if p.ResultFile != filepath.Join(want, workspace.OutDir, workspace.ResultFile) {
		t.Errorf("result file = %q", p.ResultFile)
	}
}

func TestRunsFindsTheRunsOfInitiativesAndRemoveTakesThemAway(t *testing.T) {
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	initiativeID, first, second := uuid.New(), uuid.New(), uuid.New()
	for _, run := range []uuid.UUID{first, second} {
		if _, err := ws.PrepareScratch(initiativeID, run, "x"); err != nil {
			t.Fatal(err)
		}
	}
	refs := ws.Runs()
	if len(refs) != 2 {
		t.Fatalf("Runs = %+v, want the two runs of the initiative", refs)
	}
	for _, ref := range refs {
		if ref.InitiativeID != initiativeID || ref.TaskID != uuid.Nil || (ref.RunID != first && ref.RunID != second) {
			t.Errorf("ref = %+v", ref)
		}
	}
	if err := ws.RemoveInitiativeRun(initiativeID, first); err != nil {
		t.Fatal(err)
	}
	if refs := ws.Runs(); len(refs) != 1 || refs[0].RunID != second {
		t.Errorf("Runs = %+v after the first was removed", refs)
	}
	if err := ws.RemoveInitiativeRun(initiativeID, second); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ws.Root(), "initiatives", initiativeID.String())); err == nil {
		t.Error("the directory of the initiative stays when no turn is left")
	}
	// Removing what is gone is no error.
	if err := ws.RemoveInitiativeRun(initiativeID, second); err != nil {
		t.Errorf("remove twice: %v", err)
	}
}

func TestReadBranches(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", "false")
	testutil.GitRemote(t, "acme", "shop")
	for _, url := range []string{"https://github.com/acme/shop.git", "git@github.com:acme/shop.git"} {
		if err := workspace.ReadBranches(t.Context(), url); err != nil {
			t.Errorf("%s: %v", url, err)
		}
	}
	err := workspace.ReadBranches(t.Context(), "https://github.com/acme/gone.git")
	if err == nil || !strings.Contains(err.Error(), "git ls-remote") || !strings.Contains(err.Error(), "gone.git") {
		t.Errorf("a missing repository: %v", err)
	}
}
