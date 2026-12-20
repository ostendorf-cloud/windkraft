// SPDX-License-Identifier: Elastic-2.0

// Package workspace manages the files of the runner under its work directory:
// a bare clone per repository, a git worktree per task, a directory per run.
//
//	<root>/repos/<owner>__<name>/            bare clone of one repository
//	<root>/tasks/<task id>/meta.json         repository and task number
//	<root>/tasks/<task id>/worktree/         git worktree on windkraft/<task number>
//	<root>/tasks/<task id>/sessions/<id>     agent session ID of a windkraft session
//	<root>/tasks/<task id>/runs/<run id>/    brief.md, result.json, spool and state of one run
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
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// File names inside a run directory.
const (
	BriefFile  = "brief.md"
	ResultFile = "result.json"
)

const (
	gitFetchTimeout = 10 * time.Minute
	gitPushTimeout  = 2 * time.Minute
	gitQuickTimeout = 30 * time.Second
)

// ErrOutside is returned when a path would leave the work directory.
var ErrOutside = errors.New("path leaves the work directory")

// Workspace is the work directory of the runner.
type Workspace struct {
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
	if err := os.MkdirAll(filepath.Join(abs, "repos"), 0o700); err != nil {
		return nil, fmt.Errorf("create work directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(abs, "tasks"), 0o700); err != nil {
		return nil, fmt.Errorf("create work directory: %w", err)
	}
	return &Workspace{root: abs, locks: map[string]*sync.Mutex{}}, nil
}

// Root returns the absolute work directory.
func (w *Workspace) Root() string { return w.root }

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
	return SafeJoin(w.root, "repos", repo.Key())
}

// TaskDir returns the directory of a task.
func (w *Workspace) TaskDir(taskID uuid.UUID) (string, error) {
	return SafeJoin(w.root, "tasks", taskID.String())
}

// WorktreeDir returns the worktree of a task.
func (w *Workspace) WorktreeDir(taskID uuid.UUID) (string, error) {
	return SafeJoin(w.root, "tasks", taskID.String(), "worktree")
}

// RunDir returns the directory of a run. It lies outside the worktree.
func (w *Workspace) RunDir(taskID, runID uuid.UUID) (string, error) {
	return SafeJoin(w.root, "tasks", taskID.String(), "runs", runID.String())
}

// Branch is the name of the branch of a task.
func Branch(taskNumber int64) string { return fmt.Sprintf("windkraft/%d", taskNumber) }

type meta struct {
	Repository string `json:"repository"`
	TaskNumber int64  `json:"task_number"`
}

// PrepareInput is what a run needs from its start frame.
type PrepareInput struct {
	TaskID        uuid.UUID
	RunID         uuid.UUID
	TaskNumber    int64
	RepositoryURL string
	DefaultBranch string
	Brief         string
}

// Prepared are the paths a run uses.
type Prepared struct {
	Worktree   string
	RunDir     string
	BriefFile  string
	ResultFile string
}

// Prepare fetches the repository, creates the worktree of the task on its
// branch when it is missing and writes the brief into the run directory.
func (w *Workspace) Prepare(ctx context.Context, in PrepareInput) (Prepared, error) {
	repo, err := wire.ParseRepository(in.RepositoryURL)
	if err != nil {
		return Prepared{}, err
	}
	if !wire.ValidBranch(in.DefaultBranch) {
		return Prepared{}, errors.New("default branch is not valid")
	}
	if in.TaskNumber < 1 {
		return Prepared{}, errors.New("task number is not valid")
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
	if err := os.MkdirAll(taskDir, 0o700); err != nil {
		return Prepared{}, fmt.Errorf("create task directory: %w", err)
	}
	if err := writeJSON(filepath.Join(taskDir, "meta.json"), meta{Repository: repo.Key(), TaskNumber: in.TaskNumber}); err != nil {
		return Prepared{}, err
	}
	if _, err := os.Stat(filepath.Join(worktree, ".git")); err != nil {
		if err := w.addWorktree(ctx, repoDir, worktree, in); err != nil {
			return Prepared{}, err
		}
	}
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		return Prepared{}, fmt.Errorf("create run directory: %w", err)
	}
	brief := filepath.Join(runDir, BriefFile)
	if err := os.WriteFile(brief, []byte(in.Brief), 0o600); err != nil {
		return Prepared{}, fmt.Errorf("write brief: %w", err)
	}
	return Prepared{Worktree: worktree, RunDir: runDir, BriefFile: brief, ResultFile: filepath.Join(runDir, ResultFile)}, nil
}

