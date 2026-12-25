// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

// No agent starts on Windows.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// smokeHost is a host for check --run with the fake agent.
type smokeHost struct {
	bin, workDir, agentDir string
}

// newSmokeHost makes a host whose agent starts take the given modes from a queue, one each.
func newSmokeHost(t *testing.T, script testutil.GHScript, modes ...string) smokeHost {
	t.Helper()
	bin := testutil.BuildTool(t, "fakeagent")
	testutil.FakeGH(t, testutil.WithGHDefaults(script), true)
	h := smokeHost{bin: bin, workDir: filepath.Join(t.TempDir(), "work"), agentDir: t.TempDir()}
	var queue []map[string]string
	for _, mode := range modes {
		queue = append(queue, map[string]string{"mode": mode})
	}
	data, err := json.Marshal(queue)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.agentDir, "queue.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	// The fake agent gets it only with --agent-env.
	t.Setenv("FAKE_AGENT_DIR", h.agentDir)
	t.Setenv("FAKE_AGENT_ROOT", h.workDir)
	return h
}

func (h smokeHost) args(more ...string) []string {
	return append([]string{"check", "--run", "--work-dir", h.workDir, "--agent-env", "FAKE_AGENT_DIR,FAKE_AGENT_ROOT"}, more...)
}

// briefs counts the starts of the fake agent.
func (h smokeHost) briefs(t *testing.T) int {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(h.agentDir, "brief-*.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return len(files)
}

// noSmokeDir fails when a directory of a smoke run is left.
func (h smokeHost) noSmokeDir(t *testing.T) {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(h.workDir, "smoke-*"))
	if err != nil || len(left) > 0 {
		t.Errorf("left behind: %v %v", left, err)
	}
}

func wantAll(t *testing.T, out string, want, not []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
	for _, n := range not {
		if strings.Contains(out, n) {
			t.Errorf("output has %q:\n%s", n, out)
		}
	}
}

func TestCheckRunPassesForAnAgentWithAndWithoutATerminal(t *testing.T) {
	h := newSmokeHost(t, testutil.GHScript{}, "smoke", "smoke")
	code, stdout, stderr := run(t, nil, h.args("--claude-binary", h.bin, "--codex-binary", h.bin)...)
	if code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
	}
	wantAll(t, stdout, []string{
		"smoke run of claude started, it can take 3 minutes\nsmoke run of claude passed\n",
		"smoke run of codex started, it can take 3 minutes\nsmoke run of codex passed\n",
		"the host is ready",
	}, []string{"problem:"})
	h.noSmokeDir(t)
}

func TestCheckRunFails(t *testing.T) {
	tests := []struct {
		name, mode, agent, reason string
	}{
		{"wrong token", "smoke_wrong_token", "claude", "the result does not hold the token"},
		{"no 42", "smoke_no_42", "claude", "the result does not hold 42"},
		{"no commit", "smoke_no_commit", "claude", "the work directory has 0 commits instead of 1"},
		{"invalid result", "invalid", "claude", "the result file holds no valid result"},
		{"no result", "noresult", "claude", "the agent wrote no result file"},
		{"no result without a terminal", "noresult", "codex", "the agent ended with exit code 0 and no valid result file"},
		{"wrong token without a terminal", "smoke_wrong_token", "codex", "the result does not hold the token"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newSmokeHost(t, testutil.GHScript{}, tt.mode)
			args := []string{"--claude-binary", h.bin}
			if tt.agent == "codex" {
				args = []string{"--codex-binary", h.bin, "--config", writeConfig(t, "claude_binary: \"\"\n")}
			}
			code, stdout, stderr := run(t, nil, h.args(args...)...)
			if code != 1 {
				t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
			}
			wantAll(t, stdout, []string{
				"problem: smoke run of " + tt.agent + " failed: " + tt.reason,
				"\n  agent start mode=" + tt.mode + "\n",
			}, []string{"the host is ready", "\x1b"})
			h.noSmokeDir(t)
		})
	}
}

