// SPDX-License-Identifier: Elastic-2.0

// Package workspace manages the files of the runner under its work directory:
// a bare clone per repository, a git worktree per task, a directory per run.
//
//	<root>/mirrors/<owner>__<name>/          bare mirror of one repository, used by the runner only
//	<root>/tasks/<task id>/meta.json         repository, task number and branch
//	<root>/tasks/<task id>/worktree/         clone on the branch of the task, it borrows the objects of the mirror
//	<root>/tasks/<task id>/readonly/<key>/   detached checkout of another repository on its default branch, read only by rule
//	<root>/tasks/<task id>/sessions/<id>     agent session ID of a windkraft session
//	<root>/tasks/<task id>/sessions/<id>.usage  the token totals of that agent session
//	<root>/tasks/<task id>/home/             home directory of the agent of the task
//	<root>/tasks/<task id>/pictures/         captures of the task, kept across runs until its cleanup
//	<root>/tasks/<task id>/runs/<run id>/    brief.md, spool and state of one run, out/result.json
//	<root>/caches/<owner>__<name>/           caches of the runs of a repository, trimmed by TrimCaches
//	<root>/tmp/<end of the run id>/          temporary folder of a run while its agent works
//
// Every path is built from a UUID, a number or a key derived from a validated
// repository URL, and is checked to stay inside the root.
package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/secrets"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// File names inside a run directory.
const (
	BriefFile  = "brief.md"
	ResultFile = "result.json"
	// OutDir is the directory of a run the agent writes its result into.
	OutDir = "out"
)

const (
	gitFetchTimeout = 10 * time.Minute
	gitPushTimeout  = 2 * time.Minute
	gitQuickTimeout = 30 * time.Second
	// A rebase signs every commit it makes, which takes longer than a quick call.
	gitRebaseTimeout = 2 * time.Minute
	// gitLsRemoteTimeout bounds the question what a branch is on the remote.
	gitLsRemoteTimeout = time.Minute
)

// ErrOutside is returned when a path would leave the work directory.
var ErrOutside = errors.New("path leaves the work directory")

// Workspace is the work directory of the runner.
type Workspace struct {
	// Environ returns the environment git and an agent start from. Default is
	// the environment of this process. It is a hook for tests: a test gives its
	// workspace a Git configuration of its own without setting a variable of
	// the process. Set it before the workspace is used, and make it safe to
	// call from several goroutines. The variables of the runner itself are
	// removed from what it returns, like from the environment of the process.
	Environ func() []string

	// Boundary is what separates agents from the host. git runs in a clone
	// only through it. Nil is none. Set it before the workspace is used.
	Boundary boundary.Boundary

	root string

	mu    sync.Mutex
	locks map[string]*sync.Mutex // one lock per repository key
}