func (w *Workspace) ensureClone(ctx context.Context, repoDir, url string) error {
	if _, err := os.Stat(filepath.Join(repoDir, "HEAD")); err != nil {
		if err := os.MkdirAll(repoDir, 0o700); err != nil {
			return fmt.Errorf("create repository directory: %w", err)
		}
		if err := git(ctx, gitQuickTimeout, repoDir, "init", "--bare", "--quiet"); err != nil {
			return err
		}
		if err := git(ctx, gitQuickTimeout, repoDir, "remote", "add", "--", "origin", url); err != nil {
			return err
		}
	} else if err := git(ctx, gitQuickTimeout, repoDir, "remote", "set-url", "--", "origin", url); err != nil {
		return err
	}
	// The default refspec of "remote add" is +refs/heads/*:refs/remotes/origin/*:
	// a fetch never moves a local branch, so unpushed work stays.
	err := git(ctx, gitFetchTimeout, repoDir, "fetch", "--prune", "--quiet", "--", "origin")
	return err
}

func (w *Workspace) addWorktree(ctx context.Context, repoDir, worktree string, in PrepareInput) error {
	branch := Branch(in.TaskNumber)
	_ = git(ctx, gitQuickTimeout, repoDir, "worktree", "prune")
	if err := os.RemoveAll(worktree); err != nil {
		return fmt.Errorf("remove stale worktree: %w", err)
	}
	switch {
	case refExists(ctx, repoDir, "refs/heads/"+branch):
		err := git(ctx, gitQuickTimeout, repoDir, "worktree", "add", "--quiet", "--", worktree, branch)
		return err
	case refExists(ctx, repoDir, "refs/remotes/origin/"+branch):
		err := git(ctx, gitQuickTimeout, repoDir, "worktree", "add", "--quiet", "--no-track", "-b", branch, "--", worktree, "refs/remotes/origin/"+branch)
		return err
	default:
		base := "refs/remotes/origin/" + in.DefaultBranch
		if !refExists(ctx, repoDir, base) {
			return fmt.Errorf("default branch %q does not exist in the repository", in.DefaultBranch)
		}
		err := git(ctx, gitQuickTimeout, repoDir, "worktree", "add", "--quiet", "--no-track", "-b", branch, "--", worktree, base)
		return err
	}
}

func refExists(ctx context.Context, dir, ref string) bool {
	err := git(ctx, gitQuickTimeout, dir, "show-ref", "--verify", "--quiet", "--", ref)
	return err == nil
}

// Push pushes the branch of a task to the remote. The branch belongs to the
// task, and an agent may rebase it or reword its commits, so the push replaces
// the remote branch, but only when the remote still is what the runner last
// saw: the lease refuses to overwrite a commit somebody else pushed.
func (w *Workspace) Push(ctx context.Context, taskID uuid.UUID, taskNumber int64) error {
	worktree, err := w.WorktreeDir(taskID)
	if err != nil {
		return err
	}
	branch := Branch(taskNumber)
	ref := "refs/heads/" + branch
	err = git(ctx, gitPushTimeout, worktree, "push", "--quiet", "--force-with-lease", "--", "origin", ref+":"+ref)
	return err
}

