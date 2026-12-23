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
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// interruptedRun is a task whose run ends somewhere in its work, and a clone of
// somebody else of the same remote.
type interruptedRun struct {
	t        *testing.T
	ws       *workspace.Workspace
	in       workspace.PrepareInput
	worktree string
	other    string
}

func newInterruptedRun(t *testing.T, remote string, number int64, branchPushed bool) *interruptedRun {
	t.Helper()
	r := &interruptedRun{t: t, ws: newWorkspace(t), in: named(uuid.New(), number, branchOf(number), branchPushed)}
	p := r.mustPrepare()
	r.worktree = p.Worktree
	r.commit(r.worktree, "work.txt", "work", "feat: work")
	r.other = t.TempDir()
	testutil.Git(t, r.other, "clone", "--quiet", remote, ".")
	return r
}

func (r *interruptedRun) prepare() (workspace.Prepared, error) {
	r.in.RunID = uuid.New()
	return r.ws.Prepare(context.Background(), r.in)
}

func (r *interruptedRun) mustPrepare() workspace.Prepared {
	r.t.Helper()
	p, err := r.prepare()
	if err != nil {
		r.t.Fatalf("Prepare: %v", err)
	}
	return p
}

func (r *interruptedRun) commit(dir, file, content, subject string) {
	r.t.Helper()
	write(r.t, filepath.Join(dir, file), content)
	testutil.Git(r.t, dir, "add", file)
	testutil.Git(r.t, dir, "commit", "--quiet", "-m", subject)
}

// agentPush is a plain push of the agent.
func (r *interruptedRun) agentPush() {
	r.t.Helper()
	testutil.Git(r.t, r.worktree, "push", "--quiet", "origin", "HEAD:refs/heads/"+r.in.Branch)
}

func (r *interruptedRun) amend() {
	r.t.Helper()
	write(r.t, filepath.Join(r.worktree, "work.txt"), "work, rewritten")
	testutil.Git(r.t, r.worktree, "commit", "--quiet", "--all", "--amend", "-m", "feat: work, rewritten")
}

func (r *interruptedRun) somebodyElsePushes() {
	r.t.Helper()
	testutil.Git(r.t, r.other, "fetch", "--quiet", "origin")
	testutil.Git(r.t, r.other, "checkout", "--quiet", "-B", "theirs", "origin/"+r.in.Branch)
	r.commit(r.other, "theirs.txt", "theirs", "fix: of somebody else")
	testutil.Git(r.t, r.other, "push", "--quiet", "origin", "HEAD:refs/heads/"+r.in.Branch)
}

func (r *interruptedRun) head() string {
	r.t.Helper()
	return strings.TrimSpace(testutil.Git(r.t, r.worktree, "rev-parse", "HEAD"))
}

// recordAndRewrite pushes the work, starts a run that records that commit and
// rewrites it. It returns the recorded commit.
func (r *interruptedRun) recordAndRewrite() string {
	r.t.Helper()
	r.agentPush()
	r.mustPrepare()
	recorded := r.head()
	// The other clone needs the commit to push it again later.
	testutil.Git(r.t, r.other, "fetch", "--quiet", "origin")
	r.amend()
	return recorded
}

func (r *interruptedRun) somebodyElseResets(commit string) {
	r.t.Helper()
	testutil.Git(r.t, r.other, "fetch", "--quiet", "origin")
	testutil.Git(r.t, r.other, "push", "--quiet", "--force", "origin", commit+":refs/heads/"+r.in.Branch)
}

// forget removes what the clone and the meta file know about the remote branch,
// as in a worktree from before this record.
func (r *interruptedRun) forget() {
	r.t.Helper()
	if err := os.RemoveAll(filepath.Join(r.worktree, ".git", "logs", "refs", "remotes")); err != nil {
		r.t.Fatal(err)
	}
	meta := filepath.Join(r.ws.Root(), "tasks", r.in.TaskID.String(), "meta.json")
	data, err := os.ReadFile(meta) //nolint:gosec // a file of the test
	if err != nil {
		r.t.Fatal(err)
	}
	stripped := strings.Replace(string(data), `"remote_tip"`, `"forgotten"`, 1)
	if err := os.WriteFile(meta, []byte(stripped), 0o600); err != nil { //nolint:gosec // a file of the test
		r.t.Fatal(err)
	}
}

