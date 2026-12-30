// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/secrets"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// ErrConflict is returned when a branch cannot be rebased without resolving a conflict.
var ErrConflict = errors.New("the rebase has conflicts")

var commitSHA = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// rebaseOptions switch off the hooks and the settings of the host that change
// what a rebase does. The hooks ran when the commits were made.
var rebaseOptions = []string{
	"-c", "core.hooksPath=/dev/null", "-c", "rebase.autoStash=false",
	"-c", "rebase.updateRefs=false", "-c", "rebase.autoSquash=false",
}

// rebase applies the commits of head that base lacks onto base, in a temporary
// detached checkout under the task directory, and returns the new commit. With
// sign it signs and signs off every commit as the git user of the host. The
// worktree of the task and every branch stay as they are.
func (w *Workspace) rebase(ctx context.Context, repoDir, taskDir, head, base string, sign bool) (string, error) {
	checkout := filepath.Join(taskDir, "rebase")
	w.removeCheckout(ctx, repoDir, checkout)
	if _, err := os.Stat(taskDir); err != nil {
		// A runner without this task keeps no empty directory of it.
		defer func() { _ = os.Remove(taskDir) }()
	}
	// The cleanup also runs when the check was canceled.
	defer w.removeCheckout(context.WithoutCancel(ctx), repoDir, checkout)
	if err := os.MkdirAll(taskDir, 0o700); err != nil {
		return "", fmt.Errorf("create task directory: %w", err)
	}
	if err := w.hooklessGit(ctx, gitQuickTimeout, repoDir, "worktree", "add", "--detach", "--quiet", "--", checkout, head); err != nil {
		return "", err
	}
	args := []string{"rebase", "--quiet", "--no-gpg-sign", "--force-rebase", base}
	if sign {
		args = []string{"rebase", "--quiet", "--signoff", "--gpg-sign", "--force-rebase", base}
	}
	if err := w.hooklessGit(ctx, gitRebaseTimeout, checkout, args...); err != nil {
		unmerged, lsErr := w.gitOutput(ctx, gitQuickTimeout, checkout, "ls-files", "--unmerged")
		if lsErr == nil && unmerged != "" {
			return "", ErrConflict
		}
		return "", err
	}
	return w.revParse(ctx, checkout, "HEAD")
}

// refuseOverwrite fails when a reset of the worktree to target would replace or
// remove an untracked file, ignored or not. git reset --hard does that without a
// word, and git diff does not show such a file.
func (w *Workspace) refuseOverwrite(ctx context.Context, worktree, target string) error {
	added, err := w.gitOutput(ctx, gitQuickTimeout, worktree, "diff", "--name-only", "--no-renames", "--diff-filter=A", "-z", "HEAD", target)
	if err != nil || added == "" {
		return err
	}
	untracked, err := w.gitOutput(ctx, gitQuickTimeout, worktree, "ls-files", "--others", "-z")
	if err != nil {
		return err
	}
	// git sets core.ignorecase on a file system that does not tell case apart.
	// The call fails when it is not set.
	ignoreCase, _ := w.gitOutput(ctx, gitQuickTimeout, worktree, "config", "--get", "core.ignorecase")
	fold := func(p string) string {
		if strings.TrimSpace(ignoreCase) == "true" {
			return strings.ToLower(p)
		}
		return p
	}
	// The files target adds, and the directories they need.
	files, dirs := map[string]bool{}, map[string]bool{}
	for _, p := range strings.Split(strings.TrimSuffix(added, "\x00"), "\x00") {
		p = fold(p)
		files[p] = true
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	for _, name := range strings.Split(strings.TrimSuffix(untracked, "\x00"), "\x00") {
		// A repository inside the worktree is listed with a slash at its end.
		p := fold(strings.TrimSuffix(name, "/"))
		inTheWay := files[p] || dirs[p]
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			inTheWay = inTheWay || files[d]
		}
		if inTheWay {
			return fmt.Errorf("the worktree of the task holds the untracked file %q, which the new commits of the branch would overwrite", name)
		}
	}
	return nil
}

// hooklessGit runs a git command with rebaseOptions in front of it.
func (w *Workspace) hooklessGit(ctx context.Context, timeout time.Duration, dir string, args ...string) error {
	for _, a := range args {
		if !safeGitArg(a) {
			return fmt.Errorf("git %s: refused an argument that could be read as an option", args[0])
		}
	}
	_, err := w.run(ctx, timeout, dir, args[0], nil, nil, slices.Concat(rebaseOptions, args))
	return err
}

func (w *Workspace) revParse(ctx context.Context, dir, ref string) (string, error) {
	out, err := w.gitOutput(ctx, gitQuickTimeout, dir, "rev-parse", "--verify", ref)
	return strings.TrimSpace(out), err
}

