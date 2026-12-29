// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

// rebaseNote is added to the brief of a run that finds its worktree stopped in
// the middle of a rebase.
const rebaseNote = "\n# Worktree\n\nThe worktree of this task is in the middle of a rebase that an earlier run started and did not end. " +
	"Finish it (`git rebase --continue`) or abort it (`git rebase --abort`) before other work.\n"

// ownTip reports whether the commit of the branch on the remote, as the clone
// knows it, was put there or taken over by this task. It needs a meta file that
// names the branch, and one of these: the meta file records the commit, which
// Prepare writes once the worktree holds it, and this clone pushed nothing
// since, or the newest change of the remote-tracking ref is a push from this
// clone. Git records that push whoever made it, the agent or the runner, and
// also when the runner was killed. A fetch of the commit of somebody else
// records another change. ownRepo names the clone to ask.
func (w *Workspace) ownTip(ctx context.Context, repoDir string, m meta, hadMeta bool, branch string) bool {
	if !hadMeta || m.recordedBranch() != branch {
		return false
	}
	remote := "refs/remotes/origin/" + branch
	tip, err := w.revParse(ctx, repoDir, remote)
	if err != nil {
		return false
	}
	// After a push the record is old: a remote back at that commit was reset
	// by somebody else.
	if tip == m.RemoteTip && w.lastPush(ctx, repoDir, remote) == m.LastPush {
		return true
	}
	return w.updatedByPush(ctx, repoDir, remote, tip)
}

func (w *Workspace) updatedByPush(ctx context.Context, repoDir, remote, tip string) bool {
	out, err := w.gitOutput(ctx, gitQuickTimeout, repoDir, "log", "--walk-reflogs", "--max-count=1", "--format=%H %gs", remote, "--")
	return err == nil && strings.TrimSpace(out) == tip+" update by push"
}

// ownRepo is where ownTip reads the branch of a task: its clone, or the mirror
// when the clone is gone. The mirror knows the pushes of the runner, not those
// of an agent: such a branch then counts as the task's own only when the branch
// in the mirror holds it.
func ownRepo(mirror, clone string) string {
	if _, err := os.Lstat(filepath.Join(clone, ".git")); err != nil {
		return mirror
	}
	return clone
}

// lastPush names the newest push from this clone that the reflog of the
// remote-tracking ref holds, by its commit and time. It is empty without one.
func (w *Workspace) lastPush(ctx context.Context, worktree, remote string) string {
	out, err := w.gitOutput(ctx, gitQuickTimeout, worktree, "log", "--walk-reflogs", "--grep-reflog=^update by push$",
		"--max-count=1", "--date=unix", "--format=%H %gd", remote, "--")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// OwnsRemoteBranch reports whether the branch of a task is on the remote and is
// the task's own, so a run that ends without a result can still report a push.
func (w *Workspace) OwnsRemoteBranch(ctx context.Context, taskID uuid.UUID, branch string) bool {
	taskDir, err := w.TaskDir(taskID)
	if err != nil {
		return false
	}
	m, ok := w.readMeta(taskDir)
	if !ok {
		return false
	}
	mirror, err := SafeJoin(w.root, mirrorsDir, m.Repository)
	return err == nil && w.ownTip(ctx, ownRepo(mirror, filepath.Join(taskDir, "worktree")), m, ok, branch)
}

// rebasing reports whether a rebase stopped in the worktree.
func (w *Workspace) rebasing(ctx context.Context, worktree string) (bool, error) {
	for _, name := range []string{"rebase-merge", "rebase-apply"} {
		out, err := w.gitOutput(ctx, gitQuickTimeout, worktree, "rev-parse", "--git-path", name)
		if err != nil {
			return false, err
		}
		dir := strings.TrimSpace(out)
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(worktree, dir)
		}
		if _, err := os.Stat(dir); err == nil {
			return true, nil
		}
	}
	return false, nil
}

// recordRemoteTip writes the commit of the remote branch into the meta file,
// when the local branch holds it. Call it only after the worktree was brought in
// line with the remote: a commit that was only fetched is never recorded.
func (w *Workspace) recordRemoteTip(ctx context.Context, worktree, taskDir string, m meta) error {
	remote := "refs/remotes/origin/" + m.Branch
	tip, err := w.revParse(ctx, worktree, remote)
	if err != nil || !w.isAncestor(ctx, worktree, tip, "refs/heads/"+m.Branch) {
		return nil //nolint:nilerr // Without a remote branch there is nothing to record.
	}
	push := w.lastPush(ctx, worktree, remote)
	if tip == m.RemoteTip && push == m.LastPush {
		return nil
	}
	m.RemoteTip, m.LastPush = tip, push
	return writeJSON(filepath.Join(taskDir, "meta.json"), m)
}