func TestCheckRunStartsTheOtherProgramsAfterAFailure(t *testing.T) {
	h := newSmokeHost(t, testutil.GHScript{}, "noresult", "smoke")
	code, stdout, stderr := run(t, nil, h.args("--claude-binary", h.bin, "--codex-binary", h.bin)...)
	if code != 1 {
		t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
	}
	wantAll(t, stdout, []string{"problem: smoke run of claude failed: ", "smoke run of codex passed"}, []string{"the host is ready"})
}

func TestCheckRunIsSkippedOnAHostWithAProblem(t *testing.T) {
	h := newSmokeHost(t, testutil.GHScript{Auth: []testutil.GHStep{{Exit: 1, Stderr: "not logged in"}}}, "smoke")
	code, stdout, stderr := run(t, nil, h.args("--claude-binary", h.bin)...)
	if code != 1 {
		t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
	}
	wantAll(t, stdout, []string{"smoke run skipped: fix the problems first", "gh is not logged in"}, []string{"started"})
	if n := h.briefs(t); n != 0 {
		t.Errorf("the agent started %d times", n)
	}
}

func TestCheckRunWithoutAnAgentProgram(t *testing.T) {
	h := newSmokeHost(t, testutil.GHScript{})
	code, stdout, stderr := run(t, nil, h.args("--config", writeConfig(t, "claude_binary: \"\"\n"))...)
	if code != 1 {
		t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
	}
	wantAll(t, stdout, []string{"problem: no agent program was found, so the smoke run started nothing"}, []string{"the host is ready"})
}

func TestCheckWithoutRunStartsNoAgent(t *testing.T) {
	h := newSmokeHost(t, testutil.GHScript{}, "smoke")
	code, stdout, stderr := run(t, nil, "check", "--work-dir", h.workDir, "--claude-binary", h.bin, "--codex-binary", h.bin)
	if code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
	}
	wantAll(t, stdout, []string{"the host is ready"}, []string{"smoke run"})
	if n := h.briefs(t); n != 0 {
		t.Errorf("the agent started %d times", n)
	}
}

// A start removes the temporary folders of its root. The one of the service belongs to its runs.
func TestCheckRunLeavesARunningRunnerAlone(t *testing.T) {
	h := newSmokeHost(t, testutil.GHScript{}, "smoke")
	live := []string{
		filepath.Join(h.workDir, "tmp", "0123456789ab", "file"),
		filepath.Join(h.workDir, "tasks", "01a29a7e-146e-75bb-bcda-9c50b8379085", "runs", "01a2a25e-ee66-70cf-be52-efe940ea61ee", "output.spool"),
	}
	for _, file := range live {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("live"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	code, stdout, stderr := run(t, nil, h.args("--claude-binary", h.bin)...)
	if code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
	}
	for _, file := range live {
		if got, err := os.ReadFile(file); err != nil || string(got) != "live" { //nolint:gosec // a file of this test
			t.Errorf("%s: %q %v", file, got, err)
		}
	}
	h.noSmokeDir(t)
}

func TestCheckRunCleansUpAfterAnInterrupt(t *testing.T) {
	h := newSmokeHost(t, testutil.GHScript{}, "hang", "smoke")
	t.Setenv(agent.EnvAgyNoUpdate, "")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(h.agentDir, "agent.pid")); err == nil {
				cancel()
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	var stdout, stderr bytes.Buffer
	code := execute(ctx, h.args("--claude-binary", h.bin, "--codex-binary", h.bin), &stdout, &stderr, func(string) (string, bool) { return "", false })
	if code != 1 {
		t.Fatalf("code %d\n%s\n%s", code, stdout.String(), stderr.String())
	}
	wantAll(t, stdout.String(), []string{"smoke run of claude failed: interrupted"}, []string{"smoke run of codex", "the host is ready"})
	h.noSmokeDir(t)
}

// signIns says how the status commands of the fake agent answer.
func (h smokeHost) signIns(t *testing.T, answers string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(h.agentDir, "signin.json"), []byte(answers), 0o600); err != nil {
		t.Fatal(err)
	}
}

