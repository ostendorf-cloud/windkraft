// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

// The stand-in for agy is a shell script, and on Windows run ends at the platform check.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// agy updates itself unless the variable is "true", so every call of it by the check needs it.
func TestCheckStartsAgyWithoutSelfUpdate(t *testing.T) {
	bin := testutil.BuildTool(t, "fakeagent")
	dir := testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{}), true)
	testutil.InstallTool(t, bin, filepath.Join(dir, "bin"), "claude")
	tmp := t.TempDir()
	calls, agy := filepath.Join(tmp, "calls"), filepath.Join(tmp, "agy")
	script := "#!/bin/sh\necho \"$AGY_CLI_DISABLE_AUTO_UPDATE|$*\" >> '" + calls + "'\nif [ \"$1\" = plugin ]; then echo '[]'; else echo 1.6.1; fi\n"
	if err := os.WriteFile(agy, []byte(script), 0o700); err != nil { //nolint:gosec // the test runs the script
		t.Fatal(err)
	}

	code, stdout, stderr := run(t, nil, "check", "--antigravity-binary", agy)
	if code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
	}
	got, err := os.ReadFile(calls) //nolint:gosec // a file of this test
	if err != nil {
		t.Fatalf("agy was not called: %v", err)
	}
	for line := range strings.Lines(string(got)) {
		if !strings.HasPrefix(line, "true|") {
			t.Errorf("call without the variable set to true: %q", line)
		}
	}
}

// A broken agy is a problem of the host, like any other agent program.
func TestCheckReportsAnAgyThatDoesNotRun(t *testing.T) {
	bin := testutil.BuildTool(t, "fakeagent")
	dir := testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{}), true)
	testutil.InstallTool(t, bin, filepath.Join(dir, "bin"), "claude")
	agy := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(agy, []byte("#!/bin/sh\nexit 127\n"), 0o700); err != nil { //nolint:gosec // the test runs the script
		t.Fatal(err)
	}

	code, stdout, stderr := run(t, nil, "check", "--antigravity-binary", agy)
	if code != 1 {
		t.Fatalf("code %d, want 1\n%s\n%s", code, stdout, stderr)
	}
	want := "problem: the agent program " + agy + " does not run: --version exited with code 127"
	if !strings.Contains(stdout+stderr, want) {
		t.Fatalf("no %q in\n%s\n%s", want, stdout, stderr)
	}
}

func TestRunTurnsOffTheSelfUpdates(t *testing.T) {
	// Another value of the host is replaced.
	t.Setenv(agent.EnvAgyNoUpdate, "false")
	t.Setenv(agent.EnvClaudeNoUpdate, "0")
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// The work directory cannot be made, so the command ends before it connects.
	env := map[string]string{
		"WINDKRAFT_RUNNER_SERVER":   "https://windkraft.invalid",
		"WINDKRAFT_RUNNER_TOKEN":    "token",
		"WINDKRAFT_RUNNER_WORK_DIR": filepath.Join(file, "work"),
	}
	code, stdout, stderr := run(t, env, "run")
	if code != 1 || !strings.Contains(stderr, file) {
		t.Fatalf("code %d, want an end at the work directory\n%s\n%s", code, stdout, stderr)
	}
	if got := os.Getenv(agent.EnvAgyNoUpdate); got != "true" {
		t.Errorf("%s = %q, want %q", agent.EnvAgyNoUpdate, got, "true")
	}
	if got := os.Getenv(agent.EnvClaudeNoUpdate); got != "1" {
		t.Errorf("%s = %q, want %q", agent.EnvClaudeNoUpdate, got, "1")
	}
}
