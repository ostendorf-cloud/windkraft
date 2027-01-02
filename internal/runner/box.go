// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
	"github.com/ostendorf-cloud/windkraft/internal/runner/plugins"
	"github.com/ostendorf-cloud/windkraft/internal/runner/signing"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// gpgInBox is why a runner that signs with GPG cannot use the box.
const gpgInBox = "signing with GPG does not work in the box of an agent: set up SSH signing for the runner user " +
	"(git config --global gpg.format ssh, git config --global user.signingkey <path of the key>)"

// outsideOnly are the variables of the runner an agent in a box never gets:
// each leads to a login or a service of the host, or is set for the box.
var outsideOnly = []string{
	checks.PlaywrightSkipBrowserGC,
	"DBUS_SESSION_BUS_ADDRESS", "XDG_RUNTIME_DIR", "GNUPGHOME", "GH_CONFIG_DIR", "GH_TOKEN", "GITHUB_TOKEN",
	"GIT_SSH_COMMAND", "GIT_CONFIG_GLOBAL", "SSH_AUTH_SOCK",
}

func without(env, names []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(names, name)
	})
}

func lookupEnv(env []string) func(string) string {
	return func(name string) string {
		for i := len(env) - 1; i >= 0; i-- {
			if value, ok := strings.CutPrefix(env[i], name+"="); ok {
				return value
			}
		}
		return ""
	}
}

// runBox is the box of one run. Every program of the run that runs something
// the repository says, or the agent itself, runs in it.
type runBox struct {
	sandbox boundary.Boundary
	// box holds the paths. The environment and the directory come from the caller.
	box boundary.Box
	// env is added to the environment of every program in the box.
	env []string
	// realHome is the home of the runner user, taskHome what the box sees there.
	realHome, taskHome string
	// pathDirs are added to the PATH of the box.
	pathDirs []string
	// agents is how the box starts an agent program, by the name the host uses.
	agents map[string][]string
	// cacheDir holds the caches of the repository, empty without them.
	cacheDir   string
	pluginDir  string
	claudeTree plugins.ClaudeTree
	// runnerFrom and runnerAt differ when the runner lies elsewhere in the box.
	runnerFrom, runnerAt string
	// extState are the directories of the agent outside the home that the home
	// of the task keeps.
	extState []string
	logins   *loginBox
	signer   *signing.Key
	// statusFile is the status line file of Claude Code in the home of the task,
	// hostStatusFile the one the runner reads.
	statusFile, hostStatusFile string
}

// caches are the directories below the home the runs of one repository share.
var caches = map[string]string{
	"cache":        ".cache",
	"mise":         ".local/share/mise",
	miseUnfinished: filepath.Join(".local/state/mise", miseUnfinishedDir),
	"go":           "go",
	"npm":          ".npm",
	"pnpm":         ".local/share/pnpm",
}

// mise notes an install that did not end in this folder of its state, and the
// next `mise install` does it again. Runs that share the data of mise need the
// notes too. The rest of the state, such as the trusted configs, belongs to a task.
const (
	miseUnfinished    = "mise-incomplete-installs"
	miseUnfinishedDir = "incomplete-installs"
)

// cacheTargets is where a box mounts each cache, by name. mise keeps its data
// where MISE_DATA_DIR says and its state where MISE_STATE_DIR says, and the box
// gets both variables like the runner.
func cacheTargets(env []string) map[string]string {
	get := lookupEnv(env)
	out := map[string]string{}
	if home := get("HOME"); filepath.IsAbs(home) {
		for name, rel := range caches {
			out[name] = filepath.Join(home, rel)
		}
	}
	if dir := get("MISE_DATA_DIR"); filepath.IsAbs(dir) {
		out["mise"] = filepath.Clean(dir)
	}
	if dir := get("MISE_STATE_DIR"); filepath.IsAbs(dir) {
		out[miseUnfinished] = filepath.Join(dir, miseUnfinishedDir)
	}
	return out
}