func TestPrepareAfterAnInterruptedRun(t *testing.T) {
	remote := testutil.GitRemote(t, "example", "shop")
	number := int64(100)
	for _, tc := range []struct {
		name         string
		branchPushed bool
		run          func(r *interruptedRun)
		fails        string
	}{
		{"rebased and not pushed", true, func(r *interruptedRun) {
			r.agentPush()
			r.mustPrepare()
			r.amend()
		}, ""},
		{"pushed by the agent, then rebased", false, func(r *interruptedRun) {
			r.agentPush()
			r.amend()
		}, ""},
		{"somebody else pushed on top", true, func(r *interruptedRun) {
			r.agentPush()
			r.somebodyElsePushes()
			r.amend()
		}, "changed on the remote"},
		{"somebody else pushed and another task fetched it", true, func(r *interruptedRun) {
			r.agentPush()
			r.somebodyElsePushes()
			r.amend()
			if _, err := r.ws.Prepare(context.Background(), input(uuid.New(), 900)); err != nil {
				r.t.Fatal(err)
			}
		}, "changed on the remote"},
		{"somebody else pushed and a failed start saw it", true, func(r *interruptedRun) {
			r.agentPush()
			r.somebodyElsePushes()
			r.amend()
			if _, err := r.prepare(); err == nil {
				r.t.Fatal("the first start did not fail")
			}
		}, "changed on the remote"},
		{"somebody else reset the branch to an older commit", true, func(r *interruptedRun) {
			r.agentPush()
			older := r.head()
			r.commit(r.worktree, "more.txt", "more", "feat: more")
			r.agentPush()
			r.mustPrepare()
			// The task rewrites both commits, so it no longer holds the older one.
			testutil.Git(r.t, r.worktree, "reset", "--quiet", "--soft", "HEAD~2")
			testutil.Git(r.t, r.worktree, "commit", "--quiet", "-m", "feat: both")
			r.somebodyElseResets(older)
		}, "changed on the remote"},
		{"reset to the recorded commit after a push of the runner", true, func(r *interruptedRun) {
			older := r.recordAndRewrite()
			if _, err := r.ws.Push(context.Background(), r.in.TaskID, r.in.Branch, "main", nil); err != nil {
				r.t.Fatal(err)
			}
			r.somebodyElseResets(older)
		}, "changed on the remote"},
		{"reset to the recorded commit after a push of the agent", true, func(r *interruptedRun) {
			older := r.recordAndRewrite()
			testutil.Git(r.t, r.worktree, "push", "--quiet", "--force", "origin", "HEAD:refs/heads/"+r.in.Branch)
			r.somebodyElseResets(older)
		}, "changed on the remote"},
		{"no record and no reflog", true, func(r *interruptedRun) {
			r.agentPush()
			r.amend()
			r.forget()
		}, "changed on the remote"},
	} {
		// The branch numbers keep the cases apart on the shared remote.
		number++
		t.Run(tc.name, func(t *testing.T) {
			r := newInterruptedRun(t, remote, number, tc.branchPushed)
			tc.run(r)
			before := r.head()
			_, err := r.prepare()
			switch {
			case tc.fails == "" && err != nil:
				t.Fatalf("Prepare: %v", err)
			case tc.fails != "" && (err == nil || !strings.Contains(err.Error(), tc.fails)):
				t.Fatalf("Prepare = %v, want %q", err, tc.fails)
			}
			if got := r.head(); got != before {
				t.Errorf("the worktree moved from %s to %s", before, got)
			}
		})
	}
}

func TestPrepareOfAWorktreeStoppedInARebase(t *testing.T) {
	remote := testutil.GitRemote(t, "example", "shop")
	for name, foreign := range map[string]bool{"own": false, "foreign push": true} {
		t.Run(name, func(t *testing.T) {
			number := int64(200 + len(name))
			r := newInterruptedRun(t, remote, number, true)
			r.agentPush()
			// A conflict with a commit on another base stops the rebase.
			testutil.Git(t, r.other, "checkout", "--quiet", "-B", "base", "origin/main")
			r.commit(r.other, "work.txt", "of the base", "feat: base")
			testutil.Git(t, r.other, "push", "--quiet", "origin", "HEAD:refs/heads/"+branchOf(number)+"-base")
			testutil.Git(t, r.worktree, "fetch", "--quiet", "origin")
			if out, err := gitMayFail(t, r.worktree, "rebase", "origin/"+branchOf(number)+"-base"); err == nil {
				t.Fatalf("the rebase had no conflict: %s", out)
			}
			if foreign {
				r.somebodyElsePushes()
			}
			local := testutil.Git(t, r.worktree, "rev-parse", branchOf(number))
			stopped := r.head()

			p, err := r.prepare()
			if foreign {
				if err == nil || !strings.Contains(err.Error(), "middle of a rebase") {
					t.Fatalf("Prepare = %v, want a failure", err)
				}
			} else {
				if err != nil {
					t.Fatalf("Prepare: %v", err)
				}
				brief, err := os.ReadFile(p.BriefFile)
				if err != nil || !strings.Contains(string(brief), "middle of a rebase") {
					t.Errorf("brief = %q, %v", brief, err)
				}
			}
			if r.head() != stopped || testutil.Git(t, r.worktree, "rev-parse", branchOf(number)) != local {
				t.Error("the state of the rebase changed")
			}
			testutil.Git(t, r.worktree, "rebase", "--abort")
		})
	}
}