// rebasedElsewhere looks for a rebase of the local commits onto a newer commit
// of the default branch, made by somebody else, for example by GitHub. It
// returns the commit the worktree moves to: the remote branch, or a signed copy
// of it when one of its commits has no signature. It returns no commit and no
// error when the remote branch holds anything else than the local commits.
func (w *Workspace) rebasedElsewhere(ctx context.Context, repoDir, taskDir, local, remote, defaultBranch string) (string, error) {
	main := "refs/remotes/origin/" + defaultBranch
	if !wire.ValidBranch(defaultBranch) || !w.refExists(ctx, repoDir, main) {
		return "", nil
	}
	mergeBase := func(a, b string) string {
		out, err := w.gitOutput(ctx, gitQuickTimeout, repoDir, "merge-base", a, b)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(out)
	}
	base, localBase := mergeBase(remote, main), mergeBase(local, main)
	if base == "" || localBase == "" || base == localBase ||
		!w.isAncestor(ctx, repoDir, localBase, base) {
		return "", nil
	}
	replayed, err := w.rebase(ctx, repoDir, taskDir, local, base, false)
	if errors.Is(err, ErrConflict) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if w.git(ctx, gitQuickTimeout, repoDir, "diff", "--quiet", replayed, remote) != nil {
		return "", nil
	}
	signed, err := w.allSigned(ctx, repoDir, base, remote)
	if err != nil {
		return "", err
	}
	if signed {
		return w.revParse(ctx, repoDir, remote)
	}
	return w.rebase(ctx, repoDir, taskDir, remote, base, true)
}

// remoteDefaultBranch is the branch HEAD of the remote points at.
func (w *Workspace) remoteDefaultBranch(ctx context.Context, repoDir string) (string, error) {
	out, err := w.gitOutput(ctx, gitPushTimeout, repoDir, "ls-remote", "--symref", "--", "origin", "HEAD")
	if err != nil {
		return "", fmt.Errorf("read the default branch of the remote: %w", err)
	}
	for line := range strings.Lines(out) {
		if ref, ok := strings.CutPrefix(line, "ref: refs/heads/"); ok {
			if name, _, ok := strings.Cut(ref, "\t"); ok && wire.ValidBranch(name) {
				return name, nil
			}
		}
	}
	return "", errors.New("the remote names no default branch, so no branch is rebased")
}

// isAncestor reports whether part is an ancestor of whole, or the same commit.
func (w *Workspace) isAncestor(ctx context.Context, dir, part, whole string) bool {
	return w.git(ctx, gitQuickTimeout, dir, "merge-base", "--is-ancestor", part, whole) == nil
}

// allSigned reports whether every commit of head that base lacks has a
// signature. It does not verify the signatures.
func (w *Workspace) allSigned(ctx context.Context, repoDir, base, head string) (bool, error) {
	out, err := w.gitOutput(ctx, gitQuickTimeout, repoDir, "rev-list", base+".."+head)
	if err != nil {
		return false, err
	}
	for _, sha := range strings.Fields(out) {
		commit, err := w.gitOutput(ctx, gitQuickTimeout, repoDir, "cat-file", "commit", sha)
		if err != nil {
			return false, err
		}
		header, _, _ := strings.Cut(commit, "\n\n")
		if !strings.Contains(header, "\ngpgsig") {
			return false, nil
		}
	}
	return true, nil
}

// RebaseInput names the branch of a task and the base it is rebased onto.
type RebaseInput struct {
	TitlePattern  string
	TitleLimit    int
	TaskID        uuid.UUID
	RepositoryURL string
	Branch        string
	Base          string
	// Head is the commit the branch must be at on the remote.
	Head string
	// Secrets is what the push check searches for beside the patterns.
	Secrets *secrets.Set
	// BeforePush is called right before the push. An error stops it.
	BeforePush func(context.Context) error
	// Authorize checks the exact rewritten tip for a publication run.
	Authorize func(context.Context, string) error
	Rule      wire.PushRule
}

