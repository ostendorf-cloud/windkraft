// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// A task works in a clone of its own, which borrows the objects of the mirror of
// the repository (objects/info/alternates). The agent can write the whole clone,
// its configuration and hooks included, so the runner treats it as data:
//
//   - git runs in a clone only inside a box without any login.
//   - The mirror is what the runner fetches, scans and pushes. Work leaves a
//     clone as a commit ID, or as a bundle that the mirror fetches and checks.
//   - The mirror never prunes: a clone borrows objects from it.

const (
	mirrorsDir = "mirrors"
	// legacyDir held the clones the worktrees of earlier releases shared.
	legacyDir = "repos"
)

// sandbox is the boundary of the workspace, or none.
func (w *Workspace) sandbox() boundary.Boundary {
	if w.Boundary != nil {
		return w.Boundary
	}
	return boundary.None{}
}

// cloneOf tells whether dir lies in a directory an agent can write: the worktree
// of a task or a checkout of another repository. It returns the clone and the
// key of its repository.
func (w *Workspace) cloneOf(dir string) (clone, key string, ok bool) {
	rel, err := filepath.Rel(filepath.Join(w.root, "tasks"), dir)
	if err != nil {
		return "", "", false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	switch {
	case len(parts) >= 2 && parts[1] == "worktree":
		m, _ := w.readMeta(filepath.Join(w.root, "tasks", parts[0]))
		return filepath.Join(w.root, "tasks", parts[0], "worktree"), m.Repository, true
	case len(parts) >= 3 && parts[1] == "readonly":
		return filepath.Join(w.root, "tasks", parts[0], "readonly", parts[2]), parts[2], true
	}
	return "", "", false
}

// MirrorObjects is the directory of the objects a clone of a repository borrows.
func (w *Workspace) MirrorObjects(key string) (string, error) {
	return SafeJoin(w.root, mirrorsDir, key, "objects")
}

// gitBox is the box git runs in for a clone: the clone and the borrowed objects,
// no home, no login, no network.
func (w *Workspace) gitBox(clone, key, dir string, env []string, write ...string) boundary.Box {
	box := boundary.Box{Write: append([]string{clone}, write...), Dir: dir, NoNetwork: true}
	if objects, err := w.MirrorObjects(key); err == nil {
		box.Read = []string{objects}
	}
	path := "/usr/local/bin:/usr/bin:/bin"
	for _, kv := range w.BaseEnv() {
		if value, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = value
		}
	}
	box.Env = append([]string{
		"PATH=" + path, "HOME=/tmp", "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_COMMITTER_NAME=windkraft-runner", "GIT_COMMITTER_EMAIL=runner@localhost",
	}, env...)
	return box
}

// isClone tells whether dir is a clone of its own.
func isClone(dir string) bool {
	st, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil && st.IsDir()
}

// isLegacyWorktree tells whether dir is a worktree of a shared clone.
func isLegacyWorktree(dir string) bool {
	st, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil && st.Mode().IsRegular()
}

// makeClone creates a clone of the mirror at dir with the branches the mirror
// saw on the remote. It has no branch and no files yet. dir must not exist.
func (w *Workspace) makeClone(ctx context.Context, mirror, dir, url string) error {
	objects := filepath.Join(mirror, "objects")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create the clone: %w", err)
	}
	if err := w.git(ctx, gitQuickTimeout, dir, "init", "--quiet"); err != nil {
		return err
	}
	// The directory is new, no agent has seen it: the runner may write into it.
	if err := os.WriteFile(filepath.Join(dir, ".git", "objects", "info", "alternates"), []byte(objects+"\n"), 0o600); err != nil {
		return fmt.Errorf("borrow the objects of the mirror: %w", err)
	}
	if err := w.git(ctx, gitQuickTimeout, dir, "remote", "add", "--", "origin", url); err != nil {
		return err
	}
	return w.syncRefs(ctx, mirror, dir)
}

