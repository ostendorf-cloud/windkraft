// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// TestMain gives git of this process a configuration without an identity that
// allows no protocol. The tests run in parallel and each hands the variables of
// its own host to every git call. A call that forgets them does not read the
// configuration of the machine or reach GitHub: where it needs an identity or a
// remote, it fails.
func TestMain(m *testing.M) {
	// Before the variables below, which it would remove.
	testutil.ClearEnvironment()
	config, err := filepath.Abs(filepath.Join("testdata", "gitconfig"))
	if err == nil {
		err = errors.Join(os.Setenv("GIT_CONFIG_GLOBAL", config), os.Setenv("GIT_CONFIG_NOSYSTEM", "1"))
	}
	if err != nil {
		panic(err)
	}
	code := m.Run()
	testutil.Cleanup()
	os.Exit(code)
}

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
	_, err := ws.Push(ctx, taskID, branchOf(number), "main", nil, nil)
	return err
}

func TestPrepareCreatesBranchFromDefault(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	taskID := uuid.New()
	p, err := ws.Prepare(context.Background(), input(taskID, 12))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(h.git(t, p.Worktree, "rev-parse", "--abbrev-ref", "HEAD")); got != "windkraft/12" {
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
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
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
	h.git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
	after, err := ws.Head(ctx, taskID)
	if err != nil || after == before || after != strings.TrimSpace(h.git(t, p.Worktree, "rev-parse", "HEAD")) {
		t.Fatalf("Head after a commit = %q, %v, before %q", after, err, before)
	}
}

func TestUnpushedSeesCommitsThatTheRemoteBranchLacks(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(t *testing.T, h *host, ws *workspace.Workspace, taskID uuid.UUID, worktree string)
		want  bool
	}{
		{"a fresh branch", func(*testing.T, *host, *workspace.Workspace, uuid.UUID, string) {}, false},
		{"a commit on a branch the remote lacks", func(t *testing.T, h *host, _ *workspace.Workspace, _ uuid.UUID, wt string) {
			h.git(t, wt, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
		}, true},
		{"a pushed branch", func(t *testing.T, h *host, ws *workspace.Workspace, id uuid.UUID, wt string) {
			h.git(t, wt, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
			if _, err := ws.Push(context.Background(), id, branchOf(3), "main", nil, nil); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"a pushed branch and one more commit", func(t *testing.T, h *host, ws *workspace.Workspace, id uuid.UUID, wt string) {
			h.git(t, wt, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
			if _, err := ws.Push(context.Background(), id, branchOf(3), "main", nil, nil); err != nil {
				t.Fatal(err)
			}
			h.git(t, wt, "commit", "--quiet", "--allow-empty", "-m", "feat: more")
		}, true},
		{"an empty branch on the remote, moved to a newer default branch", func(t *testing.T, h *host, _ *workspace.Workspace, _ uuid.UUID, wt string) {
			h.git(t, wt, "push", "--quiet", "origin", branchOf(3))
			h.git(t, wt, "commit", "--quiet", "--allow-empty", "-m", "chore: move main")
			h.git(t, wt, "push", "--quiet", "origin", "HEAD:main")
		}, false},
		{"commits on the remote, local branch reset to the default branch", func(t *testing.T, h *host, _ *workspace.Workspace, _ uuid.UUID, wt string) {
			h.git(t, wt, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
			h.git(t, wt, "push", "--quiet", "origin", branchOf(3))
			h.git(t, wt, "reset", "--quiet", "--hard", "origin/main")
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHost(t)
			ws := h.workspace(t)
			ctx := context.Background()
			taskID := uuid.New()
			p, err := ws.Prepare(ctx, input(taskID, 3))
			if err != nil {
				t.Fatal(err)
			}
			tt.setup(t, h, ws, taskID, p.Worktree)
			got, err := ws.Unpushed(ctx, taskID, branchOf(3), "main")
			if err != nil || got != tt.want {
				t.Fatalf("Unpushed = %v, %v, want %v", got, err, tt.want)
			}
		})
	}
}

func TestPushAndFetchExistingBranch(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	ctx := context.Background()
	taskID := uuid.New()
	p, err := ws.Prepare(ctx, input(taskID, 3))
	if err != nil {
		t.Fatal(err)
	}
	h.git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
	if err := push(ctx, ws, taskID, 3); err != nil {
		t.Fatal(err)
	}
	if got := h.git(t, h.remote, "log", "--format=%s", "-1", "windkraft/3"); strings.TrimSpace(got) != "feat: work" {
		t.Fatalf("remote branch has %q", got)
	}

	// Another runner (rebind) fetches the branch from the remote.
	other := h.workspace(t)
	p2, err := other.Prepare(ctx, input(uuid.New(), 3))
	if err != nil {
		t.Fatal(err)
	}
	if got := h.git(t, p2.Worktree, "log", "--format=%s", "-1"); strings.TrimSpace(got) != "feat: work" {
		t.Fatalf("fetched branch has %q", got)
	}
}

func TestPushReplacesARewrittenBranchButNotTheWorkOfSomebodyElse(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	ctx := context.Background()
	taskID := uuid.New()
	p, err := ws.Prepare(ctx, input(taskID, 5))
	if err != nil {
		t.Fatal(err)
	}
	h.git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "style: work")
	if err := push(ctx, ws, taskID, 5); err != nil {
		t.Fatal(err)
	}

	// The agent rewords its commit: the branch no longer contains the remote one.
	h.git(t, p.Worktree, "commit", "--quiet", "--amend", "--allow-empty", "-m", "fix: work")
	if err := push(ctx, ws, taskID, 5); err != nil {
		t.Fatalf("push of the rewritten branch: %v", err)
	}
	if got := h.git(t, h.remote, "log", "--format=%s", "-1", "windkraft/5"); strings.TrimSpace(got) != "fix: work" {
		t.Fatalf("remote branch has %q", got)
	}

	// Somebody else pushes to the branch. The runner has not seen that commit, so its
	// next rewritten push must not remove it.
	other := h.workspace(t)
	otherID := uuid.New()
	p2, err := other.Prepare(ctx, input(otherID, 5))
	if err != nil {
		t.Fatal(err)
	}
	h.git(t, p2.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: of somebody else")
	if err := push(ctx, other, otherID, 5); err != nil {
		t.Fatal(err)
	}
	h.git(t, p.Worktree, "commit", "--quiet", "--amend", "--allow-empty", "-m", "fix: work again")
	if err := push(ctx, ws, taskID, 5); err == nil {
		t.Fatal("the push removed a commit the runner had not seen")
	}
	if got := h.git(t, h.remote, "log", "--format=%s", "-1", "windkraft/5"); strings.TrimSpace(got) != "feat: of somebody else" {
		t.Fatalf("remote branch has %q", got)
	}
}

func TestFetchKeepsUnpushedWork(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	ctx := context.Background()
	taskID := uuid.New()
	p, err := ws.Prepare(ctx, input(taskID, 4))
	if err != nil {
		t.Fatal(err)
	}
	h.git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: local only")
	if _, err := ws.Prepare(ctx, input(taskID, 4)); err != nil {
		t.Fatal(err)
	}
	if got := h.git(t, p.Worktree, "log", "--format=%s", "-1"); strings.TrimSpace(got) != "feat: local only" {
		t.Fatalf("local commit lost: %q", got)
	}
}

func TestCleanup(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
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
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s still exists", path)
		}
	}
	if slices.Contains(ws.Tasks(), taskID) {
		t.Fatal("task still listed")
	}
	repo := filepath.Join(ws.Root(), "mirrors", "example__shop")
	if out := h.git(t, repo, "branch", "--list", "windkraft/5"); strings.TrimSpace(out) != "" {
		t.Fatalf("local branch kept: %q", out)
	}
	// Idempotent.
	if err := ws.Cleanup(ctx, taskID, branchOf(5)); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareErrors(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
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
			t.Parallel()
			in := input(uuid.New(), 9)
			tt.mutate(&in)
			if _, err := ws.Prepare(context.Background(), in); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
	// Nothing leaked outside the root, after the last of the parallel cases.
	t.Cleanup(func() {
		entries, err := os.ReadDir(filepath.Dir(ws.Root()))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Name() == ".." {
				t.Fatal("escaped")
			}
		}
	})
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
	t.Parallel()
	h := newHost(t)
	billing := testutil.AddGitRemoteEnv(t, h.env, "example", "billing")
	testutil.AddGitRemoteEnv(t, h.env, "example", "web")
	ws := h.workspace(t)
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
	if got := strings.TrimSpace(h.git(t, dir, "rev-parse", "--abbrev-ref", "HEAD")); got != "HEAD" {
		t.Fatalf("checkout is not detached: %q", got)
	}

	// A new commit in the remote shows up in the next run.
	seed := t.TempDir()
	h.git(t, seed, "clone", "--quiet", billing, ".")
	if err := os.WriteFile(filepath.Join(seed, "NEW.md"), []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.git(t, seed, "add", "NEW.md")
	h.git(t, seed, "commit", "--quiet", "-m", "feat: new")
	h.git(t, seed, "push", "--quiet", "origin", "main")
	in2 := input(taskID, 7)
	in2.Readonly = readonlyRepos("billing")
	if _, err := ws.Prepare(ctx, in2); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "NEW.md")); err != nil {
		t.Fatal("the second run shows the old state")
	}
	if _, err := os.Stat(filepath.Join(p.ReadonlyDir, "example__web")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("a repository the second run does not list is still there")
	}

	if err := ws.Cleanup(ctx, taskID, branchOf(7)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.ReadonlyDir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the read-only directory is still there")
	}
	for _, key := range []string{"example__billing", "example__web", "example__shop"} {
		list := h.git(t, filepath.Join(ws.Root(), "mirrors", key), "worktree", "list")
		if strings.Count(strings.TrimSpace(list), "\n") != 0 {
			t.Fatalf("worktrees of %s remain:\n%s", key, list)
		}
	}
}

func TestPrepareSkipsAReadonlyRepositoryThatFails(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	testutil.AddGitRemoteEnv(t, h.env, "example", "billing")
	ws := h.workspace(t)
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
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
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
	t.Parallel()
	h := newHost(t)
	ctx := context.Background()
	subject := func(t *testing.T, dir string) string {
		t.Helper()
		return strings.TrimSpace(h.git(t, dir, "log", "--format=%s", "-1"))
	}
	// start gives a runner whose task branch is pushed, and a second workspace that
	// plays the person with the same branch checked out.
	start := func(t *testing.T, number int64) (ws *workspace.Workspace, taskID uuid.UUID, p workspace.Prepared, person *workspace.Workspace, personID uuid.UUID, pp workspace.Prepared) {
		t.Helper()
		ws = h.workspace(t)
		taskID = uuid.New()
		p, err := ws.Prepare(ctx, input(taskID, number))
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(p.Worktree, "work.txt"), "work")
		h.git(t, p.Worktree, "add", "work.txt")
		h.git(t, p.Worktree, "commit", "--quiet", "-m", "style: work")
		if err := push(ctx, ws, taskID, number); err != nil {
			t.Fatal(err)
		}
		person = h.workspace(t)
		personID = uuid.New()
		if pp, err = person.Prepare(ctx, input(personID, number)); err != nil {
			t.Fatal(err)
		}
		return ws, taskID, p, person, personID, pp
	}

	t.Run("a rewrite with the same files replaces the local commits", func(t *testing.T) {
		ws, taskID, p, person, personID, pp := start(t, 11)
		h.git(t, pp.Worktree, "commit", "--quiet", "--amend", "-m", "fix: work")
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
		if got := strings.TrimSpace(h.git(t, h.remote, "log", "--format=%s", "-1", "windkraft/11")); got != "fix: work" {
			t.Fatalf("the remote has %q", got)
		}
	})

	t.Run("a new commit on the remote moves the worktree forward", func(t *testing.T) {
		ws, taskID, p, person, personID, pp := start(t, 12)
		h.git(t, pp.Worktree, "commit", "--quiet", "--allow-empty", "-m", "fix: of a person")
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
		h.git(t, pp.Worktree, "commit", "--quiet", "--all", "--amend", "-m", "fix: work of a person")
		if err := push(ctx, person, personID, 13); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(p.Worktree, "local.txt"), "local")
		h.git(t, p.Worktree, "add", "local.txt")
		h.git(t, p.Worktree, "commit", "--quiet", "-m", "feat: local only")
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
	t.Parallel()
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
	t.Parallel()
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

// Not parallel: ReadBranches reads the environment of this process.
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

func TestRemoteCommitNamesTheTipOfTheRemoteBranch(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	ctx := context.Background()
	taskID := uuid.New()
	p, err := ws.Prepare(ctx, input(taskID, 3))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ws.RemoteCommit(ctx, taskID, branchOf(3)); err != nil || got != "" {
		t.Fatalf("RemoteCommit of a branch that is not on the remote = %q, %v", got, err)
	}
	h.git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
	if err := push(ctx, ws, taskID, 3); err != nil {
		t.Fatal(err)
	}
	h.git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: not pushed")
	want := strings.TrimSpace(h.git(t, h.remote, "rev-parse", "refs/heads/"+branchOf(3)))
	if got, err := ws.RemoteCommit(ctx, taskID, branchOf(3)); err != nil || got != want {
		t.Fatalf("RemoteCommit = %q, %v, want %q", got, err, want)
	}
}

func TestPublicationRequiresCleanAncestor(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	ws := h.workspace(t)
	id := uuid.New()
	ctx := t.Context()
	prep, err := ws.Prepare(ctx, input(id, 12))
	if err != nil {
		t.Fatal(err)
	}
	head, err := ws.Head(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	f := &wire.Start{TaskID: id, RepositoryURL: repoURL, Branch: branchOf(12), DefaultBranch: "main"}
	in := wire.PublicationInput{Head: head, Reason: "Already configured."}
	if _, err := ws.PublicationSubject(ctx, f, in); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(prep.Worktree, "pending"), "pending")
	if _, err := ws.PublicationSubject(ctx, f, in); err == nil {
		t.Fatal("accepted untracked work")
	}
	if err := os.Remove(filepath.Join(prep.Worktree, "pending")); err != nil {
		t.Fatal(err)
	}
	h.git(t, prep.Worktree, "commit", "--allow-empty", "-m", "test: empty")
	in.Head, err = ws.Head(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.PublicationSubject(ctx, f, in); err == nil {
		t.Fatal("accepted a task-only commit")
	}
}

func TestPrivatePictureDirectory(t *testing.T) {
	t.Parallel()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	task, err := ws.TaskDir(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(task, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(task, "pictures")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.PictureDir(id); err == nil {
		t.Fatal("accepted a file")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []os.FileMode{0o755, 0o555, 0} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		if got, err := ws.PictureDir(id); err != nil || got != path {
			t.Fatalf("mode %o: directory %q, error %v", mode, got, err)
		}
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
			t.Fatalf("mode %o became %o, want 700", mode, info.Mode().Perm())
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// The link target stays inside the task, where a root would follow it.
	target := filepath.Join(task, "worktree")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o755); err != nil { //nolint:gosec // the mode shows whether the link was followed
		t.Fatal(err)
	}
	if err := os.Symlink("worktree", path); err != nil {
		t.Skip(err)
	}
	if _, err := ws.PictureDir(id); err == nil {
		t.Fatal("followed a link")
	}
	info, err := os.Lstat(target)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o755 {
		t.Fatalf("the target of the link has mode %o, want 755", info.Mode().Perm())
	}
}

func TestRunsKeepsOwnersAndOrder(t *testing.T) {
	t.Parallel()
	ws := newHost(t).workspace(t)
	task, initiative := uuid.New(), uuid.New()
	var want []workspace.RunRef
	for _, owner := range []struct {
		kind string
		id   uuid.UUID
		ref  workspace.RunRef
	}{
		{"tasks", task, workspace.RunRef{TaskID: task}},
		{"initiatives", initiative, workspace.RunRef{InitiativeID: initiative}},
	} {
		dir := filepath.Join(ws.Root(), owner.kind, owner.id.String(), "runs")
		for _, name := range []string{"bad", uuid.UUID{1}.String(), uuid.UUID{2}.String()} {
			path := filepath.Join(dir, name)
			if err := os.MkdirAll(path, 0o700); err != nil {
				t.Fatal(err)
			}
			if name != "bad" {
				ref := owner.ref
				ref.RunID = uuid.MustParse(name)
				ref.Dir = path
				want = append(want, ref)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, uuid.NewString()), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := ws.Runs(); !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
