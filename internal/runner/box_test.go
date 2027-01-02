// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// realBox is the box of this host. A host that cannot build one skips the test,
// except in CI, where every one of these tests must run.
func realBox(t *testing.T) boundary.Boundary {
	t.Helper()
	box := boundary.New()
	err := box.Probe(t.Context())
	if err == nil {
		return box
	}
	if os.Getenv("CI") != "" && runtime.GOOS == "linux" {
		t.Fatalf("no box in CI: %v", err)
	}
	t.Skipf("no box on this host: %v", err)
	return nil
}

// noBox is a host on which no box can be built.
type noBox struct{ boundary.None }

func (noBox) Boxed() bool { return true }

func (noBox) Probe(context.Context) error {
	return &boundary.Unavailable{Cause: boundary.CauseMissing}
}

func TestARunnerWithoutABoxRefusesRuns(t *testing.T) {
	t.Parallel()
	g := newRig(t, func(o *runner.Options) { o.Boundary = noBox{} })
	g.start()
	start := newStart("mode=ok\n")
	g.srv.send(start)
	g.srv.waitFor("the refusal", func() bool { return len(g.srv.refused[start.RunID]) == 1 })
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if got := g.srv.refused[start.RunID][0].Reason; !strings.Contains(got, "bubblewrap (bwrap) is not installed") {
		t.Errorf("problems = %q", got)
	}
	if h := g.srv.conns[0].hello.Boundary; h == nil || h.State != "unavailable" || h.Reason == "" {
		t.Errorf("hello boundary = %+v", h)
	}
}

func TestARunnerMayWorkWithoutABoxWhenItsOperatorSaysSo(t *testing.T) {
	t.Parallel()
	g := newRig(t, func(o *runner.Options) { o.Boundary, o.AllowWithoutBoundary = noBox{}, true })
	_, fin := runOne(t, g, "mode=ok\n")
	if fin.Result == nil {
		t.Fatalf("finished = %+v", fin)
	}
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if h := g.srv.conns[0].hello.Boundary; h == nil || h.State != "off" || h.Reason == "" {
		t.Errorf("hello boundary = %+v", h)
	}
}

// signingKey makes an SSH key without a passphrase in dir and returns its path.
func signingKey(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "id_ed25519")
	if out, err := exec.CommandContext(t.Context(), "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil { //nolint:gosec // a key of the test
		t.Fatalf("ssh-keygen: %v %s", err, out)
	}
	return key
}

// boxedRig is a rig whose runner uses the real box, with a runner user of its
// own: a home with a git configuration that signs and the logins of the host.
func boxedRig(t *testing.T, opts ...rigOption) (*rig, string) {
	t.Helper()
	return boxedRigAtHome(t, false, opts...)
}

func boxedRigAtHome(t *testing.T, underHome bool, opts ...rigOption) (*rig, string) {
	t.Helper()
	box := realBox(t)
	home := t.TempDir()
	root := shortDir(t)
	if underHome {
		home = root
		root = filepath.Join(home, "ws")
	}
	put := func(name, data string) {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	key := signingKey(t, filepath.Join(home, ".ssh"))
	var hosted string
	g := newRigAt(t, root, append([]rigOption{func(o *runner.Options) {
		o.Boundary, o.Home = box, home
		// The remote of the rig is a directory of this host, not GitHub.
		o.BoxExtra = func(b *boundary.Box) { b.Write = append(b.Write, hosted) }
	}}, opts...)...)
	hosted = filepath.Dir(filepath.Dir(g.remote))
	// The home of the runner user of this rig, with the configuration of git of
	// the rig and signing with its key.
	config := g.gitConfig()
	for name, value := range map[string]string{"gpg.format": "ssh", "user.signingkey": key, "commit.gpgsign": "true"} {
		g.git(home, "config", "--file", config, name, value)
	}
	put(".config/gh/hosts.yml", "github.com:\n  oauth_token: gho_login_of_the_host\n")
	put(".windkraft/runner-token", "token-of-the-runner")
	put(".windkraft/claude.env", "CLAUDE_CODE_OAUTH_TOKEN=x\n")
	put(".codex/auth.json", `{"token":"other-provider"}`)
	environ := g.ws.Environ
	g.ws.Environ = func() []string { return append(environ(), "SSH_AUTH_SOCK=") }
	return g, home
}

func TestAnAgentInABoxReachesItsWorkAndNothingElse(t *testing.T) {
	t.Parallel()
	g, home := boxedRig(t)
	other, fin := runOne(t, g, "mode=ok\n")
	if fin.Result == nil {
		t.Fatalf("finished = %+v %v\n%s", fin, deref(fin.Error), g.srv.output(other.RunID))
	}
	secrets := []string{
		filepath.Join(home, ".config/gh/hosts.yml"),
		filepath.Join(home, ".windkraft/runner-token"),
		filepath.Join(home, ".windkraft/claude.env"),
		filepath.Join(home, ".codex/auth.json"),
		filepath.Join(home, ".ssh/id_ed25519"),
		// Files of another task of this runner.
		filepath.Join(mustRunDir(t, g, other), "brief.md"),
		filepath.Join(g.ws.Root(), "tasks", other.TaskID.String(), "worktree", "README.md"),
	}
	for _, path := range secrets {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("the test looks for a file that does not exist: %v", err)
		}
	}
	g.srv.ack(other.RunID)
	start := newStart("mode=probe\n" + strings.Join(secrets, "\n") + "\n")
	start.Branch, start.TaskNumber = "windkraft/8", 8
	g.srv.send(start)
	fin = g.srv.waitFinished(start.RunID, 1)
	if fin.Result == nil {
		t.Fatalf("finished = %+v %v\n%s", fin, deref(fin.Error), g.srv.output(start.RunID))
	}
	for _, path := range secrets {
		if strings.Contains(*fin.Result, "read "+path+`\n`) {
			t.Errorf("the agent read %s", path)
		}
	}
	if got := g.srv.confirmsOf(start.TaskID); len(got) != 1 || got[0].Commit != fin.VerifiedPush {
		t.Errorf("boxed push confirmations: %+v", got)
	}
	if !strings.Contains(*fin.Result, `signed commit ok`) || !strings.Contains(*fin.Result, `push ok`) {
		t.Errorf("comment = %s", *fin.Result)
	}
}