func gitMayFail(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...) //nolint:gosec // a test helper with fixed programs
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// A reset would move a detached HEAD and leave the branch where it was.
func TestPrepareOfADetachedWorktreeAfterAForeignPush(t *testing.T) {
	remote := testutil.GitRemote(t, "example", "shop")
	r := newInterruptedRun(t, remote, 300, true)
	r.agentPush()
	testutil.Git(t, r.worktree, "checkout", "--quiet", "--detach")
	r.somebodyElsePushes()
	before := r.head()

	if _, err := r.prepare(); err == nil || !strings.Contains(err.Error(), "not on this branch") {
		t.Fatalf("Prepare = %v, want a failure", err)
	}
	if r.head() != before || strings.TrimSpace(testutil.Git(t, r.worktree, "rev-parse", branchOf(300))) != before {
		t.Error("HEAD or the branch moved")
	}
}

// The clone of a task can go missing while the mirror keeps the branch as the
// runner read it last. The new one follows the rules of an existing worktree.
func TestPrepareOfAMissingWorktree(t *testing.T) {
	remote := testutil.GitRemote(t, "example", "shop")
	runnerPushed := func(r *interruptedRun) {
		if _, err := r.ws.Push(context.Background(), r.in.TaskID, r.in.Branch, "main", nil); err != nil {
			r.t.Fatal(err)
		}
	}
	number := int64(400)
	for _, tc := range []struct {
		name         string
		branchPushed bool
		// run returns the commit the new worktree must stand on, empty for the one of the remote.
		run   func(r *interruptedRun) string
		fails string
	}{
		{"somebody else pushed on top", true, func(r *interruptedRun) string {
			r.agentPush()
			r.somebodyElsePushes()
			return ""
		}, ""},
		{"somebody else pushed and the local commit is rewritten", true, func(r *interruptedRun) string {
			r.agentPush()
			r.amend()
			r.mustPrepare() // the runner reads the rewrite
			r.somebodyElsePushes()
			return r.head()
		}, "changed on the remote"},
		{"push of the runner", true, func(r *interruptedRun) string {
			runnerPushed(r)
			return ""
		}, ""},
		{"push of the runner not reported to the server", false, func(r *interruptedRun) string {
			runnerPushed(r)
			return ""
		}, ""},
		{"push of the agent the runner never read", true, func(r *interruptedRun) string {
			r.agentPush()
			return ""
		}, ""},
		{"push of the agent the runner never read, not reported to the server", false, func(r *interruptedRun) string {
			r.agentPush()
			return ""
		}, "does not belong to this task"},
		{"own recorded commit, then a rewrite the runner never read", true, func(r *interruptedRun) string {
			return r.recordAndRewrite()
		}, ""},
		{"somebody else reset the pushed rewrite", true, func(r *interruptedRun) string {
			older := r.recordAndRewrite()
			runnerPushed(r)
			local := r.head()
			r.somebodyElseResets(older)
			return local
		}, "changed on the remote"},
	} {
		number++
		t.Run(tc.name, func(t *testing.T) {
			r := newInterruptedRun(t, remote, number, tc.branchPushed)
			want := tc.run(r)
			r.loseWorktree()

			_, err := r.prepare()
			switch {
			case tc.fails == "" && err != nil:
				t.Fatalf("Prepare: %v", err)
			case tc.fails != "" && (err == nil || !strings.Contains(err.Error(), tc.fails)):
				t.Fatalf("Prepare = %v, want %q", err, tc.fails)
			}
			if tc.fails == "does not belong to this task" {
				return // refused before a worktree is made
			}
			if want == "" {
				want = r.remoteHead()
			}
			if got := r.head(); got != want {
				t.Fatalf("the worktree stands on %s, want %s", got, want)
			}
			if tc.fails != "" {
				return
			}
			if _, err := r.ws.Push(context.Background(), r.in.TaskID, r.in.Branch, "main", nil); err != nil {
				t.Fatalf("Push: %v", err)
			}
			if got := r.remoteHead(); got != want {
				t.Errorf("the remote branch is at %s, want %s", got, want)
			}
		})
	}
}

func TestOwnsRemoteBranchWithoutWorktree(t *testing.T) {
	remote := testutil.GitRemote(t, "example", "shop")
	r := newInterruptedRun(t, remote, 500, true)
	if _, err := r.ws.Push(context.Background(), r.in.TaskID, r.in.Branch, "main", nil); err != nil {
		t.Fatal(err)
	}
	r.loseWorktree()

	if !r.ws.OwnsRemoteBranch(context.Background(), r.in.TaskID, r.in.Branch) {
		t.Error("the pushed branch of the task does not count as its own")
	}
}

// loseWorktree removes the clone of the task and leaves the mirror.
func (r *interruptedRun) loseWorktree() {
	r.t.Helper()
	if err := os.RemoveAll(r.worktree); err != nil {
		r.t.Fatal(err)
	}
}

// remoteHead is the commit of the branch on the remote.
func (r *interruptedRun) remoteHead() string {
	r.t.Helper()
	out := testutil.Git(r.t, r.other, "ls-remote", "origin", "refs/heads/"+r.in.Branch)
	commit, _, _ := strings.Cut(out, "\t")
	return commit
}
