// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

const hostSignOff = "Signed-off-by: Test Runner <runner@example.com>"

// rebaseRig is a task with one pushed commit of Alice on its branch, a second
// clone that stands in for everybody else and a host that can sign.
type rebaseRig struct {
	t        *testing.T
	host     *host
	ws       *workspace.Workspace
	taskID   uuid.UUID
	worktree string
	remote   string
	other    string
	head     string
}

func newRebaseRig(t *testing.T) *rebaseRig {
	t.Helper()
	h := newHost(t)
	testutil.SignWithEnv(t, h.env, testutil.SigningKey(t, t.TempDir()))
	ws := h.workspace(t)
	r := &rebaseRig{t: t, host: h, ws: ws, taskID: uuid.New(), remote: h.remote, other: filepath.Join(t.TempDir(), "other")}
	p, err := ws.Prepare(t.Context(), input(r.taskID, 7))
	if err != nil {
		t.Fatal(err)
	}
	r.worktree = p.Worktree
	r.commit(r.worktree, "feature.txt", "feature\n", "--author=Alice <alice@example.com>")
	if err := push(t.Context(), ws, r.taskID, 7); err != nil {
		t.Fatal(err)
	}
	r.head = r.rev(r.remote, branchOf(7))
	h.git(t, filepath.Dir(r.other), "clone", "--quiet", h.remote, r.other)
	return r
}

func (r *rebaseRig) commit(dir, file, content string, args ...string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
		r.t.Fatal(err)
	}
	r.host.git(r.t, dir, "add", file)
	r.host.git(r.t, dir, append([]string{"commit", "--quiet", "-m", "feat: " + file}, args...)...)
}

func (r *rebaseRig) rev(dir, ref string) string {
	r.t.Helper()
	return strings.TrimSpace(r.host.git(r.t, dir, "rev-parse", ref))
}

// moveBase pushes one commit to main.
func (r *rebaseRig) moveBase(file, content string) {
	r.t.Helper()
	r.host.git(r.t, r.other, "checkout", "--quiet", "main")
	r.commit(r.other, file, content)
	r.host.git(r.t, r.other, "push", "--quiet", "origin", "main")
}

// rebaseElsewhere rebases the branch on the remote onto main, like GitHub does
// without a signature, and returns the new head.
func (r *rebaseRig) rebaseElsewhere(args ...string) string {
	r.t.Helper()
	r.host.git(r.t, r.other, "fetch", "--quiet", "origin")
	r.host.git(r.t, r.other, "checkout", "--quiet", "-B", branchOf(7), "origin/"+branchOf(7))
	r.host.git(r.t, r.other, append([]string{"rebase", "--quiet", "origin/main"}, args...)...)
	r.host.git(r.t, r.other, "push", "--quiet", "--force", "origin", branchOf(7))
	return r.rev(r.remote, branchOf(7))
}

func (r *rebaseRig) rebase() (string, error) {
	return r.ws.RebaseBranch(context.Background(), workspace.RebaseInput{
		TaskID: r.taskID, RepositoryURL: repoURL, Branch: branchOf(7), Base: "main", Head: r.head,
	})
}

// wantSigned checks every commit of the branch on the remote.
func (r *rebaseRig) wantSigned() {
	r.t.Helper()
	shas := strings.Fields(r.host.git(r.t, r.remote, "rev-list", "main.."+branchOf(7)))
	if len(shas) == 0 {
		r.t.Fatal("the branch holds no commit")
	}
	for _, sha := range shas {
		commit := r.host.git(r.t, r.remote, "cat-file", "commit", sha)
		if !strings.Contains(commit, "\ngpgsig ") || strings.Count(commit, hostSignOff) != 1 {
			r.t.Fatalf("commit is not signed and signed off once:\n%s", commit)
		}
	}
}

func (r *rebaseRig) noCheckout() {
	r.t.Helper()
	dir, err := r.ws.TaskDir(r.taskID)
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "rebase")); !os.IsNotExist(err) {
		r.t.Fatalf("the temporary checkout is left: %v", err)
	}
}