// RebaseBranch rebases the branch of a task onto its base, signs and signs off
// every commit as the git user of the host, and pushes the result. The push
// replaces the remote branch only while it is at the expected head. It returns
// the new head. ErrConflict tells that the branch does not apply to the base.
//
// Uncommitted changes and commits that are not pushed are never discarded: they
// end the call before anything is pushed. A secret in a commit of the branch
// ends it too, with a *SecretError, like Push.
func (w *Workspace) RebaseBranch(ctx context.Context, in RebaseInput) (string, error) {
	repo, err := wire.ParseRepository(in.RepositoryURL)
	if err != nil {
		return "", err
	}
	if !wire.ValidBranch(in.Branch) || !wire.ValidBranch(in.Base) || !commitSHA.MatchString(in.Head) {
		return "", errors.New("branch, base branch or head commit is not valid")
	}
	repoDir, err := w.repoDir(repo)
	if err != nil {
		return "", err
	}
	taskDir, err := w.TaskDir(in.TaskID)
	if err != nil {
		return "", err
	}
	recorded, defaultBranch, known := w.TaskBranch(in.TaskID)
	if known && recorded != in.Branch {
		return "", fmt.Errorf("the pull request is on the branch %s, the task is on %s", in.Branch, recorded)
	}
	baseBranch := fmt.Errorf("the branch %s is a base branch and is not rebased", in.Branch)
	if in.Branch == in.Base || in.Branch == defaultBranch {
		return "", baseBranch
	}

	defer w.lock(repo.Key())()

	if err := w.ensureClone(ctx, repoDir, in.RepositoryURL); err != nil {
		return "", err
	}
	worktree := filepath.Join(taskDir, "worktree")
	if m, ok := w.readMeta(taskDir); ok && m.Repository == repo.Key() {
		if err := w.prepareClone(ctx, m, repoDir, worktree, in.RepositoryURL); err != nil {
			return "", err
		}
		if isClone(worktree) {
			if err := w.syncRefs(ctx, repoDir, worktree); err != nil {
				return "", err
			}
		}
	}
	// A runner without a record of the task asks the remote. The base of the
	// pull request says nothing about which branch is the default one.
	if defaultBranch == "" {
		if defaultBranch, err = w.remoteDefaultBranch(ctx, repoDir); err != nil {
			return "", err
		}
		if in.Branch == defaultBranch {
			return "", baseBranch
		}
	}
	remote, base := "refs/remotes/origin/"+in.Branch, "refs/remotes/origin/"+in.Base
	if at, err := w.revParse(ctx, repoDir, remote); err != nil || at != in.Head {
		return "", fmt.Errorf("the branch %s changed on the remote: it is not at %s any more", in.Branch, in.Head)
	}
	local := "refs/heads/" + in.Branch
	hasWorktree := isClone(worktree)
	hasLocal := w.refExists(ctx, repoDir, local)
	if hasWorktree {
		// The reset after the push moves whatever the worktree has checked out.
		on, err := w.gitOutput(ctx, gitQuickTimeout, worktree, "symbolic-ref", "--quiet", "HEAD")
		if err != nil || strings.TrimSpace(on) != local {
			return "", fmt.Errorf("the worktree of the task is not on the branch %s", in.Branch)
		}
		if err := w.syncWithRemote(ctx, repoDir, taskDir, worktree, in.Branch, defaultBranch, false); err != nil {
			return "", err
		}
		if err := w.git(ctx, gitQuickTimeout, worktree, "diff", "--quiet", "HEAD"); err != nil {
			return "", fmt.Errorf("the worktree of the task holds changes of the branch %s that are not committed", in.Branch)
		}
	}
	// A local branch may be behind the remote one, or hold the same files as a
	// signed copy of it. Commits on top of the remote branch are not pushed.
	if hasLocal && !w.isAncestor(ctx, repoDir, local, remote) &&
		(w.isAncestor(ctx, repoDir, remote, local) || w.git(ctx, gitQuickTimeout, repoDir, "diff", "--quiet", local, remote) != nil) {
		return "", fmt.Errorf("the branch %s holds commits that are not pushed", in.Branch)
	}
	// The push below sends the changes of these commits again. They are read
	// before the rebase, so a finding names a commit the agent knows.
	if err := w.scanPush(ctx, repoDir, in.Head, in.Base, in.Secrets); err != nil {
		return "", err
	}

	head, err := w.rebase(ctx, repoDir, taskDir, in.Head, base, true)
	if err != nil {
		return "", err
	}
	if left, err := w.gitOutput(ctx, gitQuickTimeout, repoDir, "rev-list", "--count", base+".."+head); err != nil {
		return "", err
	} else if strings.TrimSpace(left) == "0" {
		return "", fmt.Errorf("no commit of the branch %s is left after the rebase onto %s", in.Branch, in.Base)
	}
	// Before the push: a worktree that cannot follow leaves the remote as it is.
	if hasWorktree {
		if err := w.refuseOverwrite(ctx, worktree, head); err != nil {
			return "", err
		}
	}
	ref := "refs/heads/" + in.Branch
	if in.Authorize != nil {
		if err := w.checkRewrite(ctx, repoDir, base, head, in); err != nil {
			return "", err
		}
		if err := in.Authorize(ctx, head); err != nil {
			return "", err
		}
	}
	if in.BeforePush != nil {
		if err := in.BeforePush(ctx); err != nil {
			return "", err
		}
	}
	if err := w.git(ctx, gitPushTimeout, repoDir, "push", "--quiet", "--force-with-lease="+ref+":"+in.Head, "--", "origin", head+":"+ref); err != nil {
		if !w.remoteIs(ctx, repoDir, ref, head) {
			return "", err
		}
	}
	switch {
	case hasWorktree:
		err = errors.Join(w.recordPush(ctx, worktree, in.Branch, head),
			w.git(ctx, gitQuickTimeout, worktree, "reset", "--hard", "--quiet", head))
	case hasLocal:
		err = w.git(ctx, gitQuickTimeout, repoDir, "update-ref", "--", local, head)
	}
	if err != nil {
		return "", fmt.Errorf("the branch %s is pushed, but the task did not move to it: %w", in.Branch, err)
	}
	return head, nil
}