// pnpmStoreEnv puts the store of pnpm into its cache. pnpm wants its store on the
// file system of the project, and in a box every mount counts as one of its own:
// it would make the store in the clone of the task. pnpm 11 and later read the
// first name, older versions the second.
func pnpmStoreEnv(cache string) []string {
	store := filepath.Join(cache, "store")
	return []string{"pnpm_config_store_dir=" + store, "npm_config_store_dir=" + store}
}

// newRunBox prepares the box of a run. It returns nil when the runner works
// without a box.
func (r *Runner) newRunBox(ctx context.Context, run *run, f *wire.Start, adapter agent.Adapter, prep workspace.Prepared) (*runBox, error) {
	if !r.sandbox.Boxed() {
		return nil, nil
	}
	base := r.o.Workspace.BaseEnv()
	getenv := lookupEnv(base)
	realHome := getenv("HOME")
	if !filepath.IsAbs(realHome) {
		return nil, errors.New("the box needs HOME of the runner user")
	}
	// The home of a turn goes with its directory. A task keeps its own, with
	// the sessions of its agents, so a run can resume.
	taskHome := filepath.Join(prep.RunDir, "home")
	if f.InitiativeID == uuid.Nil && !f.PublicationHelper {
		taskDir, err := r.o.Workspace.TaskDir(f.TaskID)
		if err != nil {
			return nil, err
		}
		taskHome = filepath.Join(taskDir, "home")
	}
	if err := os.MkdirAll(taskHome, 0o700); err != nil {
		return nil, fmt.Errorf("create the home of the task: %w", err)
	}
	var shared []boundary.Mount
	var pnpmStore []string
	var cacheDir string
	if key, ok := r.o.Workspace.TaskRepository(f.TaskID); ok && f.InitiativeID == uuid.Nil {
		var err error
		if cacheDir, shared, pnpmStore, err = r.takeCaches(key, base); err != nil {
			return nil, err
		}
	}
	b, err := r.homeBox(adapter, getenv, realHome, taskHome, shared, run.log)
	if err != nil {
		return nil, err
	}
	b.env = pnpmStore
	b.env = append(b.env, checks.PlaywrightBrowserEnv)
	b.cacheDir = cacheDir
	// A box that is not returned keeps no login.
	ready := false
	defer func() {
		if !ready {
			b.removePlugins()
			r.logins.remove(b.logins)
		}
	}()

	if err := b.pluginFiles(adapter, getenv, prep.Worktree, f.InitiativeID == uuid.Nil); err != nil {
		return nil, err
	}
	hg, err := readHostGit(ctx, base)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(taskHome)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	signingKey := ""
	if key := hg.values["user.signingkey"]; hg.values["gpg.format"] == "ssh" && key != "" {
		if b.signer, err = signing.Load(ctx, key, realHome, getenv("SSH_AUTH_SOCK")); err != nil {
			return nil, err
		}
		signingKey = b.signer.Literal()
	} else if hg.signs() {
		return nil, errors.New(gpgInBox)
	}
	if err := writeInside(root, filepath.Join(".windkraft", "gitconfig"), hg.boxConfig(signingKey)); err != nil {
		return nil, fmt.Errorf("write the git configuration of the task: %w", err)
	}
	b.env = append(b.env, "GIT_CONFIG_GLOBAL="+filepath.Join(realHome, ".windkraft", "gitconfig"))
	if !f.PublicationHelper {
		tokenCtx, cancel := context.WithTimeout(ctx, ghTokenTimeout)
		defer cancel()
		if token, err := r.o.GitHubToken(tokenCtx); err != nil {
			run.log.Warn("the agent gets no login for GitHub", "error", err)
		} else if token != "" {
			b.env = append(b.env, "GH_TOKEN="+token)
		}

	}
	if claude, ok := adapter.(agent.Claude); ok && claude.StatusLineFile != "" {
		b.statusFile = filepath.Join(taskHome, ".windkraft", "status-line.json")
		b.hostStatusFile = claude.StatusLineFile
		_ = root.Remove(filepath.Join(".windkraft", "status-line.json"))
	}

	writable := []string{prep.Worktree, filepath.Dir(prep.ResultFile)}
	readable := []string{prep.BriefFile}
	if f.InitiativeID == uuid.Nil && (f.PictureHelper || !f.PublicationHelper && (f.StepKey == "implement" || f.StepKey == "open_pr")) {
		dir, err := r.o.Workspace.PictureDir(f.TaskID)
		if err != nil {
			return nil, fmt.Errorf("prepare task pictures: %w", err)
		}
		if f.PictureHelper || f.StepKey == "implement" {
			writable = append(writable, dir)
		} else {
			readable = append(readable, dir)
		}
	}
	if prep.ReadonlyDir != "" {
		readable = append(readable, prep.ReadonlyDir)
		entries, err := os.ReadDir(prep.ReadonlyDir)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if objects, err := r.o.Workspace.MirrorObjects(e.Name()); err == nil {
				readable = append(readable, objects)
			}
		}
	}
	if prep.Mirror != "" {
		readable = append(readable, filepath.Join(prep.Mirror, "objects"))
	}
	if file := hg.values["gpg.ssh.allowedsignersfile"]; filepath.IsAbs(file) {
		readable = append(readable, file)
	}
	b.box.Write, b.box.Read = writable, readable
	b.addPrograms(ctx, base, adapter.Program())
	if r.o.BoxExtra != nil {
		r.o.BoxExtra(&b.box)
	}
	if err := b.mountPoints(); err != nil {
		return nil, fmt.Errorf("prepare the home of the task: %w", err)
	}
	ready = true
	return b, nil
}