func TestRebaseBranchSignsAndPushes(t *testing.T) {
	t.Parallel()
	r := newRebaseRig(t)
	// A commit that already ends with the sign-off of the host keeps one.
	r.commit(r.worktree, "more.txt", "more\n", "--signoff")
	if err := push(t.Context(), r.ws, r.taskID, 7); err != nil {
		t.Fatal(err)
	}
	r.head = r.rev(r.remote, branchOf(7))
	r.moveBase("base.txt", "base\n")

	head, err := r.rebase()
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]string{
		"remote": r.rev(r.remote, branchOf(7)), "local branch": r.rev(r.worktree, branchOf(7)), "worktree": r.rev(r.worktree, "HEAD"),
	} {
		if got != head {
			t.Errorf("%s is at %s, want %s", name, got, head)
		}
	}
	if r.rev(r.remote, head+"~2") != r.rev(r.remote, "main") {
		t.Error("the branch does not sit on the new base")
	}
	if got := r.host.git(t, r.remote, "log", "-1", "--format=%an <%ae>", head+"~1"); strings.TrimSpace(got) != "Alice <alice@example.com>" {
		t.Errorf("author %q", got)
	}
	r.wantSigned()
	r.noCheckout()
	if _, err := r.ws.Prepare(t.Context(), input(r.taskID, 7)); err != nil {
		t.Fatalf("Prepare after the rebase: %v", err)
	}
}

// A secret the agent pushed itself does not go out again with the signed commits.
func TestRebaseBranchRefusesASecretInACommit(t *testing.T) {
	t.Parallel()
	r := newRebaseRig(t)
	r.commit(r.worktree, "key.txt", "ghp_"+strings.Repeat("a1B2", 9)+"\n")
	r.host.git(t, r.worktree, "push", "--quiet", "origin", branchOf(7))
	r.head = r.rev(r.remote, branchOf(7))
	r.moveBase("base.txt", "base\n")

	_, err := r.rebase()
	var refused *workspace.SecretError
	if !errors.As(err, &refused) || len(refused.Findings) != 1 || !refused.Findings[0].Published || refused.Findings[0].Commit != r.head {
		t.Fatalf("got %v, want one finding in the pushed head", err)
	}
	if got := r.rev(r.remote, branchOf(7)); got != r.head {
		t.Errorf("the remote moved from %s to %s", r.head, got)
	}
	r.noCheckout()
}

func TestRebaseBranchRefusesAndChangesNothing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(r *rebaseRig)
		want  string
	}{
		{"a conflict", func(r *rebaseRig) { r.moveBase("feature.txt", "other\n") }, "conflicts"},
		{"signing fails", func(r *rebaseRig) {
			r.moveBase("base.txt", "base\n")
			testutil.SignWithEnv(r.t, r.host.env, filepath.Join(r.t.TempDir(), "missing"))
		}, "git rebase"},
		{"somebody else pushed", func(r *rebaseRig) {
			r.moveBase("base.txt", "base\n")
			r.host.git(r.t, r.other, "checkout", "--quiet", branchOf(7))
			r.commit(r.other, "foreign.txt", "foreign\n")
			r.host.git(r.t, r.other, "push", "--quiet", "origin", branchOf(7))
		}, "changed on the remote"},
		{"uncommitted changes", func(r *rebaseRig) {
			r.moveBase("base.txt", "base\n")
			if err := os.WriteFile(filepath.Join(r.worktree, "feature.txt"), []byte("edited\n"), 0o600); err != nil {
				r.t.Fatal(err)
			}
		}, "not committed"},
		{"a commit that is not pushed", func(r *rebaseRig) {
			r.moveBase("base.txt", "base\n")
			r.commit(r.worktree, "local.txt", "local\n")
		}, "not pushed"},
		{"an empty commit that is not pushed", func(r *rebaseRig) {
			r.moveBase("base.txt", "base\n")
			r.host.git(r.t, r.worktree, "commit", "--quiet", "--allow-empty", "-m", "chore: note")
		}, "not pushed"},
		{"a worktree on another branch", func(r *rebaseRig) {
			r.moveBase("base.txt", "base\n")
			r.host.git(r.t, r.worktree, "checkout", "--quiet", "-b", "aside")
		}, "not on the branch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRebaseRig(t)
			tt.setup(r)
			remote, local := r.rev(r.remote, branchOf(7)), r.rev(r.worktree, "HEAD")
			status := r.host.git(t, r.worktree, "status", "--porcelain")

			_, err := r.rebase()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want an error with %q", err, tt.want)
			}
			if errors.Is(err, workspace.ErrConflict) != (tt.want == "conflicts") {
				t.Errorf("ErrConflict: %v", err)
			}
			if got := r.rev(r.remote, branchOf(7)); got != remote {
				t.Errorf("the remote moved from %s to %s", remote, got)
			}
			if got := r.rev(r.worktree, "HEAD"); got != local {
				t.Errorf("the worktree moved from %s to %s", local, got)
			}
			if got := r.host.git(t, r.worktree, "status", "--porcelain"); got != status {
				t.Errorf("status %q, want %q", got, status)
			}
			r.noCheckout()
		})
	}
}