// syncRefs gives a clone the remote branches as the mirror fetched them.
func (w *Workspace) syncRefs(ctx context.Context, mirror, clone string) error {
	const format = "--format=%(refname) %(objectname) %(symref)"
	read := func(dir string) (map[string]string, error) {
		out, err := w.gitOutput(ctx, gitQuickTimeout, dir, "for-each-ref", format, "refs/remotes/origin")
		if err != nil {
			return nil, err
		}
		refs := map[string]string{}
		for line := range strings.Lines(out) {
			f := strings.Fields(line)
			if len(f) == 2 { // A third field is a symbolic ref, which follows its target.
				refs[f[0]] = f[1]
			}
		}
		return refs, nil
	}
	want, err := read(mirror)
	if err != nil {
		return err
	}
	have, err := read(clone)
	if err != nil {
		return err
	}
	var updates strings.Builder
	for ref, commit := range want {
		if have[ref] != commit {
			fmt.Fprintf(&updates, "update %s %s\n", ref, commit)
		}
	}
	for ref := range have {
		if _, ok := want[ref]; !ok {
			fmt.Fprintf(&updates, "delete %s\n", ref)
		}
	}
	if updates.Len() == 0 {
		return nil
	}
	_, err = w.gitInput(ctx, gitQuickTimeout, clone, strings.NewReader(updates.String()), "update-ref", "-m", "fetch", "--stdin")
	return err
}

// recordPush notes in a clone that the runner pushed a commit, as git does for a
// push from the clone itself: ownTip reads it.
func (w *Workspace) recordPush(ctx context.Context, clone, branch, commit string) error {
	if !isClone(clone) {
		return nil
	}
	return w.git(ctx, gitQuickTimeout, clone, "update-ref", "-m", "update by push", "--create-reflog", "--", "refs/remotes/origin/"+branch, commit)
}

// importBranch brings the branch of a task from its clone into the mirror, so
// the runner works on what it reads and pushes itself. The clone is data: the
// mirror gets a commit ID it has already, or fetches a bundle and checks every
// object. It does nothing without a clone or without the branch in it.
func (w *Workspace) importBranch(ctx context.Context, mirror, clone, branch string) error {
	ref := "refs/heads/" + branch
	if !isClone(clone) || !w.refExists(ctx, clone, ref) {
		return nil
	}
	tip, err := w.revParse(ctx, clone, ref)
	if err != nil {
		return err
	}
	if !commitSHA.MatchString(tip) {
		return errors.New("the branch of the task names no commit")
	}
	if w.git(ctx, gitQuickTimeout, mirror, "cat-file", "-e", tip+"^{commit}") == nil {
		return w.git(ctx, gitQuickTimeout, mirror, "update-ref", "--", ref, tip)
	}
	exchange := filepath.Join(filepath.Dir(clone), "exchange")
	if err := removeTree(exchange); err != nil {
		return err
	}
	if err := os.Mkdir(exchange, 0o700); err != nil {
		return fmt.Errorf("create the exchange directory: %w", err)
	}
	defer func() { _ = removeTree(exchange) }()
	known, err := w.gitOutput(ctx, gitQuickTimeout, mirror, "for-each-ref", "--format=%(objectname)", "refs/remotes/origin", ref)
	if err != nil {
		return err
	}
	revisions := ref + "\n"
	for _, commit := range strings.Fields(known) {
		revisions += "^" + commit + "\n"
	}
	bundle := filepath.Join(exchange, "branch.bundle")
	if _, err := w.run(ctx, gitFetchTimeout, clone, "bundle", strings.NewReader(revisions), nil,
		[]string{"bundle", "create", "--quiet", bundle, "--stdin"}, exchange); err != nil {
		return fmt.Errorf("pack the commits of the task: %w", err)
	}
	if st, err := os.Lstat(bundle); err != nil || !st.Mode().IsRegular() {
		return errors.New("the commits of the task could not be packed: the bundle is not a file")
	}
	_, err = w.run(ctx, gitFetchTimeout, mirror, "fetch", nil, nil, []string{
		"-c", "core.hooksPath=/dev/null", "-c", "fetch.fsckObjects=true", "-c", "transfer.fsckObjects=true",
		"fetch", "--quiet", "--no-tags", "--", bundle, "+" + ref + ":" + ref,
	})
	return err
}