// lock takes the lock of one repository and returns its release.
func (w *Workspace) lock(key string) func() {
	w.mu.Lock()
	l, ok := w.locks[key]
	if !ok {
		l = &sync.Mutex{}
		w.locks[key] = l
	}
	w.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// New creates the work directory when it is missing.
func New(root string) (*Workspace, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("work directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(abs, mirrorsDir), 0o700); err != nil {
		return nil, fmt.Errorf("create work directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(abs, "tasks"), 0o700); err != nil {
		return nil, fmt.Errorf("create work directory: %w", err)
	}
	return &Workspace{root: abs, locks: map[string]*sync.Mutex{}}, nil
}

// Root returns the absolute work directory.
func (w *Workspace) Root() string { return w.root }

// BaseEnv is the environment of Environ, or of this process without it. It is
// not filtered: give it to config.ChildEnv before a program gets it.
func (w *Workspace) BaseEnv() []string {
	if w.Environ != nil {
		return w.Environ()
	}
	return os.Environ()
}

// hasVariable tells whether env sets a variable. Windows ignores the case of a
// name.
func hasVariable(env []string, name string) bool {
	return slices.ContainsFunc(env, func(kv string) bool {
		key, _, ok := strings.Cut(kv, "=")
		return ok && (key == name || runtime.GOOS == "windows" && strings.EqualFold(key, name))
	})
}

// SafeJoin joins path elements under root. Every element must be a plain name:
// no separator, no "..", not empty. The result must stay inside root.
func SafeJoin(root string, elems ...string) (string, error) {
	for _, e := range elems {
		if e == "" || e == "." || e == ".." || strings.ContainsAny(e, `/\`+"\x00") {
			return "", fmt.Errorf("%w: element %q", ErrOutside, e)
		}
	}
	clean := filepath.Clean(root)
	p := filepath.Join(append([]string{clean}, elems...)...)
	if !strings.HasPrefix(p, clean+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %q", ErrOutside, p)
	}
	return p, nil
}

func (w *Workspace) repoDir(repo wire.Repository) (string, error) {
	return SafeJoin(w.root, mirrorsDir, repo.Key())
}

// TaskDir returns the directory of a task.
func (w *Workspace) TaskDir(taskID uuid.UUID) (string, error) {
	return SafeJoin(w.root, "tasks", taskID.String())
}

// PictureDir keeps captures outside both the replaceable clone and run homes.
func (w *Workspace) PictureDir(taskID uuid.UUID) (string, error) {
	task, err := w.TaskDir(taskID)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(task)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	const name = "pictures"
	if err := root.Mkdir(name, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err := root.Lstat(name)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("task pictures require a real directory")
	}
	// An agent can change the mode by accident, for example with cp -a. That must
	// not stop the next run. The root keeps the change inside the task directory.
	if err := root.Chmod(name, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(task, name), nil
}

// WorktreeDir returns the worktree of a task.
func (w *Workspace) WorktreeDir(taskID uuid.UUID) (string, error) {
	return SafeJoin(w.root, "tasks", taskID.String(), "worktree")
}

// RunDir returns the directory of a run. It lies outside the worktree.
func (w *Workspace) RunDir(taskID, runID uuid.UUID) (string, error) {
	return SafeJoin(w.root, "tasks", taskID.String(), "runs", runID.String())
}

// InitiativeRunDir returns the directory of a turn of an initiative. It holds
// the brief, the result and the empty directory the agent works in.
func (w *Workspace) InitiativeRunDir(initiativeID, runID uuid.UUID) (string, error) {
	return SafeJoin(w.root, "initiatives", initiativeID.String(), "runs", runID.String())
}

// PrepareScratch prepares a turn of an initiative: an empty directory to work
// in and the brief in the run directory. There is no clone, no branch and no
// push. The directory is removed with RemoveInitiativeRun.
func (w *Workspace) PrepareScratch(initiativeID, runID uuid.UUID, brief string) (Prepared, error) {
	runDir, err := w.InitiativeRunDir(initiativeID, runID)
	if err != nil {
		return Prepared{}, err
	}
	work := filepath.Join(runDir, "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		return Prepared{}, fmt.Errorf("create scratch directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(runDir, OutDir), 0o700); err != nil {
		return Prepared{}, fmt.Errorf("create output directory: %w", err)
	}
	briefFile := filepath.Join(runDir, BriefFile)
	if err := os.WriteFile(briefFile, []byte(brief), 0o600); err != nil {
		return Prepared{}, fmt.Errorf("write brief: %w", err)
	}
	return Prepared{Worktree: work, RunDir: runDir, BriefFile: briefFile, ResultFile: filepath.Join(runDir, OutDir, ResultFile)}, nil
}

// RemoveInitiativeRun removes the directory of a turn, and the directory of the
// initiative when no other turn is left in it.
func (w *Workspace) RemoveInitiativeRun(initiativeID, runID uuid.UUID) error {
	runDir, err := w.InitiativeRunDir(initiativeID, runID)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(runDir); err != nil {
		return fmt.Errorf("remove the directory of the turn: %w", err)
	}
	runs := filepath.Dir(runDir)
	if entries, err := os.ReadDir(runs); err == nil && len(entries) == 0 {
		_ = os.Remove(runs)
		_ = os.Remove(filepath.Dir(runs))
	}
	return nil
}

// legacyBranch is the branch of a task whose meta file has none.
func legacyBranch(taskNumber int64) string { return fmt.Sprintf("windkraft/%d", taskNumber) }

type meta struct {
	Repository string `json:"repository"`
	TaskNumber int64  `json:"task_number"`
	// Branch is the branch of the task. An older meta file has none: the
	// branch is then windkraft/<task_number>.
	Branch string `json:"branch,omitempty"`
	// DefaultBranch lets a restarted runner tell an empty branch from one with work.
	DefaultBranch string `json:"default_branch,omitempty"`
	// Readonly are the keys of the read-only checkouts of the task.
	Readonly []string `json:"readonly,omitempty"`
	// RemoteTip is the commit of the remote branch the worktree held when a run
	// of the task last started.
	RemoteTip string `json:"remote_tip,omitempty"`
	// LastPush is the newest push of this clone at that moment, see lastPush.
	LastPush string `json:"last_push,omitempty"`
}

// PrepareInput is what a run needs from its start frame.
type PrepareInput struct {
	TaskID     uuid.UUID
	RunID      uuid.UUID
	TaskNumber int64
	// BranchPushed records ownership. An unresolved push still requires
	// an exact match before checkout, even on an owned branch.
	Branch            string
	BranchPushed      bool
	PendingPushCommit string
	RepositoryURL     string
	DefaultBranch     string
	Brief             string
	// Readonly are repositories the agent may read. The caller has removed
	// those the policy of the runner does not allow.
	Readonly []wire.ReadonlyRepository
}

// Prepared are the paths a run uses.
type Prepared struct {
	PushURL   string
	RemoteTip string
	HooksDir  string
	Worktree  string
	// ReadonlyDir holds one checkout for each read-only repository. It is
	// empty when there is none.
	ReadonlyDir string
	// ReadonlySkipped lists the repositories that could not be prepared,
	// with the reason.
	ReadonlySkipped []string
	// ReadonlyPrepared lists the keys of the read-only repositories that have a
	// checkout of this run.
	ReadonlyPrepared []string
	staleReadonly    []string
	// StaleBase says why an empty branch could not move to the current default
	// branch. It is empty when the branch moved or had no reason to.
	StaleBase  string
	RunDir     string
	BriefFile  string
	ResultFile string
	// TempDir is the temporary folder of the agent, made right before it starts.
	TempDir string
	// EnvFile is the shell file the agent runs before each of its commands, and EnvFileVar the
	// variable that names it. Both are empty for a program without such a file.
	EnvFileVar, EnvFile string
	// Mirror is the mirror of the repository of the task and Ref the branch of
	// the task in it. The runner fetches and pushes there.
	Mirror, Ref string
}

// Prepare fetches the repository, creates the worktree of the task on its
// branch when it is missing, writes the brief into the run directory and
// checks out the read-only repositories. A read-only repository that cannot be
// prepared is skipped and does not fail the run.
func (w *Workspace) Prepare(ctx context.Context, in PrepareInput) (Prepared, error) {
	repo, err := wire.ParseRepository(in.RepositoryURL)
	if err != nil {
		return Prepared{}, err
	}
	readonly := uniqueReadonly(repo, in.Readonly)
	prep, err := w.prepareOwn(ctx, in, repo, readonly)
	if err != nil {
		return Prepared{}, err
	}
	// The lock of the own repository is free now: no more than one lock is
	// held at a time, so tasks of different repositories cannot wait for each other.
	dir, err := SafeJoin(w.root, "tasks", in.TaskID.String(), "readonly")
	if err != nil {
		return Prepared{}, err
	}
	taskDir := filepath.Dir(dir)
	for _, key := range prep.staleReadonly {
		w.cleanupReadonly(ctx, taskDir, key)
	}
	for _, r := range readonly {
		if err := w.prepareReadonly(ctx, dir, r.repo, r.in); err != nil {
			prep.ReadonlySkipped = append(prep.ReadonlySkipped, r.repo.Slug()+": "+err.Error())
			continue
		}
		prep.ReadonlyDir = dir
		prep.ReadonlyPrepared = append(prep.ReadonlyPrepared, r.repo.Key())
	}
	return prep, nil
}

type readonlyRepo struct {
	repo wire.Repository
	in   wire.ReadonlyRepository
}

// uniqueReadonly drops the entries that name the own repository, repeat a
// repository or cannot be parsed.
func uniqueReadonly(own wire.Repository, in []wire.ReadonlyRepository) []readonlyRepo {
	seen := map[string]bool{own.Key(): true}
	var out []readonlyRepo
	for _, r := range in {
		repo, err := wire.ParseRepository(r.RepositoryURL)
		if err != nil || !wire.ValidBranch(r.DefaultBranch) || seen[repo.Key()] {
			continue
		}
		seen[repo.Key()] = true
		out = append(out, readonlyRepo{repo: repo, in: r})
	}
	return out
}

// prepareOwn prepares the repository of the task under its lock.
func (w *Workspace) prepareOwn(ctx context.Context, in PrepareInput, repo wire.Repository, readonly []readonlyRepo) (Prepared, error) {
	if !wire.ValidBranch(in.DefaultBranch) {
		return Prepared{}, errors.New("default branch is not valid")
	}
	if in.TaskNumber < 1 {
		return Prepared{}, errors.New("task number is not valid")
	}
	if !wire.ValidTaskBranch(in.Branch) {
		return Prepared{}, errors.New("branch of the task is not valid")
	}
	repoDir, err := w.repoDir(repo)
	if err != nil {
		return Prepared{}, err
	}
	taskDir, err := w.TaskDir(in.TaskID)
	if err != nil {
		return Prepared{}, err
	}
	worktree := filepath.Join(taskDir, "worktree")
	runDir, err := w.RunDir(in.TaskID, in.RunID)
	if err != nil {
		return Prepared{}, err
	}

	defer w.lock(repo.Key())()

	if err := w.ensureClone(ctx, repoDir, in.RepositoryURL); err != nil {
		return Prepared{}, err
	}
	remoteTip, err := w.fetchedTip(ctx, repoDir, in.Branch)
	if err != nil {
		return Prepared{}, err
	}
	if remoteTip != "" && in.PendingPushCommit != "" && remoteTip != in.PendingPushCommit {
		return Prepared{}, fmt.Errorf("branch %s expected %s but found %s. Inspect and preserve the remote work, then reconcile the branch before retrying", in.Branch, in.PendingPushCommit, remoteTip)
	}
	if err := os.MkdirAll(taskDir, 0o700); err != nil {
		return Prepared{}, fmt.Errorf("create task directory: %w", err)
	}
	// The keys of the read-only repositories are recorded before their
	// checkouts exist, so Cleanup finds them after a crash.
	old, hadMeta := w.readMeta(taskDir)
	if hadMeta && old.Repository == repo.Key() {
		if err := w.prepareClone(ctx, old, repoDir, worktree, in.RepositoryURL); err != nil {
			return Prepared{}, err
		}
	}
	if isClone(worktree) {
		if err := w.syncRefs(ctx, repoDir, worktree); err != nil {
			return Prepared{}, err
		}
	}
	// Check the destination before a rename can make it look like local work.
	own := w.ownTip(ctx, ownRepo(repoDir, worktree), old, hadMeta, in.Branch)
	if remoteTip != "" && in.PendingPushCommit == "" && !in.BranchPushed && !own {
		if err := w.refuseForeignBranch(ctx, repoDir, in.Branch); err != nil {
			return Prepared{}, err
		}
	}
	if err := w.renameBranch(ctx, repoDir, worktree, old, hadMeta, in.Branch); err != nil {
		return Prepared{}, err
	}
	m := meta{Repository: repo.Key(), TaskNumber: in.TaskNumber, Branch: in.Branch, DefaultBranch: in.DefaultBranch}
	for _, r := range readonly {
		m.Readonly = append(m.Readonly, r.repo.Key())
	}
	if hadMeta && old.recordedBranch() == in.Branch {
		m.RemoteTip, m.LastPush = old.RemoteTip, old.LastPush
	}
	// A checkout of an earlier run that this run does not want stays recorded
	// until it is removed after the lock is released.
	var stale []string
	if hadMeta {
		for _, key := range old.Readonly {
			if !slices.Contains(m.Readonly, key) {
				stale = append(stale, key)
			}
		}
	}
	m.Readonly = append(m.Readonly, stale...)
	if err := writeJSON(filepath.Join(taskDir, "meta.json"), m); err != nil {
		return Prepared{}, err
	}
	stopped := false
	if !isClone(worktree) {
		if err := w.addWorktree(ctx, repoDir, worktree, in); err != nil {
			return Prepared{}, err
		}
	} else if stopped, err = w.rebasing(ctx, worktree); err != nil {
		return Prepared{}, err
	}
	if stopped {
		// A reset would not move the branch of a detached HEAD: the state stays
		// as it is, unless somebody else pushed.
		remote := "refs/remotes/origin/" + in.Branch
		if !own && w.refExists(ctx, worktree, remote) && !w.isAncestor(ctx, worktree, remote, "refs/heads/"+in.Branch) {
			return Prepared{}, fmt.Errorf("the branch %s changed on the remote, and the worktree of the task is in the middle of a rebase: "+
				"a person must end the rebase or abort it, decide which side to keep and push that side to the branch", in.Branch)
		}
	} else if err := w.syncWithRemote(ctx, repoDir, taskDir, worktree, in.Branch, in.DefaultBranch, own); err != nil {
		return Prepared{}, err
	}
	if err := w.recordRemoteTip(ctx, worktree, taskDir, m); err != nil {
		return Prepared{}, err
	}
	staleBase := w.startFromDefault(ctx, worktree, in)
	if err := w.useRepositoryHooks(ctx, worktree); err != nil {
		return Prepared{}, err
	}
	if err := os.MkdirAll(filepath.Join(runDir, OutDir), 0o700); err != nil {
		return Prepared{}, fmt.Errorf("create run directory: %w", err)
	}
	brief := filepath.Join(runDir, BriefFile)
	text := in.Brief
	if stopped {
		text += rebaseNote
	}
	if err := os.WriteFile(brief, []byte(text), 0o600); err != nil {
		return Prepared{}, fmt.Errorf("write brief: %w", err)
	}
	url, err := w.gitOutput(ctx, gitQuickTimeout, repoDir, "remote", "get-url", "origin")
	if err != nil {
		return Prepared{}, err
	}
	return Prepared{PushURL: strings.TrimSpace(url), RemoteTip: remoteTip, Mirror: repoDir, Ref: "refs/heads/" + in.Branch, Worktree: worktree, RunDir: runDir, BriefFile: brief, ResultFile: filepath.Join(runDir, OutDir, ResultFile), staleReadonly: stale, StaleBase: staleBase}, nil
}

// repositoryHooks is the directory a repository keeps its git hooks in.
const repositoryHooks = "hooks/git"

// useRepositoryHooks makes git run the hooks of the repository for the commits
// of the agent, when the files of the clone have the directory. Without it the
// configuration of the clone stays as it is.
func (w *Workspace) useRepositoryHooks(ctx context.Context, worktree string) error {
	info, err := os.Stat(filepath.Join(worktree, filepath.FromSlash(repositoryHooks)))
	if err != nil || !info.IsDir() {
		return nil //nolint:nilerr // a repository without the directory has no hooks to set up
	}
	return w.git(ctx, gitQuickTimeout, worktree, "config", "--local", "--replace-all", "core.hooksPath", repositoryHooks)
}

// prepareReadonly makes a fresh detached checkout of the default branch of a
// repository under dir, while it holds the lock of that repository.
func (w *Workspace) prepareReadonly(ctx context.Context, dir string, repo wire.Repository, in wire.ReadonlyRepository) error {
	repoDir, err := w.repoDir(repo)
	if err != nil {
		return err
	}
	target, err := SafeJoin(dir, repo.Key())
	if err != nil {
		return err
	}
	defer w.lock(repo.Key())()

	if err := w.ensureClone(ctx, repoDir, in.RepositoryURL); err != nil {
		return err
	}
	base := "refs/remotes/origin/" + in.DefaultBranch
	if !w.refExists(ctx, repoDir, base) {
		return fmt.Errorf("default branch %q does not exist in the repository", in.DefaultBranch)
	}
	if err := removeTree(target); err != nil {
		return fmt.Errorf("remove the read-only checkout: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create read-only directory: %w", err)
	}
	if err := w.makeClone(ctx, repoDir, target, in.RepositoryURL); err != nil {
		return err
	}
	return w.git(ctx, gitQuickTimeout, target, "checkout", "--detach", "--quiet", base, "--")
}

// recordedBranch is the branch a meta file names.
func (m meta) recordedBranch() string {
	if m.Branch != "" {
		return m.Branch
	}
	if m.TaskNumber > 0 {
		return legacyBranch(m.TaskNumber)
	}
	return ""
}

// renameBranch moves the local branch of a task to a new name, when the meta
// file of an earlier run records another one. The branch was never pushed under
// the old name, so nothing else refers to it.
func (w *Workspace) renameBranch(ctx context.Context, repoDir, clone string, old meta, hadMeta bool, branch string) error {
	from := old.recordedBranch()
	if !hadMeta || from == "" || from == branch || !wire.ValidBranch(from) || !w.refExists(ctx, repoDir, "refs/heads/"+from) {
		return nil
	}
	if w.refExists(ctx, repoDir, "refs/heads/"+branch) {
		return fmt.Errorf("the branch %s of the task cannot be renamed to %s: a local branch of that name exists already; change the branch of the task", from, branch)
	}
	if isClone(clone) && w.refExists(ctx, clone, "refs/heads/"+from) {
		if err := w.git(ctx, gitQuickTimeout, clone, "branch", "-m", "--", from, branch); err != nil {
			return err
		}
	}
	return w.git(ctx, gitQuickTimeout, repoDir, "branch", "-m", "--", from, branch)
}

// A remote branch that is an ancestor of the local one counts as the task's
// own, also when it points at an old commit of the default branch: the next
// push moves it forward.
// refuseForeignBranch fails when a branch of the task's name exists on the
// remote although the task never pushed one. The local branch of the task may
// hold the remote one: then an earlier push of this task did not reach the
// server, and the branch is its own.
func (w *Workspace) refuseForeignBranch(ctx context.Context, repoDir, branch string) error {
	remote := "refs/remotes/origin/" + branch
	local := "refs/heads/" + branch
	if w.refExists(ctx, repoDir, local) && w.git(ctx, gitQuickTimeout, repoDir, "merge-base", "--is-ancestor", remote, local) == nil {
		return nil
	}
	return fmt.Errorf("the branch %s exists on the remote and does not belong to this task; wait until the run ends, open Edit task, set Branch to an unused name, save and retry", branch)
}

// removeCheckout removes a checkout of a mirror, also one git lost track of.
func (w *Workspace) removeCheckout(ctx context.Context, repoDir, target string) {
	_ = w.git(ctx, gitQuickTimeout, repoDir, "worktree", "remove", "--force", "--", target)
	_ = os.RemoveAll(target)
	_ = w.git(ctx, gitQuickTimeout, repoDir, "worktree", "prune")
}

func (w *Workspace) ensureClone(ctx context.Context, repoDir, url string) error {
	if _, err := os.Stat(filepath.Join(repoDir, "HEAD")); err != nil {
		if err := os.MkdirAll(repoDir, 0o700); err != nil {
			return fmt.Errorf("create repository directory: %w", err)
		}
		if err := w.git(ctx, gitQuickTimeout, repoDir, "init", "--bare", "--quiet"); err != nil {
			return err
		}
		if err := w.git(ctx, gitQuickTimeout, repoDir, "remote", "add", "--", "origin", url); err != nil {
			return err
		}
	} else if err := w.git(ctx, gitQuickTimeout, repoDir, "remote", "set-url", "--", "origin", url); err != nil {
		return err
	}
	// The clones of the tasks borrow the objects of the mirror: none is ever pruned.
	// The maintenance a fetch starts ends before the fetch returns: detached, it
	// would write into the mirror outside the lock of the repository.
	for _, kv := range [][2]string{
		{"core.logAllRefUpdates", "true"},
		{"gc.pruneExpire", "never"},
		{"gc.reflogExpireUnreachable", "never"},
		{"maintenance.autoDetach", "false"},
		{"gc.autoDetach", "false"},
	} {
		if err := w.git(ctx, gitQuickTimeout, repoDir, "config", kv[0], kv[1]); err != nil {
			return err
		}
	}
	// The default refspec of "remote add" is +refs/heads/*:refs/remotes/origin/*:
	// a fetch never moves a local branch, so unpushed work stays.
	err := w.git(ctx, gitFetchTimeout, repoDir, "fetch", "--prune", "--quiet", "--", "origin")
	return err
}

// addWorktree makes the clone of a task and checks its branch out.
func (w *Workspace) addWorktree(ctx context.Context, repoDir, worktree string, in PrepareInput) error {
	local := "refs/heads/" + in.Branch
	from := local
	if !w.refExists(ctx, repoDir, from) {
		from = "refs/remotes/origin/" + in.Branch
	}
	if !w.refExists(ctx, repoDir, from) {
		from = "refs/remotes/origin/" + in.DefaultBranch
		if !w.refExists(ctx, repoDir, from) {
			return fmt.Errorf("default branch %q does not exist in the repository", in.DefaultBranch)
		}
	}
	commit, err := w.revParse(ctx, repoDir, from)
	if err != nil {
		return err
	}
	if err := removeTree(worktree); err != nil {
		return fmt.Errorf("remove stale worktree: %w", err)
	}
	if id, ok := w.branchHolder(in); ok {
		return fmt.Errorf("the branch %s is checked out by the task %s already: wait until the run ends, open Edit task, set Branch to an unused name, save and retry", in.Branch, id)
	}
	if err := w.makeClone(ctx, repoDir, worktree, in.RepositoryURL); err != nil {
		return err
	}
	if err := w.git(ctx, gitQuickTimeout, worktree, "checkout", "--quiet", "--no-track", "-B", in.Branch, commit, "--"); err != nil {
		return err
	}
	return w.git(ctx, gitQuickTimeout, repoDir, "update-ref", "--", local, commit)
}

// branchHolder is another task of the repository that has a clone on the branch:
// the mirror keeps one branch of a name.
func (w *Workspace) branchHolder(in PrepareInput) (uuid.UUID, bool) {
	repo, err := wire.ParseRepository(in.RepositoryURL)
	if err != nil {
		return uuid.Nil, false
	}
	for _, id := range w.Tasks() {
		dir, err := w.TaskDir(id)
		if err != nil || id == in.TaskID || !isClone(filepath.Join(dir, "worktree")) {
			continue
		}
		if m, ok := w.readMeta(dir); ok && m.Repository == repo.Key() && m.recordedBranch() == in.Branch {
			return id, true
		}
	}
	return uuid.Nil, false
}

// fetchedTip distinguishes a missing ref from a failed lookup. A prefix can
// also match nested branches, so only use the exact ref.
func (w *Workspace) fetchedTip(ctx context.Context, mirror, branch string) (string, error) {
	ref := "refs/remotes/origin/" + branch
	out, err := w.gitOutput(ctx, gitQuickTimeout, mirror, "for-each-ref", "--format=%(refname) %(objectname) %(symref)", ref)
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(out) {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == ref {
			if len(fields) != 2 || !wire.ValidCommit(fields[1]) {
				return "", errors.New("invalid remote task ref")
			}
			return fields[1], nil
		}
	}
	return "", nil
}

func (w *Workspace) refExists(ctx context.Context, dir, ref string) bool {
	err := w.git(ctx, gitQuickTimeout, dir, "show-ref", "--verify", "--quiet", "--", ref)
	return err == nil
}

// syncWithRemote brings the worktree of a task in line with its branch on the
// remote before a run, after the fetch. Somebody else may have pushed to the
// branch or rewritten it, for example a person who squashed its commits. The
// push after the run replaces the remote branch, and its lease is no guard
// here, because the fetch already told the runner about the new remote commit.
// So the worktree must hold what the remote holds before the agent starts:
//
//   - The remote branch is part of the local one: nothing to do, the local
//     commits are work that is not pushed yet.
//   - The remote commit is the task's own, see ownTip: the worktree wins, for
//     example after a rebase that was not pushed. The next push replaces the
//     remote branch, and its lease still protects a newer commit.
//   - The local branch is part of the remote one: the worktree moves forward.
//   - The local branch has no commit beyond the default branch and the remote
//     one has: the worktree takes the remote one, for example after
//     startFromDefault moved an empty branch and somebody else pushed to it.
//   - Both have commits the other lacks, with the same files: the remote one is
//     a rewrite of the same work, and the worktree takes it.
//   - Both have commits the other lacks, with different files, and the local
//     commits give the files of the remote branch once they are applied to the
//     newer commit of the default branch it starts from: somebody rebased the
//     same work, and the worktree takes it. Unsigned commits are signed again.
//   - Any other difference: nobody can tell which side to keep, so the run
//     fails and names both.
//
// The worktree never moves over changes that are not committed, or over an
// untracked file at a path the new commit writes.
func (w *Workspace) syncWithRemote(ctx context.Context, repoDir, taskDir, worktree, branch, defaultBranch string, own bool) error {
	local, remote := "refs/heads/"+branch, "refs/remotes/origin/"+branch
	if !w.refExists(ctx, worktree, remote) || !w.refExists(ctx, worktree, local) {
		return nil
	}
	contains := func(whole, part string) bool {
		return w.isAncestor(ctx, worktree, part, whole)
	}
	if contains(local, remote) || own {
		return nil
	}
	target := remote
	var rebased string
	base := "refs/remotes/origin/" + defaultBranch
	// A local branch without commits of its own has nothing to lose.
	emptyLocal := contains(base, local) && !contains(base, remote)
	if !emptyLocal && !contains(remote, local) && w.git(ctx, gitQuickTimeout, worktree, "diff", "--quiet", local, remote) != nil {
		var err error
		rebased, err = w.rebasedElsewhere(ctx, repoDir, taskDir, local, remote, defaultBranch)
		if err != nil {
			return err
		}
		if rebased == "" {
			return fmt.Errorf("the branch %s changed on the remote, and the worktree of the task holds other commits that are not pushed: "+
				"a person must decide which side to keep, push that side to the branch and remove the other", branch)
		}
		target = rebased
	}
	// The reset below moves HEAD, which moves the branch only while HEAD is on it.
	if on, err := w.gitOutput(ctx, gitQuickTimeout, worktree, "symbolic-ref", "--quiet", "HEAD"); err != nil || strings.TrimSpace(on) != local {
		return fmt.Errorf("the branch %s changed on the remote, and the worktree of the task is not on this branch: "+
			"a person must check the branch out in the worktree again", branch)
	}
	if err := w.git(ctx, gitQuickTimeout, worktree, "diff", "--quiet", "HEAD"); err != nil {
		return fmt.Errorf("the branch %s changed on the remote, and the worktree of the task holds changes that are not committed", branch)
	}
	if err := w.refuseOverwrite(ctx, worktree, target); err != nil {
		return err
	}
	if err := w.git(ctx, gitQuickTimeout, worktree, "reset", "--hard", "--quiet", target); err != nil {
		return err
	}
	return w.importBranch(ctx, repoDir, worktree, branch)
}

// startFromDefault moves the branch of a task to the current default branch
// before a run, after the fetch, when there is nothing on it to keep: neither
// the local branch nor the one on the remote, if there is one, has a commit of
// its own, and the worktree stands on the branch. What the server knows about a
// push does not count: it may name a branch as pushed that never was. The
// remote branch follows with the push after the run. A detached HEAD or a
// rebase in progress may hold commits the branch does not show, so such a
// worktree stays. The move keeps uncommitted changes. When a file is in the
// way, ignored or not, the worktree stays on the old commit and the returned
// reason says why.
func (w *Workspace) startFromDefault(ctx context.Context, worktree string, in PrepareInput) string {
	ref, base := "refs/heads/"+in.Branch, "refs/remotes/origin/"+in.DefaultBranch
	if !w.refExists(ctx, worktree, base) {
		return ""
	}
	// The branch on the remote has a commit of its own.
	remote := "refs/remotes/origin/" + in.Branch
	if w.refExists(ctx, worktree, remote) && !w.isAncestor(ctx, worktree, remote, base) {
		return ""
	}
	head, err := w.gitOutput(ctx, gitQuickTimeout, worktree, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || strings.TrimSpace(head) != ref {
		return ""
	}
	// No commit of the default branch is missing: there is nowhere to move.
	if w.git(ctx, gitQuickTimeout, worktree, "merge-base", "--is-ancestor", base, ref) == nil {
		return ""
	}
	// The branch has a commit of its own.
	if !w.isAncestor(ctx, worktree, ref, base) {
		return ""
	}
	// git reset --keep replaces an ignored file without a word.
	if err := w.refuseOverwrite(ctx, worktree, base); err != nil {
		return err.Error()
	}
	// Never --hard: files an earlier run left must not be lost for this.
	if err := w.git(ctx, gitQuickTimeout, worktree, "reset", "--keep", "--quiet", base); err != nil {
		return err.Error()
	}
	return ""
}

// Push pushes the branch of a task to the remote. The branch belongs to the
// task, and an agent may rebase it or reword its commits, so the push replaces
// the remote branch, but only when the remote still is what the runner last
// saw: the lease refuses to overwrite a commit somebody else pushed.
//
// A branch that is not on the remote and holds no commit beyond the default
// branch is not pushed: it carries no work, and the name may still change. An
// empty defaultBranch, which an older meta file leaves, always pushes. Push
// reports whether the branch is on the remote after the call.
//
// Before it pushes, it reads the commits of the branch for secrets: a
// *SecretError refuses the push, and so does a check that fails.
//
// A push that is already done is not repeated: when the remote branch equals
// the local one, nothing is pushed. beforePush, which may be nil, is called
// right before the push, and its error stops it. After an error or a timeout
// the remote is asked before the push counts as failed, because the push may
// have gone through and only its answer got lost.
func (w *Workspace) Push(ctx context.Context, taskID uuid.UUID, branch, defaultBranch string, set *secrets.Set, beforePush func(context.Context, string, string) error) (bool, error) {
	if !wire.ValidTaskBranch(branch) || (defaultBranch != "" && !wire.ValidBranch(defaultBranch)) {
		return false, errors.New("branch name is not valid")
	}
	mirror, worktree, release, err := w.taskClone(ctx, taskID)
	defer release()
	if err != nil {
		return false, err
	}
	ref, remote := "refs/heads/"+branch, "refs/remotes/origin/"+branch
	tip, err := w.revParse(ctx, mirror, ref)
	if err != nil {
		return false, err
	}
	// What the task last saw on the remote: the push replaces only that. The
	// agent may have pushed itself.
	seen, err := w.revParse(ctx, worktree, remote)
	if err != nil || !commitSHA.MatchString(seen) {
		seen = ""
	}
	if defaultBranch != "" && seen == "" && !w.refExists(ctx, mirror, remote) {
		base := "refs/remotes/origin/" + defaultBranch
		out, err := w.gitOutput(ctx, gitQuickTimeout, mirror, "rev-list", "--count", base+".."+ref)
		if err == nil && strings.TrimSpace(out) == "0" {
			return false, nil
		}
	}
	// The mirror learns what is on the remote, so the check reads what is new
	// and can tell what is published already.
	if err := w.git(ctx, gitFetchTimeout, mirror, "fetch", "--prune", "--quiet", "--", "origin"); err != nil {
		return false, err
	}
	if err := w.scanPush(ctx, mirror, ref, defaultBranch, set); err != nil {
		return false, err
	}
	// The remote may have the commit already, after a push that failed late.
	if w.remoteIs(ctx, mirror, ref, tip) {
		return true, w.recordPush(ctx, worktree, branch, tip)
	}
	if beforePush != nil {
		if err := beforePush(ctx, tip, seen); err != nil {
			return false, err
		}
	}
	if err := w.git(ctx, gitPushTimeout, mirror, "push", "--quiet", "--force-with-lease="+ref+":"+seen, "--", "origin", tip+":"+ref); err != nil {
		if !w.remoteIs(ctx, mirror, ref, tip) {
			return false, err
		}
		// The time of the push may be over, the note in the clone is still due.
		ctx = context.WithoutCancel(ctx)
	}
	if err := w.recordPush(ctx, worktree, branch, tip); err != nil {
		return true, err
	}
	return true, nil
}

// remoteIs reports whether the remote says that ref is at commit. It asks also
// after the time of ctx ran out, but not after ctx was canceled.
func (w *Workspace) remoteIs(ctx context.Context, dir, ref, commit string) bool {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		ctx = context.WithoutCancel(ctx)
	}
	out, err := w.gitOutput(ctx, gitLsRemoteTimeout, dir, "ls-remote", "--", "origin", ref)
	if err != nil {
		return false
	}
	for line := range strings.Lines(out) {
		if fields := strings.Fields(line); len(fields) == 2 && fields[1] == ref {
			return fields[0] == commit
		}
	}
	return false
}

// NewCommits counts the commits of the branch or the HEAD of the worktree of a
// task that neither the commit since nor the default branch holds. A step that
// only looked at newer commits of the default branch made none. The default
// branch is read from the mirror: the agent can write its clone.
func (w *Workspace) NewCommits(ctx context.Context, taskID uuid.UUID, branch, defaultBranch, since string) (int, error) {
	if !commitSHA.MatchString(since) || !wire.ValidTaskBranch(branch) || (defaultBranch != "" && !wire.ValidBranch(defaultBranch)) {
		return 0, errors.New("the commit or the branch to count from is not valid")
	}
	mirror, worktree, release, err := w.taskClone(ctx, taskID)
	defer release()
	if err != nil {
		return 0, err
	}
	count := func() (int, error) {
		// since..a b counts what a or b holds and since does not. The clone
		// borrows the objects of the mirror, so it knows a commit of the mirror.
		args := []string{"rev-list", "--count", since + "..HEAD", "refs/heads/" + branch}
		if base := "refs/remotes/origin/" + defaultBranch; defaultBranch != "" && w.refExists(ctx, mirror, base) {
			commit, err := w.revParse(ctx, mirror, base)
			if err != nil {
				return 0, err
			}
			args = append(args, "^"+commit)
		}
		out, err := w.gitOutput(ctx, gitQuickTimeout, worktree, args...)
		if err != nil {
			return 0, err
		}
		return strconv.Atoi(strings.TrimSpace(out))
	}
	n, err := count()
	if err != nil || n == 0 {
		return n, err
	}
	// The agent may have fetched commits of the default branch that the mirror lacks.
	if err := w.git(ctx, gitFetchTimeout, mirror, "fetch", "--prune", "--quiet", "--", "origin"); err != nil {
		return 0, err
	}
	return count()
}

// Head returns the commit the worktree of a task stands on.
func (w *Workspace) Head(ctx context.Context, taskID uuid.UUID) (string, error) {
	if err := w.upgrade(ctx, taskID); err != nil {
		return "", err
	}
	worktree, err := w.WorktreeDir(taskID)
	if err != nil {
		return "", err
	}
	out, err := w.gitOutput(ctx, gitQuickTimeout, worktree, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// RemoteCommit returns the commit of the branch of a task on the remote, as the
// runner last saw it: the last fetch or push. It returns "" when the clone of
// the task has no such remote branch.
func (w *Workspace) RemoteCommit(ctx context.Context, taskID uuid.UUID, branch string) (string, error) {
	if !wire.ValidTaskBranch(branch) {
		return "", errors.New("branch name is not valid")
	}
	if err := w.upgrade(ctx, taskID); err != nil {
		return "", err
	}
	worktree, err := w.WorktreeDir(taskID)
	if err != nil {
		return "", err
	}
	remote := "refs/remotes/origin/" + branch
	if !w.refExists(ctx, worktree, remote) {
		return "", nil
	}
	return w.revParse(ctx, worktree, remote)
}

// Unpushed reports whether the worktree holds commits that are not on the
// remote branch of the task, as the last fetch saw it. A branch the remote
// does not have yet holds such commits when it is ahead of the default branch.
// When neither HEAD nor the remote branch has a commit beyond the default
// branch, there are none, also when the two differ: startFromDefault moved an
// empty branch.
func (w *Workspace) Unpushed(ctx context.Context, taskID uuid.UUID, branch, defaultBranch string) (bool, error) {
	if err := w.upgrade(ctx, taskID); err != nil {
		return false, err
	}
	worktree, err := w.WorktreeDir(taskID)
	if err != nil {
		return false, err
	}
	head, err := w.Head(ctx, taskID)
	if err != nil {
		return false, err
	}
	remote := "refs/remotes/origin/" + branch
	if w.refExists(ctx, worktree, remote) {
		base := "refs/remotes/origin/" + defaultBranch
		if w.isAncestor(ctx, worktree, head, base) && w.isAncestor(ctx, worktree, remote, base) {
			return false, nil
		}
		tip, err := w.gitOutput(ctx, gitQuickTimeout, worktree, "rev-parse", remote)
		if err != nil {
			return false, err
		}
		return head != strings.TrimSpace(tip), nil
	}
	out, err := w.gitOutput(ctx, gitQuickTimeout, worktree, "rev-list", "--count", "refs/remotes/origin/"+defaultBranch+"..HEAD")
	if err != nil {
		return false, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// Cleanup removes the worktree, the local branch, the run directories and the
// spool of a task. It succeeds when there is nothing to remove.
func (w *Workspace) Cleanup(ctx context.Context, taskID uuid.UUID, branch string) error {
	taskDir, err := w.TaskDir(taskID)
	if err != nil {
		return err
	}
	var m meta
	if data, err := os.ReadFile(filepath.Join(taskDir, "meta.json")); err == nil { //nolint:gosec // the path comes from SafeJoin
		_ = json.Unmarshal(data, &m)
	}
	// One lock at a time: the read-only checkouts first, each under the lock
	// of its repository, then the own repository.
	for _, key := range m.Readonly {
		w.cleanupReadonly(ctx, taskDir, key)
	}
	if m.Repository != "" {
		defer w.lock(m.Repository)()
	}
	if recorded := m.recordedBranch(); recorded != "" {
		branch = recorded
	}
	if m.Repository != "" && !strings.ContainsAny(m.Repository, `/\`) {
		if repoDir, err := SafeJoin(w.root, mirrorsDir, m.Repository); err == nil {
			if _, err := os.Stat(repoDir); err == nil {
				_ = w.git(ctx, gitQuickTimeout, repoDir, "worktree", "prune")
				_ = w.git(ctx, gitQuickTimeout, repoDir, "branch", "-D", "--", branch)
			}
		}
	}
	// The home of a task may hold folders an agent made read-only.
	if err := removeTree(taskDir); err != nil {
		return fmt.Errorf("remove task directory: %w", err)
	}
	if m.Repository != "" {
		w.removeLegacy(m.Repository)
	}
	return nil
}

// readMeta reads the meta file of a task.
func (w *Workspace) readMeta(taskDir string) (meta, bool) {
	var m meta
	data, err := os.ReadFile(filepath.Join(taskDir, "meta.json")) //nolint:gosec // the path comes from SafeJoin
	if err != nil || json.Unmarshal(data, &m) != nil {
		return meta{}, false
	}
	return m, true
}

func (w *Workspace) cleanupReadonly(_ context.Context, taskDir, key string) {
	if strings.ContainsAny(key, `/\`) {
		return
	}
	target, err := SafeJoin(filepath.Join(taskDir, "readonly"), key)
	if err != nil {
		return
	}
	defer w.lock(key)()
	_ = removeTree(target)
}

// TaskRepository returns the repository key recorded for a task, when the
// runner knows the task.
func (w *Workspace) TaskRepository(taskID uuid.UUID) (string, bool) {
	dir, err := w.TaskDir(taskID)
	if err != nil {
		return "", false
	}
	data, err := os.ReadFile(filepath.Join(dir, "meta.json")) //nolint:gosec // the path comes from SafeJoin
	if err != nil {
		return "", false
	}
	var m meta
	if json.Unmarshal(data, &m) != nil || m.Repository == "" {
		return "", false
	}
	return m.Repository, true
}

// Tasks lists the tasks that have a directory on this runner.
func (w *Workspace) Tasks() []uuid.UUID {
	entries, err := os.ReadDir(filepath.Join(w.root, "tasks"))
	if err != nil {
		return nil
	}
	var ids []uuid.UUID
	for _, e := range entries {
		if id, err := uuid.Parse(e.Name()); err == nil && e.IsDir() {
			ids = append(ids, id)
		}
	}
	return ids
}

// RunRef names a run directory found on disk. A run of a turn of an initiative
// has an InitiativeID and no TaskID.
type RunRef struct {
	TaskID       uuid.UUID
	InitiativeID uuid.UUID
	RunID        uuid.UUID
	Dir          string
}

// Runs lists the run directories on disk.
func (w *Workspace) Runs() []RunRef {
	var refs []RunRef
	for _, taskID := range w.Tasks() {
		dir, err := SafeJoin(w.root, "tasks", taskID.String(), "runs")
		if err != nil {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if id, err := uuid.Parse(e.Name()); err == nil && e.IsDir() {
				refs = append(refs, RunRef{TaskID: taskID, RunID: id, Dir: filepath.Join(dir, e.Name())})
			}
		}
	}
	inits, err := os.ReadDir(filepath.Join(w.root, "initiatives"))
	if err != nil {
		return refs
	}
	for _, in := range inits {
		initiativeID, err := uuid.Parse(in.Name())
		if err != nil || !in.IsDir() {
			continue
		}
		dir, err := SafeJoin(w.root, "initiatives", initiativeID.String(), "runs")
		if err != nil {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if id, err := uuid.Parse(e.Name()); err == nil && e.IsDir() {
				refs = append(refs, RunRef{InitiativeID: initiativeID, RunID: id, Dir: filepath.Join(dir, e.Name())})
			}
		}
	}
	return refs
}

func (w *Workspace) sessionFile(taskID, sessionID uuid.UUID) (dir, file string, err error) {
	dir, err = SafeJoin(w.root, "tasks", taskID.String(), "sessions")
	if err != nil {
		return "", "", err
	}
	file, err = SafeJoin(dir, sessionID.String())
	return dir, file, err
}

// StoredAgentSession returns the session ID the agent program uses for a
// session of windkraft, when an earlier run stored one. The ID is a token of up
// to 128 letters, digits, dashes and underscores.
func (w *Workspace) StoredAgentSession(taskID, sessionID uuid.UUID) (string, bool) {
	_, file, err := w.sessionFile(taskID, sessionID)
	if err != nil {
		return "", false
	}
	data, err := os.ReadFile(file) //nolint:gosec // the path comes from SafeJoin
	if err != nil {
		return "", false
	}
	id := strings.TrimSpace(string(data))
	if !agentSessionPattern.MatchString(id) {
		return "", false
	}
	return id, true
}

// agentSessionPattern is what a stored agent session ID looks like: a UUID of
// Claude Code or the token an agent such as Codex chose itself. The ID ends up
// in the arguments of a command, so it is a bounded token that does not start with a dash and never a path.
var agentSessionPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,127}$`)

// StoreAgentSession remembers the agent session ID of a session of windkraft.
// Call it only after a run that produced output: the agent program has a
// session to resume then.
func (w *Workspace) StoreAgentSession(taskID, sessionID uuid.UUID, agentSession string) error {
	dir, file, err := w.sessionFile(taskID, sessionID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create session directory: %w", err)
	}
	return WriteFileAtomic(file, []byte(agentSession+"\n"))
}

// UsageTotal is what an agent reported as the tokens of a whole session, kept
// with the agent session ID it belongs to. An agent whose turn event counts the
// whole thread needs it to find the tokens of one run.
type UsageTotal struct {
	AgentSession        string `json:"agent_session"`
	InputTokens         int64  `json:"input_tokens"`
	OutputTokens        int64  `json:"output_tokens"`
	CacheReadTokens     int64  `json:"cache_read_tokens"`
	CacheCreationTokens int64  `json:"cache_creation_tokens"`
}

func (w *Workspace) usageTotalFile(taskID, sessionID uuid.UUID) (dir, file string, err error) {
	dir, file, err = w.sessionFile(taskID, sessionID)
	return dir, file + ".usage", err
}

// StoredUsageTotal returns the totals stored for a session of windkraft.
func (w *Workspace) StoredUsageTotal(taskID, sessionID uuid.UUID) (UsageTotal, bool) {
	_, file, err := w.usageTotalFile(taskID, sessionID)
	if err != nil {
		return UsageTotal{}, false
	}
	data, err := os.ReadFile(file) //nolint:gosec // the path comes from SafeJoin
	if err != nil {
		return UsageTotal{}, false
	}
	var t UsageTotal
	if json.Unmarshal(data, &t) != nil || !agentSessionPattern.MatchString(t.AgentSession) {
		return UsageTotal{}, false
	}
	return t, true
}

// StoreUsageTotal remembers the totals of a session of windkraft.
func (w *Workspace) StoreUsageTotal(taskID, sessionID uuid.UUID, t UsageTotal) error {
	dir, file, err := w.usageTotalFile(taskID, sessionID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create session directory: %w", err)
	}
	data, err := json.Marshal(t)
	if err != nil {
		return fmt.Errorf("encode the usage total: %w", err)
	}
	return WriteFileAtomic(file, append(data, '\n'))
}

// TaskBranch returns the branch and the default branch recorded for a task.
// The default branch is empty when an older meta file has none.
func (w *Workspace) TaskBranch(taskID uuid.UUID) (branch, defaultBranch string, ok bool) {
	dir, err := w.TaskDir(taskID)
	if err != nil {
		return "", "", false
	}
	m, found := w.readMeta(dir)
	if !found {
		return "", "", false
	}
	branch = m.recordedBranch()
	return branch, m.DefaultBranch, branch != ""
}

func writeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode %s: %w", filepath.Base(path), err)
	}
	return WriteFileAtomic(path, data)
}

// WriteFileAtomic writes a file through a temporary file and a rename.
func WriteFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("rename %s: %w", filepath.Base(path), err)
	}
	return nil
}