func TestRebaseBranchWithoutWorktree(t *testing.T) {
	t.Parallel()
	r := newRebaseRig(t)
	r.moveBase("base.txt", "base\n")
	// Another runner directory knows nothing of the task.
	ws := r.host.workspace(t)
	r.ws = ws
	head, err := r.rebase()
	if err != nil {
		t.Fatal(err)
	}
	if got := r.rev(r.remote, branchOf(7)); got != head {
		t.Fatalf("remote at %s, want %s", got, head)
	}
	r.wantSigned()
	if tasks := ws.Tasks(); len(tasks) != 0 {
		t.Fatalf("a task directory is left: %v", tasks)
	}
}

func TestRebaseBranchRunsNoHook(t *testing.T) {
	t.Parallel()
	// post-checkout runs when the temporary checkout is made, pre-rebase when it is rebased.
	for _, name := range []string{"post-checkout", "pre-rebase"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRebaseRig(t)
			r.moveBase("base.txt", "base\n")
			hook := filepath.Join(r.ws.Root(), "mirrors", "example__shop", "hooks", name)
			if err := os.MkdirAll(filepath.Dir(hook), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil { //nolint:gosec // a hook of the test
				t.Fatal(err)
			}
			if _, err := r.rebase(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPrepareTakesOverARebaseMadeElsewhere(t *testing.T) {
	t.Parallel()
	for _, signed := range []bool{false, true} {
		t.Run(map[bool]string{false: "unsigned is signed again", true: "signed stays"}[signed], func(t *testing.T) {
			t.Parallel()
			r := newRebaseRig(t)
			r.moveBase("base.txt", "base\n")
			args := []string{"--no-gpg-sign"}
			if signed {
				args = []string{"--force-rebase", "--gpg-sign", "--signoff"}
			}
			remote := r.rebaseElsewhere(args...)

			if _, err := r.ws.Prepare(t.Context(), input(r.taskID, 7)); err != nil {
				t.Fatal(err)
			}
			if signed && r.rev(r.worktree, "HEAD") != remote {
				t.Fatal("the signed commits of the remote were replaced")
			}
			if err := push(t.Context(), r.ws, r.taskID, 7); err != nil {
				t.Fatal(err)
			}
			r.wantSigned()
			if r.rev(r.remote, branchOf(7)+"~1") != r.rev(r.remote, "main") {
				t.Fatal("the branch does not sit on the new base")
			}
			r.noCheckout()
		})
	}
}

// The push of the merge check replaces a rebase made elsewhere, also when the
// base moved again since.
func TestRebaseBranchAfterARebaseMadeElsewhere(t *testing.T) {
	t.Parallel()
	r := newRebaseRig(t)
	r.moveBase("base.txt", "base\n")
	r.head = r.rebaseElsewhere("--no-gpg-sign")
	r.moveBase("later.txt", "later\n")
	head, err := r.rebase()
	if err != nil {
		t.Fatal(err)
	}
	if r.rev(r.worktree, "HEAD") != head || r.rev(r.remote, head+"~1") != r.rev(r.remote, "main") {
		t.Fatal("the branch does not sit on the new base")
	}
	r.wantSigned()
}

func TestPrepareLeavesForeignWorkToAPerson(t *testing.T) {
	t.Parallel()
	r := newRebaseRig(t)
	r.moveBase("base.txt", "base\n")
	r.rebaseElsewhere("--no-gpg-sign")
	r.commit(r.other, "foreign.txt", "foreign\n")
	r.host.git(t, r.other, "push", "--quiet", "origin", branchOf(7))

	_, err := r.ws.Prepare(t.Context(), input(r.taskID, 7))
	if err == nil || !strings.Contains(err.Error(), "a person must decide") {
		t.Fatalf("got %v", err)
	}
	if got := r.rev(r.worktree, "HEAD"); got != r.head {
		t.Fatalf("the worktree moved to %s", got)
	}
	r.noCheckout()
}

// writeUntracked writes a file into the worktree that git does not track, also
// an ignored one.
func (r *rebaseRig) writeUntracked(name string, ignored bool) string {
	r.t.Helper()
	path := filepath.Join(r.worktree, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("agent work\n"), 0o600); err != nil {
		r.t.Fatal(err)
	}
	if ignored {
		exclude := filepath.Join(r.worktree, ".git", "info", "exclude")
		if err := os.MkdirAll(filepath.Dir(exclude), 0o700); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(exclude, []byte(name+"\n"), 0o600); err != nil {
			r.t.Fatal(err)
		}
		r.host.git(r.t, r.worktree, "check-ignore", "--quiet", name)
	}
	return path
}

// untrackedCases are an untracked file and a file of the new base that cannot
// both be there.
var untrackedCases = []struct {
	name      string
	untracked string
	base      string
	ignored   bool
}{
	{"the same path", "new.txt", "new.txt", false},
	{"an ignored file", "new.txt", "new.txt", true},
	{"a file where the base needs a directory", "new", "new/file.txt", false},
	{"a directory where the base needs a file", "new/agent.txt", "new", false},
}

func (r *rebaseRig) moveBaseTo(path string) {
	r.t.Helper()
	r.host.git(r.t, r.other, "checkout", "--quiet", "main")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(r.other, path)), 0o700); err != nil {
		r.t.Fatal(err)
	}
	r.commit(r.other, path, "main\n")
	r.host.git(r.t, r.other, "push", "--quiet", "origin", "main")
}

func (r *rebaseRig) wantUntouched(path, head string) {
	r.t.Helper()
	if data, err := os.ReadFile(path); err != nil || string(data) != "agent work\n" { //nolint:gosec // a path of the test
		r.t.Errorf("the untracked file holds %q, %v", data, err)
	}
	if got := r.rev(r.worktree, "HEAD"); got != head {
		r.t.Errorf("the worktree moved from %s to %s", head, got)
	}
}

func TestRebaseBranchKeepsUntrackedFiles(t *testing.T) {
	t.Parallel()
	for _, tt := range untrackedCases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRebaseRig(t)
			r.moveBaseTo(tt.base)
			path := r.writeUntracked(tt.untracked, tt.ignored)
			_, err := r.rebase()
			if err == nil || !strings.Contains(err.Error(), "untracked") {
				t.Fatalf("got %v", err)
			}
			if got := r.rev(r.remote, branchOf(7)); got != r.head {
				t.Errorf("the remote moved to %s", got)
			}
			r.wantUntouched(path, r.head)
			r.noCheckout()
		})
	}
}

func TestPrepareTakeoverKeepsUntrackedFiles(t *testing.T) {
	t.Parallel()
	for _, tt := range untrackedCases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRebaseRig(t)
			r.moveBaseTo(tt.base)
			r.rebaseElsewhere("--no-gpg-sign")
			path := r.writeUntracked(tt.untracked, tt.ignored)
			_, err := r.ws.Prepare(t.Context(), input(r.taskID, 7))
			if err == nil || !strings.Contains(err.Error(), "untracked") {
				t.Fatalf("got %v", err)
			}
			r.wantUntouched(path, r.head)
		})
	}
}

// Untracked files that the new base does not write survive the rebase.
func TestRebaseBranchIgnoresOtherUntrackedFiles(t *testing.T) {
	t.Parallel()
	r := newRebaseRig(t)
	r.moveBaseTo("dir/base.txt")
	paths := []string{
		r.writeUntracked("notes.txt", false),
		r.writeUntracked("dir/agent.txt", false),
		r.writeUntracked("cache.bin", true),
	}
	if _, err := r.rebase(); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if data, err := os.ReadFile(path); err != nil || string(data) != "agent work\n" { //nolint:gosec // a path of the test
			t.Errorf("%s holds %q, %v", path, data, err)
		}
	}
}

// A runner without the task reads the default branch from the remote: a pull
// request from the default branch into another one never rewrites it.
func TestRebaseBranchWithoutRecordKeepsTheDefaultBranch(t *testing.T) {
	t.Parallel()
	r := newRebaseRig(t)
	r.host.git(t, r.remote, "symbolic-ref", "HEAD", "refs/heads/main")
	// release holds a commit that main lacks.
	r.host.git(t, r.other, "checkout", "--quiet", "-b", "release", "origin/main")
	r.commit(r.other, "release.txt", "release\n")
	r.host.git(t, r.other, "push", "--quiet", "origin", "release")
	r.moveBase("main.txt", "main\n")
	before := r.rev(r.remote, "main")

	refuse := func(want string) {
		t.Helper()
		ws := r.host.workspace(t)
		_, err := ws.RebaseBranch(t.Context(), workspace.RebaseInput{
			TaskID: uuid.New(), RepositoryURL: repoURL, Branch: "main", Base: "release", Head: before,
		})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("got %v, want an error with %q", err, want)
		}
		if got := r.rev(r.remote, "main"); got != before {
			t.Fatalf("main on the remote moved from %s to %s", before, got)
		}
	}
	refuse("is a base branch")
	// A remote that names no default branch: nothing is rebased.
	r.host.git(t, r.remote, "symbolic-ref", "HEAD", "refs/heads/gone")
	refuse("default branch")
}

func TestRebaseBranchPushesNothingWithoutAConfirmation(t *testing.T) {
	r := newRebaseRig(t)
	r.moveBase("base.txt", "base\n")
	refused := errors.New("not responsible")
	_, err := r.ws.RebaseBranch(t.Context(), workspace.RebaseInput{
		TaskID: r.taskID, RepositoryURL: repoURL, Branch: branchOf(7), Base: "main", Head: r.head,
		BeforePush: func(context.Context) error { return refused },
	})
	if !errors.Is(err, refused) {
		t.Fatalf("RebaseBranch = %v, want the refusal", err)
	}
	if got := r.rev(r.remote, branchOf(7)); got != r.head {
		t.Errorf("the remote moved to %s", got)
	}
}

func TestRebaseBranchPushThatFailedButArrivedCounts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test uses a shell hook")
	}
	r := newRebaseRig(t)
	r.moveBase("base.txt", "base\n")
	// The hook of the mirror pushes the commit itself and then fails the push, as a push does
	// whose answer is lost on the way.
	hook := filepath.Join(r.ws.Root(), "mirrors", "example__shop", "hooks", "pre-push")
	script := "#!/bin/sh\nread -r _ commit ref _\ngit push --quiet --no-verify --force \"$2\" \"$commit:$ref\"\nexit 1\n"
	if err := os.MkdirAll(filepath.Dir(hook), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte(script), 0o700); err != nil { //nolint:gosec // a hook of a test must be executable
		t.Fatal(err)
	}

	head, err := r.rebase()
	if err != nil {
		t.Fatalf("RebaseBranch: %v", err)
	}
	if got := r.rev(r.remote, branchOf(7)); got != head || head == r.head {
		t.Errorf("the remote is at %s, the rebase answered %s", got, head)
	}
}