const (
	claudeOut = `"auth status": {"out": "{\"loggedIn\":false}"}`
	codexIn   = `"login status": {"exit": 0}`
	codexOut  = `"login status": {"exit": 1}`
	agyOut    = `"login --status": {"exit": 1}`
)

func TestCheckRunLeavesOutAProgramThatIsSignedOut(t *testing.T) {
	h := newSmokeHost(t, testutil.GHScript{}, "smoke")
	h.signIns(t, "{"+claudeOut+", "+codexIn+"}")
	code, stdout, stderr := run(t, nil, h.args("--signed-in-only", "--claude-binary", h.bin, "--codex-binary", h.bin)...)
	if code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
	}
	wantAll(t, stdout, []string{"smoke run of claude left out: it is not signed in\n", "smoke run of codex passed", "the host is ready"},
		[]string{"smoke run of claude started", "problem:"})
	if n := h.briefs(t); n != 1 {
		t.Errorf("the agent started %d times", n)
	}
}

func TestCheckRunStartsNothingWhenAllAreSignedOut(t *testing.T) {
	h := newSmokeHost(t, testutil.GHScript{})
	h.signIns(t, "{"+claudeOut+", "+codexOut+", "+agyOut+"}")
	code, stdout, stderr := run(t, nil, h.args("--signed-in-only", "--claude-binary", h.bin, "--codex-binary", h.bin, "--antigravity-binary", h.bin)...)
	if code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
	}
	var want []string
	for _, p := range []string{"claude", "codex", "antigravity"} {
		want = append(want, "smoke run of "+p+" left out: it is not signed in\n")
	}
	wantAll(t, stdout, append(want, "the host is ready"), []string{"started", "problem:"})
	if n := h.briefs(t); n != 0 {
		t.Errorf("the agent started %d times", n)
	}
}

func TestCheckRunTriesAProgramWithoutAClearState(t *testing.T) {
	// The fake agent without signin.json ends a status command in a way that says nothing.
	h := newSmokeHost(t, testutil.GHScript{}, "smoke")
	code, stdout, stderr := run(t, nil, h.args("--signed-in-only", "--claude-binary", h.bin)...)
	if code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
	}
	wantAll(t, stdout, []string{"smoke run of claude passed"}, []string{"left out"})
}

// The key of a program can be in the environment alone, as claude.env of a host gives it.
func TestCheckRunAsksForTheSignInWithTheEnvironmentOfARun(t *testing.T) {
	h := newSmokeHost(t, testutil.GHScript{}, "smoke")
	h.signIns(t, `{"auth status": {"needs": "ANTHROPIC_API_KEY", "out": "{\"loggedIn\":true}", "else": {"out": "{\"loggedIn\":false}"}}}`)
	t.Setenv("ANTHROPIC_API_KEY", "made-up-key")
	code, stdout, stderr := run(t, nil, h.args("--signed-in-only", "--claude-binary", h.bin)...)
	if code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
	}
	wantAll(t, stdout, []string{"smoke run of claude passed"}, []string{"left out"})
}

func TestCheckRunAloneStartsAProgramThatIsSignedOut(t *testing.T) {
	h := newSmokeHost(t, testutil.GHScript{}, "smoke")
	h.signIns(t, "{"+claudeOut+"}")
	code, stdout, stderr := run(t, nil, h.args("--claude-binary", h.bin)...)
	if code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
	}
	wantAll(t, stdout, []string{"smoke run of claude passed"}, []string{"left out"})
}

func TestCheckSignedInOnlyNeedsRun(t *testing.T) {
	code, stdout, stderr := run(t, nil, "check", "--signed-in-only")
	if code == 0 || !strings.Contains(stderr, "--signed-in-only works only together with --run") {
		t.Errorf("code %d\n%s\n%s", code, stdout, stderr)
	}
}