// convertScript turns a worktree of a shared clone into a clone of its own. It
// runs in a box that reads the shared clone and writes the worktree: the shared
// clone was writable for agents. Files, the index, a rebase in progress and
// commits that are not pushed stay.
const convertScript = `set -eu
old=$1 gitdir=$2 tree=$3 objects=$4 url=$5 branch=$6
new=$tree/.git-new
rm -rf "$new"
git init --quiet --bare "$new"
git --git-dir="$new" config core.bare false
git --git-dir="$new" config core.logAllRefUpdates true
cp -R "$old/objects/." "$new/objects/"
printf '%s\n' "$objects" >"$new/objects/info/alternates"
git --git-dir="$new" remote add origin "$url"
# The remote branches as this task saw them, then its own branch.
git --git-dir="$old" for-each-ref --format='%(if)%(symref)%(then)%(else)create %(refname) %(objectname)%(end)' refs/remotes/origin |
	sed '/^$/d' |
	git --git-dir="$new" update-ref --stdin
if commit=$(git --git-dir="$old" rev-parse --verify --quiet "refs/heads/$branch"); then
	git --git-dir="$new" update-ref "refs/heads/$branch" "$commit"
fi
log=logs/refs/remotes/origin/$branch
if [ -f "$old/$log" ]; then
	mkdir -p "$new/$(dirname "$log")"
	cp "$old/$log" "$new/$log"
fi
for name in HEAD ORIG_HEAD MERGE_HEAD MERGE_MODE MERGE_MSG SQUASH_MSG CHERRY_PICK_HEAD REVERT_HEAD index rebase-merge rebase-apply sequencer; do
	if [ -e "$gitdir/$name" ]; then
		rm -rf "$new/$name"
		cp -R "$gitdir/$name" "$new/$name"
	fi
done
git --git-dir="$new" repack -a -d -l -q
mv "$tree/.git" "$tree/.git-old"
mv "$new" "$tree/.git"
rm "$tree/.git-old"
`

// convert turns a worktree an earlier release made into a clone of its own.
func (w *Workspace) convert(ctx context.Context, key, clone, branch, url string) error {
	old, err := SafeJoin(w.root, legacyDir, key)
	if err != nil {
		return err
	}
	mirror, err := SafeJoin(w.root, mirrorsDir, key)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(clone, ".git")) //nolint:gosec // a fixed name in the worktree of the task
	if err != nil {
		return fmt.Errorf("read the worktree of the task: %w", err)
	}
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if ok {
		gitdir, ok = worktreeOf(old, gitdir)
	}
	if !ok {
		return errors.New("the worktree of the task does not belong to the shared clone of its repository")
	}
	box := w.gitBox(clone, key, clone, nil)
	box.Read = append(box.Read, old)
	if _, err := w.runProgram(ctx, gitFetchTimeout, "convert", box, "/bin/sh", nil,
		"-c", convertScript, "convert", old, gitdir, clone, filepath.Join(mirror, "objects"), url, branch); err != nil {
		return fmt.Errorf("convert the worktree of the task into a clone of its own: %w", err)
	}
	return nil
}

// worktreeOf is the directory of a worktree of the shared clone at old, written
// below old. git names it by its real path, which differs from old where the
// work directory is reached through a link, as /tmp is on macOS.
func worktreeOf(old, gitdir string) (string, bool) {
	realOld, err := filepath.EvalSymlinks(old)
	if err != nil {
		return "", false
	}
	target, err := filepath.EvalSymlinks(gitdir)
	// Only old is resolved: a link inside it must not lead out of it.
	if err != nil || !boundary.Below(target, filepath.Join(realOld, "worktrees")) {
		return "", false
	}
	rel, err := filepath.Rel(realOld, target)
	if err != nil {
		return "", false
	}
	return filepath.Join(old, rel), true
}

// removeLegacy removes the shared clone of a repository when no task uses it.
func (w *Workspace) removeLegacy(key string) {
	old, err := SafeJoin(w.root, legacyDir, key)
	if err != nil {
		return
	}
	for _, id := range w.Tasks() {
		dir, err := w.TaskDir(id)
		if err != nil {
			return
		}
		if m, ok := w.readMeta(dir); ok && m.Repository == key && !isClone(filepath.Join(dir, "worktree")) {
			return
		}
	}
	_ = removeTree(old)
}