// git runs git with an argument list and drops its output. It never prompts and never uses a shell.
func (w *Workspace) git(ctx context.Context, timeout time.Duration, dir string, args ...string) error {
	_, err := w.gitOutput(ctx, timeout, dir, args...)
	return err
}

// gitOutput is git and returns what git wrote to its standard output.
func (w *Workspace) gitOutput(ctx context.Context, timeout time.Duration, dir string, args ...string) (string, error) {
	for _, a := range args {
		if !safeGitArg(a) {
			return "", fmt.Errorf("git %s: refused an argument that could be read as an option", args[0])
		}
	}
	return w.run(ctx, timeout, dir, args[0], nil, nil, args)
}

// run runs git with the limits and the environment of the runner. In a clone an
// agent can write, git runs no hook and no fsmonitor program, because both come
// from content the runner does not trust. When the sandbox boxes, git also runs
// in a box there, with the paths of write besides the clone. name is what an
// error calls the command. The caller vouches for every argument.
func (w *Workspace) run(ctx context.Context, timeout time.Duration, dir, name string, stdin io.Reader, env, args []string, write ...string) (string, error) {
	base := w.BaseEnv()
	if clone, key, ok := w.cloneOf(dir); ok {
		args = append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}, args...)
		if w.sandbox().Boxed() {
			return w.runProgram(ctx, timeout, name, w.gitBox(clone, key, dir, env, write...), "git", stdin, args...)
		}
	}
	full := config.ChildEnv(base, append([]string{"GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=true", "LC_ALL=C"}, env...)...)
	if !hasVariable(base, "GIT_SSH_COMMAND") {
		full = append(full, "GIT_SSH_COMMAND=ssh -oBatchMode=yes")
	}
	return runCommand(ctx, timeout, name, boundary.None{}, boundary.Box{Env: full, Dir: dir}, "git", stdin, args...)
}