func TestPublicationChecksRewriteBeforePush(t *testing.T) {
	t.Parallel()
	r := newRebaseRig(t)
	r.moveBase("base.txt", "base\n")
	var asked string
	in := workspace.RebaseInput{TaskID: r.taskID, RepositoryURL: repoURL, Branch: branchOf(7), Base: "main", Head: r.head, Authorize: func(_ context.Context, tip string) error {
		asked = tip
		if got := r.rev(r.remote, branchOf(7)); got != r.head {
			t.Fatal("pushed before confirmation")
		}
		return nil
	}}
	in.Rule.BlockedPaths = []string{"feature.txt"}
	if _, err := r.ws.RebaseBranch(t.Context(), in); err == nil || asked != "" {
		t.Fatal("blocked path reached confirmation")
	}
	in.Rule.BlockedPaths = []string{}
	head, err := r.ws.RebaseBranch(t.Context(), in)
	if err != nil || head == r.head || asked != head || head != r.rev(r.remote, branchOf(7)) {
		t.Fatalf("tip %s confirmation %s error %v", head, asked, err)
	}
	r.wantSigned()
}

func TestPublicationRefusedPushKeepsReviewedTip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell hook")
	}
	t.Parallel()
	r := newRebaseRig(t)
	r.moveBase("base.txt", "base\n")
	hook := filepath.Join(r.remote, "hooks", "pre-receive")
	if err := os.MkdirAll(filepath.Dir(hook), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil { //nolint:gosec // executable test hook
		t.Fatal(err)
	}
	var requested string
	in := workspace.RebaseInput{TaskID: r.taskID, RepositoryURL: repoURL, Branch: branchOf(7), Base: "main", Head: r.head, Authorize: func(_ context.Context, tip string) error { requested = tip; return nil }}
	if _, err := r.ws.RebaseBranch(t.Context(), in); err == nil || requested == "" || requested == r.head {
		t.Fatalf("request %s, error %v", requested, err)
	}
	if got := r.rev(r.remote, branchOf(7)); got != r.head {
		t.Fatal("remote tip changed")
	}
	if got := r.rev(r.worktree, "HEAD"); got != r.head {
		t.Fatal("checkout moved after refusal")
	}
}

func TestPreparedPublicationChecksEveryCommitBeforePush(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, reviewed, edited string
		earlier                bool
	}{
		{"body edit", "First paragraph.\n\nReviewed.", "First paragraph.\n\nChanged.", false},
		{"earlier body edit", "Reviewed.", "Changed.", true},
		{"paragraph break", "First.\n\nSecond.", "First.\nSecond.", false},
		{"body spacing", "One  space.", "One space.", false},
		{"prose", "Example:\nSigned-off-by: Alice\n\nMore text.", "Example:\nSigned-off-by: Bob\n\nMore text.", false},
		{"other trailer", "Body.\n\nReviewed-by: Alice", "Body.\n\nReviewed-by: Bob", false},
		{"added signoff", "Reviewed body.", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newRebaseRig(t)
			r.commit(r.worktree, "body.txt", "body\n", "-m", tc.reviewed)
			if tc.earlier {
				r.commit(r.worktree, "last.txt", "last\n")
			}
			if err := push(t.Context(), r.ws, r.taskID, 7); err != nil {
				t.Fatal(err)
			}
			r.head = r.rev(r.remote, branchOf(7))
			r.moveBase("base.txt", "base\n")
			git := func(args ...string) string {
				t.Helper()
				return r.host.git(t, r.worktree, args...)
			}
			git("fetch", "origin", "main")
			git("rebase", "--signoff", "--gpg-sign", "origin/main")
			if tc.edited != "" {
				last := r.rev(r.worktree, "HEAD")
				if tc.earlier {
					git("reset", "--hard", "HEAD^")
				}
				git("commit", "--amend", "-S", "-s", "-m", "feat: body.txt", "-m", tc.edited)
				if tc.earlier {
					git("cherry-pick", "-S", last)
				}
			} else if strings.Contains(git("log", "-1", "--format=%B", r.head), hostSignOff) ||
				!strings.Contains(git("log", "-1", "--format=%B"), hostSignOff) {
				t.Fatal("expected rebase to add the runner sign-off")
			}
			candidate := r.rev(r.worktree, "HEAD")
			var confirmed string
			in := workspace.RebaseInput{TaskID: r.taskID, Branch: branchOf(7), Base: "main", Head: r.head, Authorize: func(_ context.Context, tip string) error {
				confirmed = tip
				return nil
			}}
			err := r.ws.PushPrepared(t.Context(), in, candidate)
			remote := r.rev(r.remote, branchOf(7))
			if tc.edited == "" {
				if err != nil || confirmed != candidate || remote != candidate {
					t.Fatalf("checked push failed: %v", err)
				}
			} else if err == nil || err.Error() != "the rewritten commits do not satisfy the publication rules" || confirmed != "" || remote != r.head {
				t.Fatalf("error %v, authorized %q, remote %q, reviewed %q", err, confirmed, remote, r.head)
			}
		})
	}
	for _, tc := range []struct {
		name  string
		args  []string
		valid bool
	}{
		{"wrong identity", []string{"-c", "user.name=Other", "commit", "-S", "-s"}, false},
		{"wrong signoff", []string{"commit", "-S", "-m", "Signed-off-by: Other <other@example.com>"}, false},
		{"unsigned", []string{"commit", "--no-gpg-sign", "-s"}, false},
		{"checked retry", []string{"commit", "-S", "-s"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRebaseRig(t)
			r.moveBase("base.txt", "base\n")
			r.host.git(t, r.worktree, "fetch", "origin", "main")
			r.host.git(t, r.worktree, "rebase", "--signoff", "--gpg-sign", "origin/main")
			r.host.git(t, r.worktree, append(tc.args, "--amend", "-m", "feat: feature.txt")...)
			candidate := r.rev(r.worktree, "HEAD")
			var confirmed string
			in := workspace.RebaseInput{TaskID: r.taskID, Branch: branchOf(7), Base: "main", Head: r.head, Authorize: func(_ context.Context, tip string) error {
				confirmed = tip
				return nil
			}}
			err := r.ws.PushPrepared(t.Context(), in, candidate)
			remote := r.rev(r.remote, branchOf(7))
			if tc.valid {
				if err != nil || confirmed != candidate || remote != candidate {
					t.Fatalf("checked push failed: %v", err)
				}
			} else if err == nil || confirmed != "" || remote != r.head {
				t.Fatalf("unchecked push: %v", err)
			}
		})
	}
}