func TestWhatAnAgentLeavesInItsCloneRunsNowhereElse(t *testing.T) {
	t.Parallel()
	g, _ := boxedRig(t)
	// Writable for the test process, absent from the box: only git outside a
	// box can write it.
	marker := filepath.Join(t.TempDir(), "ran")
	first, fin := runOne(t, g, "mode=hostile\nmarker="+marker+"\n")
	if fin.Result == nil {
		t.Fatalf("finished = %+v %v", fin, deref(fin.Error))
	}
	g.srv.ack(first.RunID)
	second := newStart("mode=ok\n")
	second.TaskID = first.TaskID
	g.srv.send(second)
	if fin := g.srv.waitFinished(second.RunID, 1); fin.Result == nil {
		t.Fatalf("finished = %+v %v\n%s", fin, deref(fin.Error), g.srv.output(second.RunID))
	}
	if data, err := os.ReadFile(marker); err == nil { //nolint:gosec // a file of the test
		t.Errorf("a command the agent left ran outside its box:\n%s", data)
	}
	// The control: git outside a box, as the runner of an earlier release ran
	// it in the worktree, runs what the agent left.
	g.git(filepath.Join(g.ws.Root(), "tasks", first.TaskID.String(), "worktree"), "status")
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the hostile clone runs nothing outside a box either: the test proves nothing: %v", err)
	}
}

// accountAdapter is the fake agent with the further accounts of Claude Code.
type accountAdapter struct {
	fakeAdapter
	claude agent.Claude
}

func (a accountAdapter) ForLogin(dir string) agent.Adapter {
	a.claude.Dir = dir
	return a
}

func (a accountAdapter) LoginEnv(env []string) []string { return a.claude.LoginEnv(env) }

func (a accountAdapter) BoxFiles(home string, env func(string) string) agent.BoxFiles {
	return a.claude.BoxFiles(home, env)
}

