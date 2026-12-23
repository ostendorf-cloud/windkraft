// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// pushRuleRig is a worktree of task 5 with the default branch fetched.
func pushRuleRig(t *testing.T) (ws *workspace.Workspace, taskID uuid.UUID, worktree string) {
	t.Helper()
	testutil.GitRemote(t, "example", "shop")
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	taskID = uuid.New()
	p, err := ws.Prepare(context.Background(), input(taskID, 5))
	if err != nil {
		t.Fatal(err)
	}
	return ws, taskID, p.Worktree
}

func commitFile(t *testing.T, dir, name, message string, args ...string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(message), 0o600); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, dir, "add", "--", name)
	testutil.Git(t, dir, append([]string{"-c", "commit.gpgsign=false", "commit", "--quiet", "-m", message}, args...)...)
}

func TestCheckPushRuleAllowsAnEmptyRule(t *testing.T) {
	ws, taskID, worktree := pushRuleRig(t)
	commitFile(t, worktree, "secrets/token", "feat: x")
	got, err := ws.CheckPushRule(context.Background(), taskID, branchOf(5), "main", wire.PushRule{BlockedPaths: []string{}})
	if err != nil || len(got) != 0 {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestCheckPushRuleSignoff(t *testing.T) {
	ws, taskID, worktree := pushRuleRig(t)
	rule := wire.PushRule{RequireSignoff: true, BlockedPaths: []string{}}
	ctx := context.Background()

	got, err := ws.CheckPushRule(ctx, taskID, branchOf(5), "main", rule)
	if err != nil || len(got) != 0 {
		t.Fatalf("a branch without commits: %q, %v", got, err)
	}
	commitFile(t, worktree, "a.txt", "feat: signed off", "-s")
	if got, err = ws.CheckPushRule(ctx, taskID, branchOf(5), "main", rule); err != nil || len(got) != 0 {
		t.Fatalf("a signed off commit: %q, %v", got, err)
	}
	commitFile(t, worktree, "b.txt", "feat: no sign-off")
	head := strings.TrimSpace(testutil.Git(t, worktree, "rev-parse", "HEAD"))
	got, err = ws.CheckPushRule(ctx, taskID, branchOf(5), "main", rule)
	if err != nil || len(got) != 1 || !strings.Contains(got[0], "Signed-off-by") || !strings.Contains(got[0], head[:12]) {
		t.Fatalf("got %q, %v", got, err)
	}
	if strings.Contains(got[0], strings.TrimSpace(testutil.Git(t, worktree, "rev-parse", "HEAD~1"))[:12]) {
		t.Errorf("the signed off commit is named: %q", got)
	}
}

func TestCheckPushRuleSignature(t *testing.T) {
	ws, taskID, worktree := pushRuleRig(t)
	commitFile(t, worktree, "a.txt", "feat: unsigned")
	head := strings.TrimSpace(testutil.Git(t, worktree, "rev-parse", "HEAD"))
	got, err := ws.CheckPushRule(context.Background(), taskID, branchOf(5), "main", wire.PushRule{RequireSignature: true, BlockedPaths: []string{}})
	if err != nil || len(got) != 1 || !strings.Contains(got[0], "not signed") || !strings.Contains(got[0], head[:12]) {
		t.Fatalf("got %q, %v", got, err)
	}
	// The same commit passes when the rule does not ask for a signature.
	got, err = ws.CheckPushRule(context.Background(), taskID, branchOf(5), "main", wire.PushRule{RequireSignoff: false, BlockedPaths: []string{"nothing"}})
	if err != nil || len(got) != 0 {
		t.Fatalf("got %q, %v", got, err)
	}
}

// The agent can write its clone: nothing there hides a commit from the rule.
func TestCheckPushRuleIgnoresTheDefaultBranchOfTheClone(t *testing.T) {
	ws, taskID, worktree := pushRuleRig(t)
	commitFile(t, worktree, "a.txt", "feat: no sign-off")
	testutil.Git(t, worktree, "update-ref", "refs/remotes/origin/main", "HEAD")
	got, err := ws.CheckPushRule(context.Background(), taskID, branchOf(5), "main", wire.PushRule{RequireSignoff: true, BlockedPaths: []string{}})
	if err != nil || len(got) != 1 {
		t.Fatalf("got %q, %v", got, err)
	}
}

// A host set up by hand lists no allowed signers: git log then shows a signature of SSH like none.
func TestCheckPushRuleAcceptsASignatureOfSSHWithoutAllowedSigners(t *testing.T) {
	keygen, err := exec.LookPath("ssh-keygen")
	if err != nil {
		t.Skip("ssh-keygen is not installed")
	}
	ws, taskID, worktree := pushRuleRig(t)
	key := filepath.Join(t.TempDir(), "key")
	if out, err := exec.CommandContext(t.Context(), keygen, "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil { //nolint:gosec // a key of the test
		t.Fatalf("ssh-keygen: %v: %s", err, out)
	}
	testutil.Git(t, worktree, "-c", "gpg.format=ssh", "-c", "user.signingkey="+filepath.ToSlash(key), "commit", "--quiet", "--allow-empty", "-S", "-m", "feat: signed with SSH")
	rule := wire.PushRule{RequireSignature: true, BlockedPaths: []string{}}
	got, err := ws.CheckPushRule(context.Background(), taskID, branchOf(5), "main", rule)
	if err != nil || len(got) != 0 {
		t.Fatalf("a commit signed with SSH: %q, %v", got, err)
	}
	// A message that looks like a header is no signature.
	commitFile(t, worktree, "a.txt", "feat: unsigned\n\ngpgsig -----BEGIN SSH SIGNATURE-----")
	head := strings.TrimSpace(testutil.Git(t, worktree, "rev-parse", "HEAD"))
	got, err = ws.CheckPushRule(context.Background(), taskID, branchOf(5), "main", rule)
	if err != nil || len(got) != 1 || got[0] != "commits that are not signed: "+head[:12] {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestCheckPushRuleBlockedPaths(t *testing.T) {
	ws, taskID, worktree := pushRuleRig(t)
	rule := wire.PushRule{BlockedPaths: []string{"secrets/", "*.pem", "!public.pem"}}
	ctx := context.Background()
	commitFile(t, worktree, "src/main.go", "feat: code")
	commitFile(t, worktree, "keys/public.pem", "feat: a public key")
	if got, err := ws.CheckPushRule(ctx, taskID, branchOf(5), "main", rule); err != nil || len(got) != 0 {
		t.Fatalf("allowed paths: %q, %v", got, err)
	}
	commitFile(t, worktree, "secrets/token", "feat: a token")
	commitFile(t, worktree, "keys/server.pem", "feat: a private key")
	got, err := ws.CheckPushRule(ctx, taskID, branchOf(5), "main", rule)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, want := range []string{"secrets/token", "keys/server.pem"} {
		if !strings.Contains(got[0], want) {
			t.Errorf("%q does not name %q", got[0], want)
		}
	}
	if strings.Contains(got[0], "main.go") || strings.Contains(got[0], "public.pem") {
		t.Errorf("an allowed path is named: %q", got[0])
	}
}

func TestCheckPushRuleNamesTenAndCountsTheRest(t *testing.T) {
	ws, taskID, worktree := pushRuleRig(t)
	for i := range 12 {
		commitFile(t, worktree, "secrets/f"+string(rune('a'+i)), "feat: x")
	}
	got, err := ws.CheckPushRule(context.Background(), taskID, branchOf(5), "main", wire.PushRule{BlockedPaths: []string{"secrets/"}})
	if err != nil || len(got) != 1 || !strings.Contains(got[0], "and 2 more") {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestCheckPushRuleReportsEveryRuleThatIsBroken(t *testing.T) {
	ws, taskID, worktree := pushRuleRig(t)
	commitFile(t, worktree, "secrets/token", "feat: x")
	got, err := ws.CheckPushRule(context.Background(), taskID, branchOf(5), "main", wire.PushRule{
		RequireSignoff: true, RequireSignature: true, BlockedPaths: []string{"secrets/"},
	})
	if err != nil || len(got) != 3 {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestCheckPushRuleRefusesWhatItCannotCheck(t *testing.T) {
	ws, taskID, _ := pushRuleRig(t)
	ctx := context.Background()
	rule := wire.PushRule{RequireSignoff: true, BlockedPaths: []string{}}
	if _, err := ws.CheckPushRule(ctx, taskID, branchOf(5), "--output=x", rule); err == nil {
		t.Error("a default branch that looks like an option")
	}
	if _, err := ws.CheckPushRule(ctx, taskID, branchOf(5), "nothing", rule); err == nil {
		t.Error("a default branch the runner does not know")
	}
	if _, err := ws.CheckPushRule(ctx, uuid.New(), branchOf(5), "main", rule); err == nil {
		t.Error("a task without a worktree")
	}
	if _, err := ws.CheckPushRule(ctx, taskID, branchOf(5), "main", wire.PushRule{BlockedPaths: []string{"a\nb"}}); err == nil {
		t.Error("a pattern with a line break")
	}
}

func TestCheckPushRuleSeesABlockedFileThatALaterCommitRemoves(t *testing.T) {
	ws, taskID, worktree := pushRuleRig(t)
	rule := wire.PushRule{BlockedPaths: []string{".env", "secrets/"}}
	commitFile(t, worktree, ".env", "feat: a key by mistake")
	commitFile(t, worktree, "secrets/token", "feat: another one")
	testutil.Git(t, worktree, "rm", "--quiet", "--", ".env", "secrets/token")
	testutil.Git(t, worktree, "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "fix: remove them again")
	// The net change of the branch is empty, but the history that a push publishes holds both files.
	if out := strings.TrimSpace(testutil.Git(t, worktree, "diff", "--name-only", "refs/remotes/origin/main...HEAD")); out != "" {
		t.Fatalf("the test needs an empty net change, got %q", out)
	}
	got, err := ws.CheckPushRule(context.Background(), taskID, branchOf(5), "main", rule)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, want := range []string{".env", "secrets/token"} {
		if !strings.Contains(got[0], want) {
			t.Errorf("%q does not name %q", got[0], want)
		}
	}
	if strings.Count(got[0], ".env") != 1 {
		t.Errorf("a path that two commits touch is named twice: %q", got[0])
	}
}

func TestCheckPushRuleNamesAPathOnceThatManyCommitsChange(t *testing.T) {
	ws, taskID, worktree := pushRuleRig(t)
	commitFile(t, worktree, "secrets/token", "feat: one")
	commitFile(t, worktree, "secrets/token", "feat: two")
	got, err := ws.CheckPushRule(context.Background(), taskID, branchOf(5), "main", wire.PushRule{BlockedPaths: []string{"secrets/"}})
	if err != nil || len(got) != 1 || strings.Count(got[0], "secrets/token") != 1 {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestCheckPushRuleSeesAFileThatAMergeCommitAdds(t *testing.T) {
	ws, taskID, worktree := pushRuleRig(t)
	rule := wire.PushRule{BlockedPaths: []string{"secrets/", "from-main.txt"}}
	commitFile(t, worktree, "a.txt", "feat: on the branch")
	// The default branch moves on with a file of its own, which the merge brings in.
	testutil.Git(t, worktree, "checkout", "--quiet", "-b", "other", "origin/main")
	commitFile(t, worktree, "from-main.txt", "feat: on main")
	testutil.Git(t, worktree, "push", "--quiet", "origin", "other:main")
	testutil.Git(t, worktree, "fetch", "--quiet", "origin")
	testutil.Git(t, worktree, "checkout", "--quiet", "windkraft/5")
	testutil.Git(t, worktree, "-c", "commit.gpgsign=false", "merge", "--quiet", "--no-ff", "--no-commit", "origin/main")
	commitFile(t, worktree, "secrets/token", "Merge main")
	got, err := ws.CheckPushRule(context.Background(), taskID, branchOf(5), "main", rule)
	if err != nil || len(got) != 1 || !strings.Contains(got[0], "secrets/token") {
		t.Fatalf("got %q, %v", got, err)
	}
	if strings.Contains(got[0], "from-main.txt") {
		t.Errorf("a file of the default branch is named: %q", got[0])
	}
}

func TestNewCommitsLeavesOutTheDefaultBranch(t *testing.T) {
	ws, taskID, worktree := pushRuleRig(t)
	ctx := context.Background()
	start, err := ws.Head(ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, worktree, "checkout", "--quiet", "-b", "other", "origin/main")
	commitFile(t, worktree, "from-main.txt", "feat: on main")
	testutil.Git(t, worktree, "push", "--quiet", "origin", "other:main")
	testutil.Git(t, worktree, "fetch", "--quiet", "origin")
	testutil.Git(t, worktree, "checkout", "--quiet", "--detach", "origin/main")
	if n, err := ws.NewCommits(ctx, taskID, branchOf(5), "main", start); err != nil || n != 0 {
		t.Errorf("a look at the newer default branch counts %d commits, %v", n, err)
	}
	commitFile(t, worktree, "b.txt", "feat: a commit of the step")
	if n, err := ws.NewCommits(ctx, taskID, branchOf(5), "main", start); err != nil || n != 1 {
		t.Errorf("a commit of the step counts %d, %v", n, err)
	}
}

func TestCheckPushRuleReadsTheNegatedClassOfGitignore(t *testing.T) {
	ws, taskID, worktree := pushRuleRig(t)
	commitFile(t, worktree, "a.key", "feat: allowed")
	commitFile(t, worktree, "keys/b.key", "feat: blocked")
	got, err := ws.CheckPushRule(context.Background(), taskID, branchOf(5), "main", wire.PushRule{BlockedPaths: []string{"[!a].key"}})
	if err != nil || len(got) != 1 || !strings.Contains(got[0], "keys/b.key") || strings.Contains(got[0], " a.key") {
		t.Fatalf("got %q, %v", got, err)
	}
}