// restoreWorktree puts the .git file of a worktree back when a conversion
// stopped between moving it aside and putting the clone in its place.
func restoreWorktree(dir string) error {
	aside, gitFile := filepath.Join(dir, ".git-old"), filepath.Join(dir, ".git")
	if _, err := os.Lstat(gitFile); !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if st, err := os.Lstat(aside); err != nil || !st.Mode().IsRegular() {
		return nil
	}
	return os.Rename(aside, gitFile)
}

// prepareClone converts the worktree of a task that an earlier release made and
// brings its branch into the mirror. The caller holds the lock of the repository.
func (w *Workspace) prepareClone(ctx context.Context, m meta, mirror, clone, url string) error {
	branch := m.recordedBranch()
	if branch == "" {
		return nil
	}
	if err := restoreWorktree(clone); err != nil {
		return fmt.Errorf("restore the worktree of the task: %w", err)
	}
	if isLegacyWorktree(clone) {
		if err := w.convert(ctx, m.Repository, clone, branch, url); err != nil {
			return err
		}
		w.removeLegacy(m.Repository)
	}
	return w.importBranch(ctx, mirror, clone, branch)
}

// taskClone brings the clone of a task the runner knows up to date in the mirror
// and returns both. The caller holds no lock. Without a record of the task both
// are empty.
func (w *Workspace) taskClone(ctx context.Context, taskID uuid.UUID) (mirror, clone string, release func(), err error) {
	release = func() {}
	taskDir, err := w.TaskDir(taskID)
	if err != nil {
		return "", "", release, err
	}
	m, ok := w.readMeta(taskDir)
	if !ok || m.Repository == "" {
		return "", "", release, errors.New("the runner has no record of the task")
	}
	mirror, err = SafeJoin(w.root, mirrorsDir, m.Repository)
	if err != nil {
		return "", "", release, err
	}
	clone = filepath.Join(taskDir, "worktree")
	release = w.lock(m.Repository)
	if err := restoreWorktree(clone); err != nil {
		return "", "", release, fmt.Errorf("restore the worktree of the task: %w", err)
	}
	url := ""
	if isLegacyWorktree(clone) {
		if url, err = w.legacyURL(ctx, m.Repository); err != nil {
			return "", "", release, err
		}
		// Right after an upgrade there is no mirror yet.
		if _, err := os.Stat(filepath.Join(mirror, "HEAD")); err != nil {
			if err := w.ensureClone(ctx, mirror, url); err != nil {
				return "", "", release, fmt.Errorf("create the mirror of the repository: %w", err)
			}
		}
	}
	if err := w.prepareClone(ctx, m, mirror, clone, url); err != nil {
		return "", "", release, err
	}
	return mirror, clone, release, nil
}

// legacyURL is the address of the remote in the shared clone of an earlier
// release. Agents could write that clone, so the address counts only when it
// names the repository of the task on GitHub.
func (w *Workspace) legacyURL(ctx context.Context, key string) (string, error) {
	config, err := SafeJoin(w.root, legacyDir, key, "config")
	if err != nil {
		return "", err
	}
	out, err := w.gitOutput(ctx, gitQuickTimeout, w.root, "config", "--file", config, "--no-includes", "--get", "remote.origin.url")
	if err != nil {
		return "", fmt.Errorf("read the address of the shared clone: %w", err)
	}
	url := strings.TrimSpace(out)
	if repo, err := wire.ParseRepository(url); err != nil || repo.Key() != key {
		return "", errors.New("the shared clone of the task does not name the repository of the task")
	}
	return url, nil
}

// upgrade converts the worktree of a task that an earlier release made, so it
// can be read.
func (w *Workspace) upgrade(ctx context.Context, taskID uuid.UUID) error {
	dir, err := w.WorktreeDir(taskID)
	if err != nil {
		return nil //nolint:nilerr // the caller reports a task without a worktree
	}
	if isClone(dir) {
		return nil
	}
	_, _, release, err := w.taskClone(ctx, taskID)
	release()
	return err
}

// gitInput is gitOutput with text on the standard input of git.
func (w *Workspace) gitInput(ctx context.Context, timeout time.Duration, dir string, stdin io.Reader, args ...string) (string, error) {
	for _, a := range args {
		if !safeGitArg(a) {
			return "", fmt.Errorf("git %s: refused an argument that could be read as an option", args[0])
		}
	}
	return w.run(ctx, timeout, dir, args[0], stdin, nil, args)
}