func TestARunOnAFurtherAccountGetsOnlyItsLogin(t *testing.T) {
	t.Parallel()
	g, home := boxedRig(t, func(o *runner.Options) {
		o.Adapters = []agent.Adapter{accountAdapter{fakeAdapter: o.Adapters[0].(fakeAdapter)}}
	})
	put := func(name, data string) string {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	own := put(".windkraft-accounts/claude/work-2/.credentials.json", `{"token":"own"}`)
	others := []string{
		put(".windkraft-accounts/claude/other/.credentials.json", `{"token":"other"}`),
		put(".claude/.credentials.json", `{"token":"default"}`),
	}
	// What the accounts share is a link from the directory of the account.
	put(".claude/settings.json", `{}`)
	shared := filepath.Join(home, ".windkraft-accounts/claude/work-2/settings.json")

	start := newStart("mode=probe\n" + strings.Join(append([]string{own, shared}, others...), "\n") + "\n")
	start.Login = "work-2"
	g.start()
	g.srv.send(start)
	fin := g.srv.waitFinished(start.RunID, 1)
	if fin.Result == nil {
		t.Fatalf("finished = %+v %v\n%s", fin, deref(fin.Error), g.srv.output(start.RunID))
	}
	for _, path := range []string{own, shared} {
		if !strings.Contains(*fin.Result, "read "+path+`\n`) {
			t.Errorf("the agent cannot read %s: %s", path, *fin.Result)
		}
	}
	for _, path := range others {
		if strings.Contains(*fin.Result, "read "+path+`\n`) {
			t.Errorf("the agent read %s", path)
		}
	}
	left := filepath.Join(g.ws.Root(), "tasks", start.TaskID.String(), "home", ".windkraft-accounts/claude/work-2/.credentials.json")
	g.srv.waitFor("the end of the box", func() bool {
		_, err := os.Stat(left)
		return errors.Is(err, fs.ErrNotExist)
	})
}

// leftCodex is the fake agent as Codex: another program with its own login.
type leftCodex struct{ fakeAdapter }

func (leftCodex) Type() gen.AgentType { return gen.Codex }

func (leftCodex) BoxFiles(home string, env func(string) string) agent.BoxFiles {
	return agent.Codex{}.BoxFiles(home, env)
}

// A runner that crashes leaves the copies of the run in the home of the task.
// The next run of the task, on another login, must not find them.
func TestARunFindsNoLoginACrashLeftBehind(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		agentType gen.AgentType
		login     string
		left      []string // below the home
	}{
		"another account": {gen.Claude, "other", []string{
			".windkraft-accounts/claude/other/.credentials.json",
			".windkraft-accounts/claude/other/.claude.json",
		}},
		"another program": {gen.Codex, "", []string{".codex/auth.json"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g, home := boxedRig(t, func(o *runner.Options) {
				claude := o.Adapters[0].(fakeAdapter)
				o.Adapters = []agent.Adapter{accountAdapter{fakeAdapter: claude}, leftCodex{claude}}
			})
			for _, login := range []string{"other", "work-2"} {
				dir := filepath.Join(home, ".windkraft-accounts/claude", login)
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, ".credentials.json"), []byte(`{"token":"x"}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			first := newStart("mode=ok\n")
			first.AgentType, first.Login = c.agentType, c.login
			g.start()
			g.srv.send(first)
			if fin := g.srv.waitFinished(first.RunID, 1); fin.Result == nil {
				t.Fatalf("finished = %+v %v\n%s", fin, deref(fin.Error), g.srv.output(first.RunID))
			}
			g.srv.ack(first.RunID)
			// What a crash leaves: the copies the box of that run held.
			inTask := filepath.Join(g.ws.Root(), "tasks", first.TaskID.String(), "home")
			// The box of the first run may still be closing, which removes its logins.
			g.srv.waitFor("the end of the box", func() bool {
				_, err := os.Stat(filepath.Join(inTask, c.left[0]))
				return errors.Is(err, fs.ErrNotExist)
			})
			var paths []string
			for _, name := range c.left {
				if err := os.WriteFile(filepath.Join(inTask, name), []byte(`{"token":"left"}`), 0o600); err != nil {
					t.Fatal(err)
				}
				// The box shows the home of the task at the home of the user.
				paths = append(paths, filepath.Join(home, name))
			}

			next := newStart("mode=probe\n" + strings.Join(paths, "\n") + "\n")
			next.TaskID, next.Login = first.TaskID, "work-2"
			g.srv.send(next)
			fin := g.srv.waitFinished(next.RunID, 1)
			if fin.Result == nil {
				t.Fatalf("finished = %+v %v\n%s", fin, deref(fin.Error), g.srv.output(next.RunID))
			}
			for _, path := range paths {
				if strings.Contains(*fin.Result, "read "+path+`\n`) {
					t.Errorf("the agent read %s", path)
				}
			}
		})
	}
}

// second runs a further run of the task of first and returns its end.
func second(t *testing.T, g *rig, first wire.Start, brief string, opts ...startOption) (wire.Start, wire.Finished) {
	t.Helper()
	g.srv.ack(first.RunID)
	start := newStart(brief, opts...)
	start.TaskID = first.TaskID
	g.srv.send(start)
	return start, g.srv.waitFinished(start.RunID, 1)
}

func TestAResumedRunInABoxFindsItsSession(t *testing.T) {
	t.Parallel()
	g, _ := boxedRig(t)
	first, fin := runOne(t, g, "mode=session\n")
	if fin.Result == nil || !strings.Contains(*fin.Result, "session found=false") {
		t.Fatalf("finished = %+v %v\n%s", fin, deref(fin.Error), g.srv.output(first.RunID))
	}
	start, fin := second(t, g, first, "mode=session\n", func(s *wire.Start) { s.SessionID, s.Resume = first.SessionID, true })
	if fin.Result == nil || !strings.Contains(*fin.Result, "session found=true") {
		t.Fatalf("finished = %+v %v\n%s", fin, deref(fin.Error), g.srv.output(start.RunID))
	}
}

func TestAHookOfMiseRunsOnlyInTheBox(t *testing.T) {
	t.Parallel()
	g, _ := boxedRig(t, func(o *runner.Options) {
		ok := func(context.Context, string, ...string) (checks.Output, error) { return checks.Output{}, nil }
		o.RepositoryPreflight = func(ctx context.Context, in host.Checkout) host.RepositoryResult {
			return host.RepositoryPreflight(ctx, ok, ok, in)
		}
	})
	environ := g.ws.Environ
	g.ws.Environ = func() []string {
		return append(environ(), "MISE_TRUSTED_CONFIG_PATHS="+filepath.Join(g.ws.Root(), "tasks"), "MISE_YES=1")
	}
	marker := filepath.Join(t.TempDir(), "ran")
	first, fin := runOne(t, g, "mode=mise_hook\nmarker="+marker+"\n")
	if fin.Result == nil {
		t.Fatalf("finished = %+v %v", fin, deref(fin.Error))
	}
	start, fin := second(t, g, first, "mode=after_mise\n")
	if fin.Result == nil {
		t.Fatalf("finished = %+v %v\n%s", fin, deref(fin.Error), g.srv.output(start.RunID))
	}
	if !strings.Contains(*fin.Result, "hook=true agent=true") {
		t.Errorf("expected PLAYWRIGHT_SKIP_BROWSER_GC=1 in the hook and agent, got %s", *fin.Result)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the hook of mise wrote outside the box")
	}
}

func TestALinkInTheOutputDirectoryShowsTheRunnerNothing(t *testing.T) {
	t.Parallel()
	g, home := boxedRig(t)
	secret := filepath.Join(home, ".windkraft/runner-token")
	_, fin := runOne(t, g, "mode=link_out\ntarget="+secret+"\n")
	if fin.Result != nil || strings.Contains(deref(fin.Error), "token-of-the-runner") {
		t.Errorf("finished = %v %v", deref(fin.Result), deref(fin.Error))
	}
}

func TestAnAgentInABoxGetsTheFilesOfGitLFS(t *testing.T) {
	t.Parallel()
	getsTheFilesOfGitLFS(t, "git-lfs smudge %f", "real", func(t *testing.T, tools string) (*rig, string) {
		return boxedRig(t, func(o *runner.Options) { o.BoundaryReadPaths = []string{tools} })
	})
}

func TestAnAgentWithoutABoxGetsTheFilesOfGitLFS(t *testing.T) {
	t.Parallel()
	getsTheFilesOfGitLFS(t, "git-lfs smudge %f", "real", func(t *testing.T, _ string) (*rig, string) { return newRig(t), t.TempDir() })
}

// "git lfs install --skip-smudge" leaves the pointers on the host.
func TestAHostThatSkipsTheDownloadOfGitLFSKeepsThePointers(t *testing.T) {
	t.Parallel()
	getsTheFilesOfGitLFS(t, "git-lfs smudge --skip -- %f", "pointer", func(_ *testing.T, _ string) (*rig, string) { return newRig(t), t.TempDir() })
}

func getsTheFilesOfGitLFS(t *testing.T, smudge, want string, newLFSRig func(*testing.T, string) (*rig, string)) {
	t.Helper()
	tools := t.TempDir()
	// Git LFS as far as the runner uses it: "pull" replaces the pointers.
	script := "#!/bin/sh\ncase \"$1\" in pull) echo real > data.bin ;; *) cat ;; esac\n"
	if err := os.WriteFile(filepath.Join(tools, "git-lfs"), []byte(script), 0o700); err != nil { //nolint:gosec // a program of the test
		t.Fatal(err)
	}
	g, home := newLFSRig(t, tools)
	environ := g.ws.Environ
	g.ws.Environ = func() []string { return append(environ(), "PATH="+tools+":"+os.Getenv("PATH")) }
	seed := filepath.Join(t.TempDir(), "seed")
	g.git(home, "clone", "--quiet", g.remote, seed)
	for name, data := range map[string]string{".gitattributes": "*.bin filter=lfs\n", "data.bin": "pointer\n"} {
		if err := os.WriteFile(filepath.Join(seed, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	g.git(seed, "add", ".")
	g.git(seed, "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "chore: add a file of lfs")
	g.git(seed, "push", "--quiet", "origin", "main")
	g.git(home, "config", "--file", g.gitConfig(), "filter.lfs.smudge", smudge)
	start, fin := runOne(t, g, "mode=lfs\n")
	if fin.Result == nil || !strings.Contains(*fin.Result, want) {
		t.Errorf("finished = %v %v\n%s", deref(fin.Result), deref(fin.Error), g.srv.output(start.RunID))
	}
}

// recoversAnOldLayout leaves a finished run as an earlier release did, with a
// shared clone, its worktree and the result in the run directory, and starts the
// runner: the first start after an upgrade has no mirror.
func recoversAnOldLayout(t *testing.T, g *rig) {
	t.Helper()
	taskID, runID := uuid.New(), uuid.New()
	prep, err := g.ws.Prepare(t.Context(), workspace.PrepareInput{
		TaskID: taskID, RunID: runID, TaskNumber: 11, Branch: "windkraft/11", RepositoryURL: "https://github.com/example/shop", DefaultBranch: "main", Brief: "x",
	})
	if err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(g.ws.Root(), "repos", filepath.Base(prep.Mirror))
	g.git(g.ws.Root(), "init", "--quiet", "--bare", old)
	g.git(old, "remote", "add", "origin", "https://github.com/example/shop")
	g.git(old, "fetch", "--quiet", "origin")
	for _, dir := range []string{prep.Worktree, filepath.Join(g.ws.Root(), "mirrors"), filepath.Dir(prep.ResultFile)} {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	g.git(old, "worktree", "add", "--quiet", "--no-track", "-b", "windkraft/11", prep.Worktree, "origin/main")
	g.git(prep.Worktree, "commit", "--quiet", "--no-gpg-sign", "--allow-empty", "-m", "feat: before the upgrade")
	if err := os.WriteFile(filepath.Join(prep.RunDir, "result.json"), []byte(`{"outcome":"done","comment":"c"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	g.start()
	fin := g.srv.waitFinished(runID, 1)
	if fin.Result == nil || fin.Error != nil {
		t.Fatalf("finished = %v %v", deref(fin.Result), deref(fin.Error))
	}
	if got := g.git(g.remote, "log", "--format=%s", "-1", "windkraft/11"); strings.TrimSpace(got) != "feat: before the upgrade" {
		t.Errorf("branch not pushed: %q", got)
	}
}

func TestARunThatFinishedBeforeAnUpgradeIsPushed(t *testing.T) {
	t.Parallel()
	recoversAnOldLayout(t, newRig(t))
}

func TestARunThatFinishedBeforeAnUpgradeIsPushedThroughTheBox(t *testing.T) {
	t.Parallel()
	g, _ := boxedRig(t)
	recoversAnOldLayout(t, g)
}

// A runner host that was set up from the app has the shims of mise first on its
// PATH, one of them for gh. In a box they are the shims of the caches of the
// project, which mise rebuilds: nothing of the host may be mounted there. Not
// parallel: the shims are on the PATH of this process, as on that of the service.
func TestTheProgramsOfTheHostLeaveMiseInABoxAlone(t *testing.T) {
	for name, c := range map[string]struct {
		active bool
		data   string
	}{
		"a shim without an active version":      {data: ".local/share/mise"},
		"a tool of mise":                        {active: true, data: ".local/share/mise"},
		"mise with a data directory of its own": {active: true, data: "mise-data"},
	} {
		t.Run(name, func(t *testing.T) {
			mise := realMise(t)
			ok := func(context.Context, string, ...string) (checks.Output, error) { return checks.Output{}, nil }
			g, home := boxedRig(t, func(o *runner.Options) {
				o.RepositoryPreflight = func(ctx context.Context, in host.Checkout) host.RepositoryResult {
					return host.RepositoryPreflight(ctx, ok, ok, in)
				}
			})
			write := func(path, data string, mode os.FileMode) {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), mode); err != nil {
					t.Fatal(err)
				}
			}
			shims := filepath.Join(home, c.data, "shims")
			if err := os.MkdirAll(shims, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(mise, filepath.Join(shims, "gh")); err != nil {
				t.Fatal(err)
			}
			if c.active {
				write(filepath.Join(home, c.data, "installs/gh/1.0.0/bin/gh"), "#!/bin/sh\necho gh of the host\n", 0o700)
				write(filepath.Join(home, ".config/mise/config.toml"), "[tools]\ngh = \"1.0.0\"\n", 0o600)
			}
			// A tool the repository pins, from a plugin that needs no network.
			plugin := filepath.Join(g.ws.Root(), "caches/example__shop/mise/plugins/dummy/bin")
			write(filepath.Join(plugin, "list-all"), "#!/bin/sh\necho 1.0.0\n", 0o700)
			write(filepath.Join(plugin, "install"), "#!/bin/sh\nmkdir -p \"$ASDF_INSTALL_PATH/bin\"\nprintf '#!/bin/sh\\n' > \"$ASDF_INSTALL_PATH/bin/dummy\"\nchmod +x \"$ASDF_INSTALL_PATH/bin/dummy\"\n", 0o700)
			seed := filepath.Join(t.TempDir(), "seed")
			g.git(home, "clone", "--quiet", g.remote, seed)
			write(filepath.Join(seed, "mise.toml"), "[tools]\ndummy = \"1.0.0\"\n", 0o600)
			g.git(seed, "add", ".")
			g.git(seed, "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "chore: pin a tool")
			g.git(seed, "push", "--quiet", "origin", "main")
			t.Setenv("PATH", shims+string(os.PathListSeparator)+os.Getenv("PATH"))
			environ := g.ws.Environ
			g.ws.Environ = func() []string {
				return append(environ(), "PATH="+os.Getenv("PATH"), "MISE_OFFLINE=1", "MISE_YES=1",
					"MISE_DATA_DIR="+filepath.Join(home, c.data), "MISE_CACHE_DIR="+filepath.Join(home, ".cache/mise"),
					"MISE_TRUSTED_CONFIG_PATHS="+filepath.Join(g.ws.Root(), "tasks"))
			}

			t.Cleanup(func() {
				if t.Failed() {
					t.Logf("refused: %+v", g.srv.refused)
				}
			})
			first, fin := runOne(t, g, "mode=ok\n")
			if fin.Result == nil || fin.Error != nil {
				t.Fatalf("finished = %v %v\n%s", deref(fin.Result), deref(fin.Error), g.srv.output(first.RunID))
			}
			start, fin := second(t, g, first, "mode=ok\n")
			if fin.Result == nil || fin.Error != nil {
				t.Fatalf("second run = %v %v\n%s", deref(fin.Result), deref(fin.Error), g.srv.output(start.RunID))
			}
			if _, err := os.Stat(filepath.Join(g.ws.Root(), "caches/example__shop/mise/installs/dummy/1.0.0/bin/dummy")); err != nil {
				t.Errorf("mise installed nothing, so the test proves nothing: %v", err)
			}
			if left, _ := os.ReadDir(filepath.Join(g.ws.Root(), "caches/example__shop/mise/installs/gh")); len(left) > 0 {
				t.Errorf("a tool of the host left %v in the caches of the project", left)
			}
		})
	}
}

// miseBox is a rig whose repositories pin versions of the tool dummy, which the
// real mise installs in the box with a plugin that needs no network.
type miseBox struct {
	*rig
	home string
	// state is the state folder of mise below the home.
	state string
}

// dummyInstall is the plugin. The log beside it names each install. The file
// "interrupt" makes it stop mise in the middle of one, as the end of a run does,
// and "nothing" makes it leave an empty folder. The tool holds what the install
// saw of the state of mise.
const dummyInstall = `#!/bin/sh
plugin=$(dirname "$0")/..
echo "$ASDF_INSTALL_VERSION" >> "$plugin/log"
mkdir -p "$ASDF_INSTALL_PATH"
[ -e "$plugin/nothing" ] && exit 0
if [ -e "$plugin/interrupt" ]; then
	mkdir "$ASDF_INSTALL_PATH/partial"
	kill -9 "$PPID"
	exit 1
fi
mkdir "$ASDF_INSTALL_PATH/bin"
printf '#!/bin/sh\n' > "$ASDF_INSTALL_PATH/bin/dummy"
chmod +x "$ASDF_INSTALL_PATH/bin/dummy"
cd "${MISE_STATE_DIR:-$HOME/.local/state/mise}" && find . > "$ASDF_INSTALL_PATH/state"
`

// newMiseBox takes the folders of mise below the home, empty for the ones mise
// has without a setting.
func newMiseBox(t *testing.T, state, data string) *miseBox {
	t.Helper()
	path := filepath.Dir(realMise(t)) + string(os.PathListSeparator) + os.Getenv("PATH")
	ok := func(context.Context, string, ...string) (checks.Output, error) { return checks.Output{}, nil }
	g, home := boxedRig(t, func(o *runner.Options) {
		o.RepositoryPreflight = func(ctx context.Context, in host.Checkout) host.RepositoryResult {
			return host.RepositoryPreflight(ctx, ok, ok, in)
		}
	})
	m := &miseBox{rig: g, home: home, state: ".local/state/mise"}
	environ := g.ws.Environ
	g.ws.Environ = func() []string {
		// The settings of mise on this host stay out of the test.
		env := slices.DeleteFunc(environ(), func(kv string) bool {
			return strings.HasPrefix(kv, "MISE_") || strings.HasPrefix(kv, "XDG_")
		})
		env = append(env, "PATH="+path, "MISE_OFFLINE=1", "MISE_YES=1", "MISE_TRUSTED_CONFIG_PATHS="+filepath.Join(g.ws.Root(), "tasks"))
		if data != "" {
			env = append(env, "MISE_DATA_DIR="+filepath.Join(home, data))
		}
		if state != "" {
			env = append(env, "MISE_STATE_DIR="+filepath.Join(home, state))
		}
		return env
	}
	if state != "" {
		m.state = state
	}
	return m
}

func (m *miseBox) write(path, data string, mode os.FileMode) {
	m.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		m.t.Fatal(err)
	}
}

// cache is a path in the caches of a repository.
func (m *miseBox) cache(repo string, elems ...string) string {
	return filepath.Join(append([]string{m.ws.Root(), "caches", "example__" + repo}, elems...)...)
}

func (m *miseBox) plugin(repo, file string) string {
	return m.cache(repo, "mise/plugins/dummy", file)
}

func (m *miseBox) tool(repo, version string, elems ...string) string {
	return m.cache(repo, append([]string{"mise/installs/dummy", version}, elems...)...)
}

// pin adds versions of dummy to a repository and its plugin to the caches.
func (m *miseBox) pin(repo, remote string, versions ...string) {
	m.t.Helper()
	m.write(m.plugin(repo, "bin/list-all"), "#!/bin/sh\necho 1.0.0 2.0.0\n", 0o700)
	m.write(m.plugin(repo, "bin/install"), dummyInstall, 0o700)
	seed := filepath.Join(m.t.TempDir(), "seed")
	m.git(m.home, "clone", "--quiet", remote, seed)
	m.write(filepath.Join(seed, "mise.toml"), "[tools]\ndummy = [\""+strings.Join(versions, "\", \"")+"\"]\n", 0o600)
	m.git(seed, "add", ".")
	m.git(seed, "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "chore: pin a tool")
	m.git(seed, "push", "--quiet", "origin", "main")
}

// run sends a run of a new task of a repository.
func (m *miseBox) run(n int, repo string) wire.Start {
	start := newStart("mode=ok\n", onBranch(n))
	start.RepositoryURL = "https://github.com/example/" + repo
	m.srv.send(start)
	return start
}

func (m *miseBox) works(start wire.Start) {
	m.t.Helper()
	m.srv.waitFor("the end of the run", func() bool {
		return len(m.srv.finished[start.RunID])+len(m.srv.refused[start.RunID]) > 0
	})
	m.srv.mu.Lock()
	refused := m.srv.refused[start.RunID]
	m.srv.mu.Unlock()
	if len(refused) > 0 {
		m.t.Fatalf("refused: %s", refused[0].Reason)
	}
	if fin := m.srv.waitFinished(start.RunID, 1); fin.Result == nil || fin.Error != nil {
		m.t.Fatalf("finished = %v %v\n%s", deref(fin.Result), deref(fin.Error), m.srv.output(start.RunID))
	}
}

func (m *miseBox) read(path string) string {
	m.t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // a path of the test
	if err != nil {
		m.t.Fatal(err)
	}
	return string(data)
}

// The first task is stopped in the middle of an install. Its folder holds
// something, so only the note of mise tells the second task to install again.
func TestAnInterruptedMiseInstallIsFinishedByTheNextTask(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ state, data string }{
		"the folders mise has without a setting": {},
		"a state folder of its own":              {state: "mise-state"},
		"a data folder of its own":               {data: "mise-data"},
		"both folders of their own":              {state: "mise-state", data: "mise-data"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newMiseBox(t, c.state, c.data)
			m.pin("shop", m.remote, "1.0.0")
			m.pin("site", testutil.AddGitRemoteEnv(t, m.env, "example", "site"), "2.0.0")
			interrupt := m.plugin("shop", "interrupt")
			m.write(interrupt, "", 0o600)
			m.start()

			first := m.run(1, "shop")
			if got := m.refusal(first).Reason; !strings.Contains(got, "mise install failed") {
				t.Fatalf("reason = %q, want a failed mise install", got)
			}
			if _, err := os.Stat(m.tool("shop", "1.0.0", "partial")); err != nil {
				t.Fatalf("the install was not interrupted, so the test proves nothing: %v", err)
			}
			private := filepath.Join(m.ws.Root(), "tasks", first.TaskID.String(), "home", m.state)
			if _, err := os.Stat(filepath.Join(private, "tracked-configs")); err != nil {
				t.Fatalf("mise keeps its state elsewhere: %v", err)
			}
			m.write(filepath.Join(private, "private"), "", 0o600)

			m.works(m.run(2, "site"))
			if seen := m.read(m.tool("site", "2.0.0", "state")); strings.Contains(seen, "1.0.0") || !strings.Contains(seen, "incomplete-installs/dummy/2.0.0") {
				t.Errorf("another repository sees the notes of this one:\n%s", seen)
			}

			if err := os.Remove(interrupt); err != nil {
				t.Fatal(err)
			}
			m.works(m.run(3, "shop"))
			if _, err := os.Stat(m.tool("shop", "1.0.0", "bin/dummy")); err != nil {
				t.Errorf("the interrupted install was not finished: %v", err)
			}
			if seen := m.read(m.tool("shop", "1.0.0", "state")); strings.Contains(seen, "private") {
				t.Errorf("another task sees the state of the first:\n%s", seen)
			}
		})
	}
}

// mise takes an empty folder without a note for an installed tool.
func TestAnEmptyToolFolderInABoxIsRepairedOrRefusesTheRun(t *testing.T) {
	t.Parallel()
	m := newMiseBox(t, "", "")
	m.pin("shop", m.remote, "1.0.0", "2.0.0")
	if err := os.MkdirAll(m.tool("shop", "1.0.0"), 0o700); err != nil {
		t.Fatal(err)
	}
	m.write(m.tool("shop", "2.0.0", "bin/dummy"), "#!/bin/sh\n", 0o700)
	nothing, log := m.plugin("shop", "nothing"), m.plugin("shop", "log")
	m.write(nothing, "", 0o600)
	m.start()

	reason := m.refusal(m.run(1, "shop")).Reason
	if want := "the folder of dummy@1.0.0 was empty and mise install --force failed"; !strings.Contains(reason, want) {
		t.Errorf("reason = %q, want %q", reason, want)
	}
	if err := os.Remove(nothing); err != nil {
		t.Fatal(err)
	}
	m.works(m.run(2, "shop"))
	if _, err := os.Stat(m.tool("shop", "1.0.0", "bin/dummy")); err != nil {
		t.Errorf("the empty folder was not repaired: %v", err)
	}
	m.works(m.run(3, "shop"))
	// One install for each of the first two runs, none of the healthy version.
	if got := m.read(log); got != "1.0.0\n1.0.0\n" {
		t.Errorf("installs = %q, want two of 1.0.0", got)
	}
}

func realMise(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("mise")
	if err == nil {
		path, err = filepath.EvalSymlinks(path)
	}
	if err != nil || filepath.Base(path) != "mise" {
		if os.Getenv("CI") != "" {
			t.Fatalf("mise is missing: %v", err)
		}
		t.Skip("mise is not installed")
	}
	return path
}

// leftAntigravity is the fake agent with the files of Antigravity.
type leftAntigravity struct{ fakeAdapter }

func (leftAntigravity) Type() gen.AgentType { return gen.Antigravity }

func (leftAntigravity) BoxFiles(home string, env func(string) string) agent.BoxFiles {
	return agent.Antigravity{}.BoxFiles(home, env)
}

func TestAntigravityLoginInABox(t *testing.T) {
	t.Parallel()
	const dir = ".gemini/antigravity-cli/"
	for name, c := range map[string]struct{ login, flag string }{
		"new": {dir + "antigravity-oauth-token-unified", dir + "antigravity-oauth-token-unified-session"},
		"old": {dir + "antigravity-oauth-token", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g, home := boxedRig(t, func(o *runner.Options) {
				o.Adapters = []agent.Adapter{leftAntigravity{o.Adapters[0].(fakeAdapter)}}
			})
			login := filepath.Join(home, c.login)
			if err := os.MkdirAll(filepath.Dir(login), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(login, []byte(`{"token":"first"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			paths := []string{login}
			if c.flag != "" {
				flag := filepath.Join(home, c.flag)
				if err := os.WriteFile(flag, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				paths = append(paths, flag)
			}
			start := newStart("mode=probe\n" + strings.Join(paths, "\n") + "\nrenew=" + login + "\n")
			start.AgentType = gen.Antigravity
			g.start()
			g.srv.send(start)
			fin := g.srv.waitFinished(start.RunID, 1)
			if fin.Result == nil {
				t.Fatalf("finished = %+v %v\n%s", fin, deref(fin.Error), g.srv.output(start.RunID))
			}
			for _, path := range paths {
				if !strings.Contains(*fin.Result, "read "+path+`\n`) {
					t.Errorf("the agent cannot read %s: %s", path, *fin.Result)
				}
			}
			left := filepath.Join(g.ws.Root(), "tasks", start.TaskID.String(), "home", c.login)
			g.srv.waitFor("the end of the box", func() bool {
				_, err := os.Stat(left)
				return errors.Is(err, fs.ErrNotExist)
			})
			if data, err := os.ReadFile(login); err != nil || string(data) != `{"token":"renewed"}` { //nolint:gosec // a file of the test
				t.Errorf("the login of the host = %q, %v, want the renewed one", data, err)
			}
		})
	}
}

func TestABoxShowsTheTemporaryFolderOfItsRunAsTmp(t *testing.T) {
	t.Parallel()
	g, _ := boxedRig(t)
	writable(t, g.ws.Root())
	// A test of Go puts its whole name into the path of its folder: 85 bytes fit below /tmp, and not
	// below the folder on the host.
	name := strings.Repeat("s", 85)
	start, fin := runOne(t, g, "mode=probe\ntmp=write\ntmpsocket="+name+"\n")
	out := g.srv.output(start.RunID)
	if fin.Result == nil {
		t.Fatalf("finished = %+v %v\n%s", fin, deref(fin.Error), out)
	}
	for _, want := range []string{"tmpdir=/tmp", "claude-tmpdir=/tmp", "tmpsocket=/tmp/" + name} {
		if !strings.Contains(out, want+"\r\n") {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
	// The signing socket lies in the same folder.
	if !strings.Contains(*fin.Result, "signed commit ok") {
		t.Errorf("comment = %s", *fin.Result)
	}
	if _, err := os.Lstat(tempDirOf(g, start.RunID)); !os.IsNotExist(err) {
		t.Errorf("the folder on the host is still there: %v", err)
	}
}

// Two tasks of one repository install the same package. The clone and the cache of
// pnpm are two mounts of the box, and pnpm would put its store into the clone.
func TestTheTasksOfARepositoryShareTheStoreOfPnpm(t *testing.T) {
	t.Parallel()
	pnpm := realPnpm(t)
	g, home := boxedRig(t, func(o *runner.Options) { o.BoundaryReadPaths = []string{filepath.Dir(pnpm)} })
	registry, downloads := npmRegistry(t)

	seed := filepath.Join(t.TempDir(), "seed")
	g.git(home, "clone", "--quiet", g.remote, seed)
	if err := os.Mkdir(filepath.Join(seed, "web"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"package.json": `{"name":"web","private":true,"dependencies":{"dep":"1.0.0"}}`,
		".npmrc":       "registry=" + registry + "/\n",
	} {
		if err := os.WriteFile(filepath.Join(seed, "web", name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	g.git(seed, "add", ".")
	g.git(seed, "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "chore: add a web app")
	g.git(seed, "push", "--quiet", "origin", "main")

	install := func(start wire.Start, fin wire.Finished) {
		t.Helper()
		if fin.Result == nil {
			t.Fatalf("finished = %+v %v\n%s", fin, deref(fin.Error), g.srv.output(start.RunID))
		}
		worktree := filepath.Join(g.ws.Root(), "tasks", start.TaskID.String(), "worktree")
		if _, err := os.Stat(filepath.Join(worktree, "web/node_modules/dep/package.json")); err != nil {
			t.Errorf("pnpm installed nothing, so the test proves nothing: %v", err)
		}
		if _, err := os.Stat(filepath.Join(worktree, ".pnpm-store")); err == nil {
			t.Error("pnpm made its store in the clone of the task")
		}
		if n := downloads.Load(); n != 1 {
			t.Errorf("the package was downloaded %d times, want once for all tasks", n)
		}
	}
	brief := "mode=pnpm\npnpm=" + pnpm + "\n"
	first, fin := runOne(t, g, brief)
	install(first, fin)
	g.srv.ack(first.RunID)
	other := newStart(brief)
	other.Branch, other.TaskNumber = "windkraft/8", 8
	g.srv.send(other)
	install(other, g.srv.waitFinished(other.RunID, 1))
	if _, err := os.Stat(filepath.Join(g.ws.Root(), "caches/example__shop/pnpm/store")); err != nil {
		t.Errorf("the store is not in the cache of the repository: %v", err)
	}
}

// npmRegistry serves the package dep and counts the downloads of its archive.
func npmRegistry(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	var archive bytes.Buffer
	zipped := gzip.NewWriter(&archive)
	files := tar.NewWriter(zipped)
	manifest := `{"name":"dep","version":"1.0.0"}`
	if err := files.WriteHeader(&tar.Header{Name: "package/package.json", Mode: 0o644, Size: int64(len(manifest))}); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Write([]byte(manifest)); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(files.Close(), zipped.Close()); err != nil {
		t.Fatal(err)
	}
	sum := sha512.Sum512(archive.Bytes())
	var downloads atomic.Int32
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	info := fmt.Sprintf(`{"name":"dep","dist-tags":{"latest":"1.0.0"},"time":{"1.0.0":"2020-01-01T00:00:00.000Z"},`+
		`"versions":{"1.0.0":{"name":"dep","version":"1.0.0","dist":{"tarball":"%s/dep.tgz","integrity":"sha512-%s"}}}}`,
		srv.URL, base64.StdEncoding.EncodeToString(sum[:]))
	mux.HandleFunc("/dep", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(info))
	})
	mux.HandleFunc("/dep.tgz", func(w http.ResponseWriter, _ *http.Request) {
		downloads.Add(1)
		_, _ = w.Write(archive.Bytes())
	})
	return srv.URL, &downloads
}

// realPnpm is the pnpm mise.toml pins, not its shim, which needs mise. A host
// without it skips the test, except in CI on Linux, where the test has a box. The
// job for macOS installs no pnpm.
func realPnpm(t *testing.T) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "mise", "which", "pnpm").Output()
	path := strings.TrimSpace(string(out))
	if err != nil || path == "" {
		if os.Getenv("CI") != "" && runtime.GOOS == "linux" {
			t.Fatalf("pnpm is missing: %v", err)
		}
		t.Skip("mise has no pnpm")
	}
	return path
}

// A trim removes the caches of a repository that was not used for long: a run notes its use at its
// start and at its end.
func TestARunInABoxNotesTheUseOfItsCaches(t *testing.T) {
	t.Parallel()
	g, _ := boxedRig(t)
	dir := filepath.Join(g.ws.Root(), "caches", "example__shop")
	old := time.Now().Add(-48 * time.Hour)
	age := func() {
		t.Helper()
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}
	used := func() bool {
		st, err := os.Stat(dir)
		return err == nil && st.ModTime().After(old.Add(time.Hour))
	}
	if err := os.MkdirAll(filepath.Join(dir, "cache"), 0o700); err != nil {
		t.Fatal(err)
	}
	age()
	start := newStart("mode=hang\n")
	g.start()
	g.srv.send(start)
	g.srv.waitFor("output of the agent", func() bool { return len(g.srv.received[start.RunID]) > 0 })
	if !used() {
		t.Error("the start of the run did not note the use")
	}
	age()
	g.srv.send(wire.Stop{Type: wire.TypeStop, RunID: start.RunID})
	g.srv.waitFinished(start.RunID, 1)
	for deadline := time.Now().Add(20 * time.Second); !used(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the end of the run did not note the use")
		}
	}
}

func TestBoxedPublicationHelperCannotWrite(t *testing.T) {
	t.Parallel()
	g, _ := boxedRig(t, func(o *runner.Options) {
		o.GitHubToken = func(context.Context) (string, error) { return "test-login", nil }
	})
	g.start()
	for _, helper := range []bool{true, false} {
		f := newStart("mode=publication_probe\n")
		if !helper {
			f.Branch = "windkraft/8"
			f.TaskNumber = 8
		}
		f.PublicationHelper, f.Push, f.StepKey = helper, !helper, "open_pr"
		g.srv.send(f)
		fin := g.srv.waitFinished(f.RunID, 1)
		if fin.Result == nil || helper && (!strings.Contains(*fin.Result, "no login refused") || strings.Contains(g.git(g.remote, "branch", "--list"), "another")) || !helper && strings.Contains(*fin.Result, "no login") {
			t.Fatalf("helper %v: %s %s", helper, deref(fin.Error), deref(fin.Result))
		}
		g.srv.ack(f.RunID)
	}
}

func TestUnboxedPublicationHelperCannotWrite(t *testing.T) {
	g := newRig(t)
	home := g.options.Home
	login := filepath.Join(home, ".config", "gh")
	if err := os.MkdirAll(login, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(login, "hosts.yml"), []byte("github.com: {}"), 0o600); err != nil {
		t.Fatal(err)
	}
	const gh = `#!/bin/sh
[ "$*" = "pr edit" ] && [ -f "$HOME/.config/gh/hosts.yml" ] && touch "$HOME/edited"
`
	if err := os.WriteFile(filepath.Join(home, "gh"), []byte(gh), 0o700); err != nil { //nolint:gosec // executable GitHub CLI stand-in
		t.Fatal(err)
	}
	t.Setenv("PATH", home+string(os.PathListSeparator)+os.Getenv("PATH"))
	g.start()
	for _, helper := range []bool{true, false} {
		f := newStart("mode=edit_pr\n")
		f.PublicationHelper, f.Push, f.StepKey = helper, !helper, "open_pr"
		g.srv.send(f)
		fin := g.srv.waitFinished(f.RunID, 1)
		_, err := os.Stat(filepath.Join(home, "edited"))
		if helper {
			if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(deref(fin.Error), "requires a sandbox") {
				t.Fatalf("helper edit = %v, error = %s", err, deref(fin.Error))
			}
		} else if err != nil || fin.Result == nil {
			t.Fatalf("legacy edit = %v, error = %s", err, deref(fin.Error))
		}
		g.srv.ack(f.RunID)
	}
}

func pictureStart(s *wire.Start) {
	s.Push, s.PublicationHelper, s.PictureHelper, s.StepKey = false, true, true, "open_pr"
}

func TestBoxedTaskPictures(t *testing.T) {
	t.Parallel()
	for _, underHome := range []bool{false, true} {
		t.Run(fmt.Sprintf("underHome=%t", underHome), func(t *testing.T) {
			g, _ := boxedRigAtHome(t, underHome)
			first, fin := runOne(t, g, "mode=capture_picture\n")
			if !strings.Contains(deref(fin.Result), "read=true write=true") {
				t.Fatalf("capture %s %s", deref(fin.Error), deref(fin.Result))
			}
			task, err := g.ws.TaskDir(first.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			pictures := filepath.Join(task, "pictures")
			if info, err := os.Lstat(pictures); err != nil || info.Mode().Perm() != 0o755 {
				t.Fatalf("the capture left %v, %v, want a folder with mode 755", info, err)
			}
			start := first
			for _, tc := range []struct {
				helper, picture bool
				want            string
			}{
				{true, false, "read=false write=false"},
				{false, false, "read=true write=false"},
				{true, true, "read=true write=true"},
			} {
				start, fin = second(t, g, start, "mode=inspect_picture\n", func(s *wire.Start) {
					pictureStart(s)
					s.PublicationHelper, s.PictureHelper = tc.helper, tc.picture
				})
				if !strings.Contains(deref(fin.Result), tc.want) {
					t.Fatalf("inspection %s %s want %s", deref(fin.Error), deref(fin.Result), tc.want)
				}
			}
			checkCapture(t, g, first, fin, "view.png", "demo")
			g.srv.ack(start.RunID)
			if err := g.ws.Cleanup(t.Context(), first.TaskID, first.Branch); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(pictures); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("pictures survived cleanup")
			}
		})
	}
}

func checkCapture(t *testing.T, g *rig, first wire.Start, fin wire.Finished, name, content string) {
	t.Helper()
	_, report, ok := strings.Cut(deref(fin.Result), `"comment":"`)
	if !ok {
		t.Fatalf("inspection %s %s", deref(fin.Error), deref(fin.Result))
	}
	digest, _, _ := strings.Cut(report, " ")
	runner.CheckPictureUpload(t, g.ws, first.TaskID, wire.PublicationPicture{Name: name, SHA256: digest, Caption: "Demo"}, "\x89PNG\r\n\x1a\n"+content)
}

func TestPicturesOnSecondRunner(t *testing.T) {
	t.Parallel()
	for _, inspect := range []bool{false, true} {
		t.Run(fmt.Sprintf("alreadyInspected=%t", inspect), func(t *testing.T) {
			old, _ := boxedRig(t)
			first, fin := runOne(t, old, "mode=capture_picture\n")
			if !strings.Contains(deref(fin.Result), "read=true") {
				t.Fatal("missing original")
			}
			last := first
			if inspect {
				inspected, fin2 := second(t, old, first, "mode=recover_after\n", pictureStart)
				if fin.Result == nil || deref(fin.Result) != deref(fin2.Result) {
					t.Fatalf("original inspection %s %s", deref(fin.Result), deref(fin2.Result))
				}
				last = inspected
			}
			old.srv.ack(last.RunID)
			if err := old.ws.Cleanup(t.Context(), first.TaskID, first.Branch); err != nil {
				t.Fatal(err)
			}
			next, _ := boxedRig(t)
			start, f := runOne(t, next, "mode=recover_before\n", pictureStart, func(s *wire.Start) { s.TaskID = first.TaskID })
			checkCapture(t, next, start, f, "before.png", "before")
			_, f = second(t, next, start, "mode=recover_after\n", pictureStart)
			checkCapture(t, next, start, f, "view.png", "after")
		})
	}
}