func TestRebaseSignatureHeaders(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, extra string
		keep        bool
	}{
		{"sha256", "gpgsig-sha256 signature", true},
		{"misleading", "gpgsignature unrelated", false},
		{"message", "\ngpgsig signature", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newRebaseRig(t)
			r.moveBase("base.txt", "base\n")
			head := r.rebaseElsewhere("--no-gpg-sign")
			object := r.host.git(t, r.other, "cat-file", "commit", head)
			object = strings.Replace(object, "\n\n", "\n"+tc.extra+"\n\n", 1)
			file := filepath.Join(t.TempDir(), "object")
			if err := os.WriteFile(file, []byte(object), 0o600); err != nil {
				t.Fatal(err)
			}
			tip := strings.TrimSpace(r.host.git(t, r.other, "hash-object", "-w", "-t", "commit", file))
			r.host.git(t, r.other, "push", "--quiet", "--force", "origin", tip+":refs/heads/"+branchOf(7))
			if _, err := r.ws.Prepare(t.Context(), input(r.taskID, 7)); err != nil {
				t.Fatal(err)
			}
			got := r.rev(r.worktree, "HEAD")
			if (got == tip) != tc.keep {
				t.Fatalf("prepared %s, remote %s", got, tip)
			}
			if !tc.keep && !strings.Contains(r.host.git(t, r.worktree, "cat-file", "commit", got), "\ngpgsig ") {
				t.Fatal("missing replacement signature")
			}
		})
	}
}

func TestRebaseHeadSizes(t *testing.T) {
	t.Parallel()
	ws := newHost(t).workspace(t)
	for _, n := range []int{39, 40, 41, 63, 64, 65} {
		for _, digit := range []string{"a", "A", "g"} {
			id := strings.Repeat(digit, n)
			t.Run(id, func(t *testing.T) {
				t.Parallel()
				_, err := ws.RebaseBranch(t.Context(), workspace.RebaseInput{RepositoryURL: repoURL, TaskID: uuid.New(), Branch: "main", Base: "main", Head: id})
				want := "head commit is not valid"
				if digit == "a" && (n == 40 || n == 64) {
					want = "is a base branch"
				}
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("got %v, want %q", err, want)
				}
			})
		}
	}
}