// takeCaches makes the caches of a repository for a run and notes their use, while no trim
// removes them.
func (r *Runner) takeCaches(key string, env []string) (dir string, mounts []boundary.Mount, pnpmStore []string, err error) {
	dir, err = workspace.SafeJoin(r.o.Workspace.Root(), "caches", key)
	if err != nil {
		return "", nil, nil, err
	}
	r.cacheMu.Lock()
	defer r.cacheMu.Unlock()
	for name, target := range cacheTargets(env) {
		source, err := workspace.SafeJoin(dir, name)
		if err != nil {
			return "", nil, nil, err
		}
		if err := os.MkdirAll(source, 0o700); err != nil {
			return "", nil, nil, fmt.Errorf("create the caches of the project: %w", err)
		}
		mounts = append(mounts, boundary.Mount{Source: source, Target: target, Writable: true})
		if name == "pnpm" {
			pnpmStore = pnpmStoreEnv(target)
		}
	}
	if len(mounts) == 0 {
		return "", nil, nil, nil
	}
	if err := os.Chtimes(dir, time.Time{}, r.o.Now()); err != nil {
		return "", nil, nil, fmt.Errorf("note the use of the caches of the project: %w", err)
	}
	return dir, mounts, pnpmStore, nil
}

// homeBox prepares taskHome as the home of a box of adapter: the files of the
// agent are mounted or copied into it. shared are further mounts, which the
// files the agent only reads win over. The caller removes the logins of the box.
func (r *Runner) homeBox(adapter agent.Adapter, getenv func(string) string, realHome, taskHome string, shared []boundary.Mount, log *slog.Logger) (*runBox, error) {
	b := &runBox{sandbox: r.sandbox, realHome: realHome, taskHome: taskHome}

	var files agent.BoxFiles
	if a, ok := adapter.(agent.Boxed); ok {
		files = a.BoxFiles(realHome, getenv)
	}
	mounts := []boundary.Mount{{Source: taskHome, Target: realHome, Writable: true}}
	for _, dir := range files.State {
		if !boundary.Below(dir, realHome) {
			b.extState = append(b.extState, dir)
		}
	}
	for _, dir := range files.State {
		if boundary.Below(dir, realHome) {
			if err := ensureDirBelow(taskHome, b.inTask(dir)); err != nil {
				return nil, err
			}
			continue
		}
		source := filepath.Join(taskHome, stateName(dir))
		if err := ensureDirBelow(taskHome, source); err != nil {
			return nil, err
		}
		mounts = append(mounts, boundary.Mount{Source: source, Target: dir, Writable: true})
	}
	mounts = append(mounts, shared...)
	for _, path := range files.Read {
		if _, err := os.Stat(path); err == nil {
			mounts = append(mounts, boundary.Mount{Source: path, Target: path})
		}
	}
	for _, path := range r.o.BoundaryReadPaths {
		if _, err := os.Stat(path); err == nil {
			mounts = append(mounts, boundary.Mount{Source: path, Target: path})
		}
	}

	root, err := os.OpenRoot(taskHome)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	rel := func(path string) string {
		in := b.inTask(path)
		inside, err := filepath.Rel(taskHome, in)
		if err != nil || in == "" {
			return ""
		}
		return inside
	}
	// A crash of the runner leaves the copies of an earlier run, which may have
	// been of another program or account.
	removeCopies(taskHome, log)
	var copied []string
	for _, path := range slices.Concat(files.Login, files.Copy) {
		if name := rel(path); name != "" {
			copied = append(copied, name)
		}
	}
	if err := noteCopies(taskHome, copied); err != nil {
		return nil, fmt.Errorf("record the copies in the home of the task: %w", err)
	}
	for _, path := range files.Copy {
		name := rel(path)
		data, err := os.ReadFile(path) //nolint:gosec // a configuration file of the runner user
		if errors.Is(err, fs.ErrNotExist) || name == "" {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		if err := writeInside(root, name, data); err != nil {
			return nil, fmt.Errorf("copy %s into the home of the task: %w", path, err)
		}
	}

	var logins []loginFile
	for _, path := range files.Login {
		if name := rel(path); name != "" {
			logins = append(logins, loginFile{host: path, name: name, codex: adapter.Type() == "codex"})
		}
	}
	if b.logins, err = r.logins.add(taskHome, logins, log); err != nil {
		return nil, err
	}
	b.box.Mounts = mounts
	return b, nil
}

// inTask is where a path the box sees lies on the host when it lies in the
// home of the task, and empty when it does not.
func (b *runBox) inTask(path string) string {
	if boundary.Below(path, b.realHome) {
		rel, _ := filepath.Rel(b.realHome, path)
		return filepath.Join(b.taskHome, rel)
	}
	for _, dir := range b.extState {
		if boundary.Below(path, dir) {
			rel, _ := filepath.Rel(dir, path)
			return filepath.Join(b.taskHome, stateName(dir), rel)
		}
	}
	return ""
}

// mountPoints makes, before the box starts, every place below the home where
// something is mounted: an earlier run could have left a link there, which the
// mount would follow.
func (b *runBox) mountPoints() error {
	all := slices.Clone(b.box.Mounts)
	for _, path := range slices.Concat(b.box.Read, b.box.Write) {
		all = append(all, boundary.Mount{Source: path, Target: path})
	}
	for _, m := range all {
		if m.Target == b.realHome || !boundary.Below(m.Target, b.realHome) {
			continue
		}
		if _, err := os.Stat(m.Source); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err := mountPoint(b.taskHome, b.inTask(m.Target), m.Source); err != nil {
			return err
		}
	}
	return nil
}

// close ends what the box of a run holds outside: the logins are copied back and
// removed, and the status line is read.
func (r *Runner) closeBox(run *run, b *runBox) {
	if b == nil {
		return
	}
	b.removePlugins()
	// The caches count as used until the end of the run.
	if b.cacheDir != "" {
		if err := os.Chtimes(b.cacheDir, time.Time{}, r.o.Now()); err != nil {
			run.log.Warn("note the use of the caches of the project", "error", err)
		}
	}
	if b.logins != nil {
		r.logins.remove(b.logins)
	}
	if b.statusFile != "" {
		if err := keepStatusLine(b.taskHome, b.hostStatusFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
			run.log.Warn("keep the status line of the agent", "error", err)
		}
	}
}

// keepStatusLine copies the status line file a box wrote to the one the runner
// reads. It is data of the agent: a regular file of limited size.
func keepStatusLine(taskHome, target string) error {
	root, err := os.OpenRoot(taskHome)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	name := filepath.Join(".windkraft", "status-line.json")
	st, err := root.Lstat(name)
	if err != nil {
		return err
	}
	data, err := readLogin(root, name)
	if err != nil {
		return err
	}
	if err := agent.WriteStatusLine(target, data); err != nil {
		return err
	}
	// The time of the file is the time of the reading.
	return os.Chtimes(target, time.Time{}, st.ModTime())
}

// stateName is where the home of a task keeps a directory that lies outside the home.
func stateName(dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return filepath.Join(".windkraft", "state", hex.EncodeToString(sum[:8]))
}

// ensureDirBelow makes dir, and every directory between root and dir, a real
// directory: a link or a file in the way is removed.
func ensureDirBelow(root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == "." {
		return err
	}
	path := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		path = filepath.Join(path, part)
		st, err := os.Lstat(path)
		if err == nil && st.IsDir() {
			continue
		}
		if err == nil {
			if err := os.Remove(path); err != nil {
				return err
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// mountPoint makes the place in the home of a task where source is mounted.
func mountPoint(root, path, source string) error {
	st, err := os.Stat(source)
	if err != nil {
		return err
	}
	if st.IsDir() {
		return ensureDirBelow(root, path)
	}
	if err := ensureDirBelow(root, filepath.Dir(path)); err != nil {
		return err
	}
	if st, err := os.Lstat(path); err == nil {
		if st.Mode().IsRegular() {
			return nil
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	return os.WriteFile(path, nil, 0o600)
}

// addPrograms mounts what the box needs of the host to run the tools of a run,
// the runner and the agent program name.
func (b *runBox) addPrograms(ctx context.Context, env []string, name string) {
	programs := newHostPrograms(env)
	if m, at, ok := programs.runnerProgram(); ok {
		b.box.Mounts = append(b.box.Mounts, m)
		if at != m.Source {
			b.runnerFrom, b.runnerAt = m.Source, at
		}
	}
	for _, tool := range boxTools {
		if mounts, dir := programs.tool(ctx, tool); dir != "" {
			b.box.Mounts = append(b.box.Mounts, mounts...)
			if !slices.Contains(b.pathDirs, dir) {
				b.pathDirs = append(b.pathDirs, dir)
			}
		}
	}
	b.addAgent(ctx, env, name)
}

// addAgent mounts an agent program, and the box starts it under name as the
// host does.
func (b *runBox) addAgent(ctx context.Context, env []string, name string) {
	if name == "" || b.agents[name] != nil {
		return
	}
	mounts, argv := newHostPrograms(env).agent(ctx, name)
	if argv == nil {
		return
	}
	b.box.Mounts = append(slices.Clone(b.box.Mounts), mounts...)
	agents := maps.Clone(b.agents)
	if agents == nil {
		agents = map[string][]string{}
	}
	agents[name] = argv
	b.agents = agents
}

// withPath adds the directories of the tools of the host to the PATH of env.
// They come after the shims of the caches of the box, so a tool the repository
// pins wins, and before the system, as the shims of the host did.
func withPath(env, dirs []string) []string {
	path := filepath.SplitList(lookupEnv(env)("PATH"))
	var add []string
	for _, dir := range dirs {
		if !slices.Contains(path, dir) {
			add = append(add, dir)
		}
	}
	if len(add) == 0 {
		return env
	}
	programs, at := newHostPrograms(env), 0
	for i, dir := range path {
		if programs.isReserved(dir) {
			at = i + 1
		}
	}
	path = slices.Insert(path, at, add...)
	return append(without(env, []string{"PATH"}), "PATH="+strings.Join(path, string(os.PathListSeparator)))
}

// command builds a program of the run in its box.
func (b *runBox) command(ctx context.Context, dir string, env []string, path string, args ...string) (*boundary.Command, error) {
	box := b.box
	box.Dir = dir
	box.Env = append(withPath(without(env, outsideOnly), b.pathDirs), b.env...)
	if argv := b.agents[path]; argv != nil {
		path, args = argv[0], append(slices.Clone(argv[1:]), args...)
	}
	return b.sandbox.Command(ctx, box, path, args...)
}

// exec runs programs of the run in its box, for the checks that run before the
// agent. A call ends after limit.
func (b *runBox) exec(base []string, dir string, limit time.Duration) checks.Exec {
	return func(ctx context.Context, name string, args ...string) (checks.Output, error) {
		ctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		// These programs run what the repository says. They get the login for
		// GitHub of the box, as the agent does, and nothing else of the runner.
		var env []string
		for _, kv := range base {
			// The list of every agent, which holds no token of mise.
			if key, _, _ := strings.Cut(kv, "="); (envAllow{}).allows(key) {
				env = append(env, kv)
			}
		}
		env = append(without(env, []string{"TMPDIR", "TMP", "TEMP"}), "TMPDIR=/tmp", "GH_PROMPT_DISABLED=1", "NO_COLOR=1", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
		cmd, err := b.command(ctx, dir, env, name, args...)
		if err != nil {
			return checks.Output{}, err
		}
		return checks.Run(ctx, cmd.Cmd, name, limit, func() { cmd.Started() }, cmd.Close)
	}
}

// pullLFS fetches the files of Git LFS into the clone of the task. The runner
// checks a clone out without the filters of the host, so they are pointers until
// this runs, in the box of the run and with its login. A runner that works
// without a box passes nil.
func (b *runBox) pullLFS(ctx context.Context, base []string, worktree string) error {
	if b == nil {
		b = &runBox{sandbox: boundary.None{}}
		// Without a box git uses the configuration of the runner user.
		if config := lookupEnv(base)("GIT_CONFIG_GLOBAL"); config != "" {
			b.env = []string{"GIT_CONFIG_GLOBAL=" + config}
		}
	}
	run := b.exec(base, worktree, host.MiseTimeout)
	// Each of the first two commands finds nothing where there is nothing to fetch.
	for _, args := range [][]string{
		{"ls-files", "--", ":(attr:filter=lfs)"},
		{"config", "--get-regexp", `^filter\.lfs\.(smudge|process)$`},
		{"lfs", "pull"},
	} {
		out, err := run(ctx, "git", args...)
		if err != nil {
			return err
		}
		if args[0] != "lfs" && strings.TrimSpace(out.Stdout) == "" {
			return nil
		}
		// "git lfs install --skip-smudge": the host leaves the pointers.
		if args[0] == "config" && strings.Contains(out.Stdout, "--skip") {
			return nil
		}
		if out.ExitCode != 0 {
			return fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(clip(out.Stderr, 500)))
		}
	}
	return nil
}

// probeBox is the check of the box before a run: the box can be built, the
// agent program runs in it and git signs in it.
func (r *Runner) probeBox(ctx context.Context, adapter agent.Adapter) []string {
	if err := r.sandbox.Probe(ctx); err != nil {
		return []string{err.Error()}
	}
	if !r.sandbox.Boxed() {
		return nil
	}
	dir, err := os.MkdirTemp(r.o.Workspace.Root(), "ready-box-*")
	if err != nil {
		return []string{err.Error()}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	base := r.o.Workspace.BaseEnv()
	getenv := lookupEnv(base)
	hg, err := readHostGit(ctx, base)
	if err != nil {
		return []string{err.Error()}
	}
	if hg.signs() && (hg.values["gpg.format"] != "ssh" || hg.values["user.signingkey"] == "") {
		return []string{gpgInBox}
	}
	var problems []string
	if program := adapter.Program(); program != "" {
		box := &runBox{sandbox: r.sandbox, box: boundary.Box{Read: slices.Clone(r.o.BoundaryReadPaths), Write: []string{dir}}}
		box.addPrograms(ctx, base, program)
		if out, err := box.exec(base, dir, 30*time.Second)(ctx, program, "--version"); err != nil || out.ExitCode != 0 {
			problems = append(problems, fmt.Sprintf("the agent program %s does not run in the box: name the directory of its files with boundary_read_paths (%s)",
				program, strings.TrimSpace(clip(out.Stderr, 200))))
		}
	}
	if hg.values["gpg.format"] == "ssh" && hg.values["user.signingkey"] != "" {
		if _, err := signing.Load(ctx, hg.values["user.signingkey"], getenv("HOME"), getenv("SSH_AUTH_SOCK")); err != nil {
			problems = append(problems, "git cannot sign in the box: "+err.Error())
		}
	}
	return problems
}