// runProgram runs a program in a box of the boundary.
func (w *Workspace) runProgram(ctx context.Context, timeout time.Duration, name string, box boundary.Box, program string, stdin io.Reader, args ...string) (string, error) {
	return runCommand(ctx, timeout, name, w.sandbox(), box, program, stdin, args...)
}

func runCommand(ctx context.Context, timeout time.Duration, name string, sandbox boundary.Boundary, box boundary.Box, program string, stdin io.Reader, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd, err := sandbox.Command(ctx, box, program, args...)
	if err != nil {
		return "", noAnswer{fmt.Errorf("git %s: %w", name, err)}
	}
	cmd.Stdin = stdin
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Start()
	cmd.Started()
	if err == nil {
		err = cmd.Wait()
	}
	if sandbox.Boxed() {
		cmd.Close()
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			failed := &gitError{name: name, err: err, stderr: stderr.String()}
			// The context counts too: on Windows a killed process has an exit code.
			if ctx.Err() != nil || !exit.Exited() {
				return "", noAnswer{failed}
			}
			if name == "merge-tree" && exit.ExitCode() == 1 {
				return stdout.String(), failed
			}
			return "", failed
		}
		return "", noAnswer{fmt.Errorf("git %s: %w", name, err)}
	}
	return stdout.String(), nil
}

// gitError is a git call that ended with an error. It keeps the whole error
// output, which HostCause reads.
type gitError struct {
	name   string
	err    error
	stderr string
}

func (e *gitError) Error() string {
	return fmt.Sprintf("git %s: %v: %s", e.name, e.err, truncate(strings.TrimSpace(e.stderr), 1000))
}

func (e *gitError) Unwrap() error { return e.err }

// gitFlags are the options this package passes to git.
var gitFlags = map[string]bool{
	"--bare": true, "--quiet": true, "--prune": true, "--verify": true,
	"--hard": true, "--keep": true, "--is-ancestor": true, "--count": true, "-m": true,
	"--detach": true, "--heads": true, "--no-tags": true, "--no-track": true, "--force": true, "--force-with-lease": true, "-b": true, "-D": true, "--": true,
	"--signoff": true, "--gpg-sign": true, "--no-gpg-sign": true, "--force-rebase": true, "--unmerged": true,
	publicationMessageFormat: true,
	"--walk-reflogs":         true, "--max-count=1": true, "--format=%s": true, "--format=%cn <%ce>%x1f%(trailers:key=Signed-off-by,valueonly,separator=%x1f)%x1e": true, "--format=%H %gs": true, "--format=%H %gd": true, "--date=unix": true,
	"--grep-reflog=^update by push$": true, "--git-path": true,
	"--name-only": true, "--no-renames": true, "--diff-filter=A": true, "--others": true, "--get": true, "--file": true, "--no-includes": true, "--symref": true, "-z": true,
	"--count=1": true, "--contains": true, "--local": true, "--replace-all": true,
	"--stdin": true, "--create-reflog": true, "-e": true, "-B": true,
	"--porcelain": true, "--untracked-files=all": true, "--ignore-submodules=none": true, "--branches": true, "--not": true,
	"--format=%(refname) %(objectname) %(symref)": true, "--format=%(objectname)": true,
	"--diff-merges=combined": true, "--format=": true, "-l": true, "--batch": true, "--format=%H%x1f%(trailers:key=Signed-off-by,valueonly,separator=%x2c)%x1e": true, "--header": true,
}

