// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

// HoldsUnpushed reports whether removing the workspace of a task would lose
// work: the worktree holds a change that is not committed or an untracked file,
// or the clone or the mirror holds a commit of the task that is neither on the
// branch of the task on the remote nor on the default branch there. It fetches
// first. Ignored files do not count. When it cannot tell, it answers true with
// the error: such a workspace stays.
func (w *Workspace) HoldsUnpushed(ctx context.Context, taskID uuid.UUID, branch string) (bool, error) {
	taskDir, err := w.TaskDir(taskID)
	if err != nil {
		return true, err
	}
	worktree := filepath.Join(taskDir, "worktree")
	if _, err := os.Lstat(worktree); errors.Is(err, fs.ErrNotExist) {
		if _, ok := w.readMeta(taskDir); !ok {
			return false, nil // Nothing of the task is here.
		}
	} else if err != nil {
		return true, fmt.Errorf("look for the worktree: %w", err)
	}
	m, ok := w.readMeta(taskDir)
	if !ok || m.Repository == "" || strings.ContainsAny(m.Repository, `/\`) {
		return true, errors.New("the workspace does not name its repository")
	}
	if recorded := m.recordedBranch(); recorded != "" {
		branch = recorded
	}
	// A clone of an earlier release is converted first, under its own lock.
	if _, err := os.Lstat(worktree); err == nil {
		if err := w.upgrade(ctx, taskID); err != nil {
			return true, err
		}
	}
	mirror, err := SafeJoin(w.root, mirrorsDir, m.Repository)
	if err != nil {
		return true, err
	}
	defer w.lock(m.Repository)()
	if err := w.git(ctx, gitFetchTimeout, mirror, "fetch", "--prune", "--quiet", "--", "origin"); err != nil {
		return true, err
	}
	// The commits of the runner that did not reach the remote are on the branch of the mirror.
	if w.refExists(ctx, mirror, "refs/heads/"+branch) {
		if ahead, err := w.hasCommitsBeyondRemote(ctx, mirror, []string{"refs/heads/" + branch}, branch, m.DefaultBranch); ahead || err != nil {
			return true, err
		}
	}
	if _, err := os.Lstat(worktree); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if !isClone(worktree) {
		return true, errors.New("the worktree is not a clone of its own")
	}
	if err := w.syncRefs(ctx, mirror, worktree); err != nil {
		return true, err
	}
	changes, err := w.gitOutput(ctx, gitQuickTimeout, worktree, "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return true, err
	}
	if strings.TrimSpace(changes) != "" {
		return true, nil
	}
	// Every local branch and a stash go with the clone, not only the branch of the task.
	own := []string{"HEAD", "--branches"}
	if w.refExists(ctx, worktree, "refs/stash") {
		own = append(own, "refs/stash")
	}
	ahead, err := w.hasCommitsBeyondRemote(ctx, worktree, own, branch, m.DefaultBranch)
	return ahead || err != nil, err
}

// hasCommitsBeyondRemote reports whether the revisions reach a commit that
// neither the branch of the task nor the default branch of the remote holds.
func (w *Workspace) hasCommitsBeyondRemote(ctx context.Context, dir string, revisions []string, branch, defaultBranch string) (bool, error) {
	args := append([]string{"rev-list", "--max-count=1"}, revisions...)
	args = append(args, "--not")
	for _, name := range []string{branch, defaultBranch} {
		if ref := "refs/remotes/origin/" + name; name != "" && w.refExists(ctx, dir, ref) {
			args = append(args, ref)
		}
	}
	out, err := w.gitOutput(ctx, gitQuickTimeout, dir, append(args, "--")...)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}