// Cleanup removes the worktree, the local branch, the run directories and the
// spool of a task. It succeeds when there is nothing to remove.
func (w *Workspace) Cleanup(ctx context.Context, taskID uuid.UUID, taskNumber int64) error {
	taskDir, err := w.TaskDir(taskID)
	if err != nil {
		return err
	}
	var m meta
	if data, err := os.ReadFile(filepath.Join(taskDir, "meta.json")); err == nil { //nolint:gosec // the path comes from SafeJoin
		_ = json.Unmarshal(data, &m)
	}
	if m.Repository != "" {
		defer w.lock(m.Repository)()
	}
	if m.TaskNumber > 0 {
		taskNumber = m.TaskNumber
	}
	if m.Repository != "" && !strings.ContainsAny(m.Repository, `/\`) {
		if repoDir, err := SafeJoin(w.root, "repos", m.Repository); err == nil {
			if _, err := os.Stat(repoDir); err == nil {
				worktree := filepath.Join(taskDir, "worktree")
				_ = git(ctx, gitQuickTimeout, repoDir, "worktree", "remove", "--force", "--", worktree)
				_ = git(ctx, gitQuickTimeout, repoDir, "worktree", "prune")
				_ = git(ctx, gitQuickTimeout, repoDir, "branch", "-D", "--", Branch(taskNumber))
			}
		}
	}
	if err := os.RemoveAll(taskDir); err != nil {
		return fmt.Errorf("remove task directory: %w", err)
	}
	return nil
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

// RunRef names a run directory found on disk.
type RunRef struct {
	TaskID uuid.UUID
	RunID  uuid.UUID
	Dir    string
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
// session of windkraft, when an earlier run stored one.
func (w *Workspace) StoredAgentSession(taskID, sessionID uuid.UUID) (string, bool) {
	_, file, err := w.sessionFile(taskID, sessionID)
	if err != nil {
		return "", false
	}
	data, err := os.ReadFile(file) //nolint:gosec // the path comes from SafeJoin
	if err != nil {
		return "", false
	}
	id, err := uuid.Parse(strings.TrimSpace(string(data)))
	if err != nil {
		return "", false
	}
	return id.String(), true
}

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

// TaskNumber returns the task number recorded for a task.
func (w *Workspace) TaskNumber(taskID uuid.UUID) (int64, bool) {
	dir, err := w.TaskDir(taskID)
	if err != nil {
		return 0, false
	}
	data, err := os.ReadFile(filepath.Join(dir, "meta.json")) //nolint:gosec // the path comes from SafeJoin
	if err != nil {
		return 0, false
	}
	var m meta
	if json.Unmarshal(data, &m) != nil || m.TaskNumber < 1 {
		return 0, false
	}
	return m.TaskNumber, true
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
func git(ctx context.Context, timeout time.Duration, dir string, args ...string) error {
	for _, a := range args {
		if !safeGitArg(a) {
			return fmt.Errorf("git %s: refused an argument that could be read as an option", args[0])
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // fixed program, argument list, values validated by the caller
	cmd.Dir = dir
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = config.ChildEnv(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=true", "LC_ALL=C")
	if _, set := os.LookupEnv("GIT_SSH_COMMAND"); !set {
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -oBatchMode=yes")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return fmt.Errorf("git %s: %w: %s", args[0], err, truncate(strings.TrimSpace(stderr.String()), 1000))
		}
		return fmt.Errorf("git %s: %w", args[0], err)
	}
	return nil
}

// gitFlags are the options this package passes to git.
var gitFlags = map[string]bool{
	"--bare": true, "--quiet": true, "--prune": true, "--verify": true,
	"--no-track": true, "--force": true, "--force-with-lease": true, "-b": true, "-D": true, "--": true,
}

// safeGitArg refuses a value that git would read as an option, unless it is one
// of the options of this package, and refuses control characters.
func safeGitArg(a string) bool {
	if strings.ContainsAny(a, "\x00\r\n") {
		return false
	}
	return !strings.HasPrefix(a, "-") || gitFlags[a]
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// IsNotExist reports whether an error says a file is missing.
func IsNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }
