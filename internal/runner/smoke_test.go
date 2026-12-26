// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

// No agent starts on Windows.

package runner_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// smokeRig returns the options of a smoke run with the fake agent, which takes its one start from
// a queue in the returned directory.
func smokeRig(t *testing.T, mode, output string) (runner.Options, fakeAdapter, string) {
	t.Helper()
	dir := t.TempDir()
	queue := mustJSON([]map[string]string{{"mode": mode, "output": output}})
	if err := os.WriteFile(filepath.Join(dir, "queue.json"), []byte(queue), 0o600); err != nil {
		t.Fatal(err)
	}
	// The git configuration of the host never enters a test: it can sign with a key only the host has.
	own := t.TempDir()
	config := filepath.Join(own, "gitconfig")
	content := "[user]\n\tname = Test Runner\n\temail = runner@example.com\n\tsigningkey = " + signingKey(t, own) +
		"\n[gpg]\n\tformat = ssh\n[commit]\n\tgpgsign = true\n"
	if err := os.WriteFile(config, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.New(shortDir(t))
	if err != nil {
		t.Fatal(err)
	}
	ws.Environ = func() []string {
		return append(os.Environ(), "FAKE_AGENT_DIR="+dir, "FAKE_AGENT_ROOT="+ws.Root(), "GIT_CONFIG_GLOBAL="+config, "GIT_CONFIG_NOSYSTEM=1")
	}
	options := runner.Options{
		DiskSpace: plentyOfSpace,
		Workspace: ws, AgentEnv: []string{"FAKE_AGENT_DIR", "FAKE_AGENT_ROOT"}, TermGrace: time.Second, Boundary: boundary.None{},
		GitHubToken: func(context.Context) (string, error) { return ghLogin, nil },
	}
	adapter := fakeAdapter{bin: testutil.BuildTool(t, "fakeagent")}
	options.Adapters = append(options.Adapters, adapter)
	return options, adapter, dir
}

// agentPID waits for the PID of the fake agent in the mode "hang".
func agentPID(t *testing.T, dir string) int {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(filepath.Join(dir, "agent.pid")); err == nil { //nolint:gosec // a file of this test
			pid, err := strconv.Atoi(string(data))
			if err != nil {
				t.Fatal(err)
			}
			return pid
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("the agent did not start")
	return 0
}

func gone(pid int) bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }

func TestSmokePasses(t *testing.T) {
	t.Parallel()
	options, adapter, _ := smokeRig(t, "smoke", "")
	if res := runner.Smoke(t.Context(), options, adapter, time.Minute); res != (runner.SmokeResult{}) {
		t.Fatalf("problem %q\n%s", res.Problem, res.Screen)
	}
}

func TestSmokeStartsTheAgentInABox(t *testing.T) {
	t.Parallel()
	box := realBox(t)
	options, adapter, dir := smokeRig(t, "smoke", "")
	environ, home, elsewhere := options.Workspace.Environ, t.TempDir(), t.TempDir()
	options.Workspace.Environ = func() []string { return append(environ(), "HOME="+home, "SSH_AUTH_SOCK=") }
	seen := &recordedBox{Boundary: box}
	options.Boundary, options.Home, options.HidePaths = seen, home, []string{elsewhere}
	options.BoxExtra = func(b *boundary.Box) { b.Write = append(b.Write, dir) } // the queue of the fake agent
	if res := runner.Smoke(t.Context(), options, adapter, time.Minute); res != (runner.SmokeResult{}) {
		t.Fatalf("problem %q\n%s", res.Problem, res.Screen)
	}
	agent := func(b boundary.Box) bool { return b.Terminal && slices.Contains(b.Hide, elsewhere) }
	if !slices.ContainsFunc(seen.boxes, agent) {
		t.Errorf("the agent did not start in a box: %+v", seen.boxes)
	}
}

// The agent wrote the repository the smoke run counts commits in: git must not
// start what it names outside the box.
func TestSmokeRunsNothingOfTheRepositoryOutsideTheBox(t *testing.T) {
	box := realBox(t)
	// The variable would take the place of the command of the repository.
	t.Setenv("GIT_SSH_COMMAND", "")
	if err := os.Unsetenv("GIT_SSH_COMMAND"); err != nil {
		t.Fatal(err)
	}
	options, adapter, dir := smokeRig(t, "smoke_trap", "")
	environ, home := options.Workspace.Environ, t.TempDir()
	options.Workspace.Environ = func() []string { return append(environ(), "HOME="+home, "SSH_AUTH_SOCK=") }
	options.Boundary, options.Home = box, home
	options.BoxExtra = func(b *boundary.Box) { b.Write = append(b.Write, dir) }
	res := runner.Smoke(t.Context(), options, adapter, time.Minute)
	if res.Problem != "the work directory has 0 commits instead of 1" {
		t.Errorf("problem %q\n%s", res.Problem, res.Screen)
	}
	if _, err := os.Stat(filepath.Join(dir, "trap-ran")); err == nil {
		t.Error("git ran a command of the repository outside the box")
	}
}

// recordedBox keeps the boxes commands were built in.
type recordedBox struct {
	boundary.Boundary
	mu    sync.Mutex
	boxes []boundary.Box
}

func (r *recordedBox) Command(ctx context.Context, box boundary.Box, path string, args ...string) (*boundary.Command, error) {
	r.mu.Lock()
	r.boxes = append(r.boxes, box)
	r.mu.Unlock()
	return r.Boundary.Command(ctx, box, path, args...)
}

func TestSmokeStartsNoAgentWithoutABox(t *testing.T) {
	t.Parallel()
	options, adapter, dir := smokeRig(t, "smoke", "")
	options.Boundary = noBox{}
	res := runner.Smoke(t.Context(), options, adapter, time.Minute)
	if !strings.HasPrefix(res.Problem, "agents cannot run in a box: ") {
		t.Errorf("problem %q", res.Problem)
	}
	if started, _ := filepath.Glob(filepath.Join(dir, "brief-*.txt")); len(started) > 0 {
		t.Error("the agent started")
	}
}

func TestSmokeEndsAnAgentAtTheLimit(t *testing.T) {
	t.Parallel()
	options, adapter, dir := smokeRig(t, "hang", "")
	res := runner.Smoke(t.Context(), options, adapter, time.Second)
	if res.Problem != "no result within the limit of 1s" {
		t.Errorf("problem %q", res.Problem)
	}
	if pid := agentPID(t, dir); !gone(pid) {
		t.Errorf("the agent %d still runs", pid)
	}
}

func TestSmokeEndsTheAgentOfACanceledContext(t *testing.T) {
	t.Parallel()
	options, adapter, dir := smokeRig(t, "hang", "")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pid := make(chan int, 1)
	go func() {
		pid <- agentPID(t, dir)
		cancel()
	}()
	res := runner.Smoke(ctx, options, adapter, time.Minute)
	if res.Problem != "interrupted" {
		t.Errorf("problem %q", res.Problem)
	}
	if p := <-pid; !gone(p) {
		t.Errorf("the agent %d still runs", p)
	}
}

func TestSmokeScreenHoldsNoSecret(t *testing.T) {
	const planted = "value-of-a-secret-of-the-smoke-test"
	t.Setenv("SMOKE_TEST_API_KEY", planted)
	options, adapter, _ := smokeRig(t, "noresult", "the key is "+planted)
	res := runner.Smoke(t.Context(), options, adapter, time.Minute)
	if res.Problem != "the agent wrote no result file" {
		t.Errorf("problem %q", res.Problem)
	}
	if !strings.Contains(res.Screen, "the key is ") || strings.Contains(res.Screen, planted) {
		t.Errorf("screen:\n%s", res.Screen)
	}
}

func TestSmokeBriefNamesNeitherTheTokenNorTheAnswer(t *testing.T) {
	t.Parallel()
	options, adapter, dir := smokeRig(t, "noresult", "")
	runner.Smoke(t.Context(), options, adapter, time.Minute)
	data, err := os.ReadFile(filepath.Join(dir, "brief-1.txt")) //nolint:gosec // a file of this test
	if err != nil {
		t.Fatal(err)
	}
	// The path of the file the agent reads holds random IDs.
	var brief strings.Builder
	for i, part := range strings.Split(string(data), "`") {
		if !strings.HasSuffix(part, "SKILL.md") {
			brief.WriteString(part)
		} else if i%2 != 1 {
			t.Errorf("the path is not quoted: %q", part)
		}
	}
	for _, not := range []string{"42", "smoke-"} {
		if strings.Contains(brief.String(), not) {
			t.Errorf("the brief holds %q:\n%s", not, brief.String())
		}
	}
}

// An agent can work the number out without python3, so the missing program fails the run.
func TestSmokeNamesAMissingPython(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(git, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	options, adapter, _ := smokeRig(t, "smoke", "") // built before the PATH changes
	t.Setenv("PATH", bin)
	res := runner.Smoke(t.Context(), options, adapter, time.Minute)
	if !strings.HasPrefix(res.Problem, "python3 is not found") || !strings.Contains(res.Screen, "agent start mode=smoke") {
		t.Errorf("problem %q\n%s", res.Problem, res.Screen)
	}
}