// leasePattern is the lease of a push that names the commit the remote branch
// must still be at.
var leasePattern = regexp.MustCompile(`^--force-with-lease=refs/heads/[^:]+:([0-9a-f]{40}([0-9a-f]{24})?)?$`)

// safeGitArg refuses a value that git would read as an option, unless it is one
// of the options of this package, and refuses control characters.
func safeGitArg(a string) bool {
	if strings.ContainsAny(a, "\x00\r\n") {
		return false
	}
	return !strings.HasPrefix(a, "-") || gitFlags[a] || leasePattern.MatchString(a)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// IsNotExist reports whether an error says a file is missing.
func IsNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }

// OriginTip reads the actual task ref from the remote configured in the runner's mirror.
func (w *Workspace) OriginTip(ctx context.Context, taskID uuid.UUID, branch string) (string, error) {
	dir, err := w.TaskDir(taskID)
	if err != nil {
		return "", err
	}
	m, ok := w.readMeta(dir)
	if !ok || m.recordedBranch() != branch || !wire.ValidTaskBranch(branch) {
		return "", errors.New("unknown task branch")
	}
	mirror, err := SafeJoin(w.root, mirrorsDir, m.Repository)
	if err != nil {
		return "", err
	}
	ref := "refs/heads/" + branch
	out, err := w.gitOutput(ctx, gitLsRemoteTimeout, mirror, "ls-remote", "--", "origin", ref)
	if err != nil {
		return "", err
	}
	if out == "" {
		return "", nil
	}
	fields := strings.Fields(out)
	if len(fields) != 2 || fields[1] != ref || !wire.ValidCommit(fields[0]) {
		return "", errors.New("invalid origin ref")
	}
	return fields[0], nil
}

// RecordedTip recovers the prepared tip for runs from before push confirmation.
// Only a push from the same clone can replace it. A fetch alone cannot.
func (w *Workspace) RecordedTip(ctx context.Context, taskID uuid.UUID, branch string) string {
	dir, err := w.TaskDir(taskID)
	if err != nil || branch == "" {
		return ""
	}
	m, ok := w.readMeta(dir)
	if !ok || m.recordedBranch() != branch {
		return ""
	}
	clone := filepath.Join(dir, "worktree")
	remote := "refs/remotes/origin/" + branch
	if isClone(clone) {
		if tip, err := w.revParse(ctx, clone, remote); err == nil && w.updatedByPush(ctx, clone, remote, tip) {
			return tip
		}
	}
	return m.RemoteTip
}
