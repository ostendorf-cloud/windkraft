// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

func run(t *testing.T, env map[string]string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	lookup := func(name string) (string, bool) {
		v, ok := env[name]
		return v, ok
	}
	// The commands set this in the process: restore it after the test. It starts empty, because
	// mise.toml already sets it for the tests.
	t.Setenv(agent.EnvAgyNoUpdate, "")
	code = execute(context.Background(), args, &out, &errOut, lookup)
	return code, out.String(), errOut.String()
}

func TestVersionFlagAndCommandPrintTheSameLine(t *testing.T) {
	const want = "windkraft-runner dev (unknown)\n"
	for _, arg := range []string{"--version", "version"} {
		code, stdout, stderr := run(t, nil, arg)
		if code != 0 || stdout != want || stderr != "" {
			t.Errorf("%s: code %d, stdout %q, stderr %q, want %q", arg, code, stdout, stderr, want)
		}
	}
}

func TestTokenIsNotAFlag(t *testing.T) {
	code, _, stderr := run(t, nil, "run", "--token", "secret-value")
	if code != 2 || !strings.Contains(stderr, "unknown flag") {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	if strings.Contains(stderr, "secret-value") {
		// cobra repeats the flag name, never its value: keep it that way.
		t.Fatalf("the value of the flag was printed: %q", stderr)
	}
}

func TestRunNeedsServerAndToken(t *testing.T) {
	code, _, stderr := run(t, nil, "run")
	if code != 1 || !strings.Contains(stderr, "server URL is required") || !strings.Contains(stderr, "token is required") {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
}

func TestRunNeverPrintsTheToken(t *testing.T) {
	env := map[string]string{
		"WINDKRAFT_RUNNER_SERVER": "http://example.com", // refused: clear text
		"WINDKRAFT_RUNNER_TOKEN":  "super-secret-token",
	}
	code, stdout, stderr := run(t, env, "run")
	if code != 1 || strings.Contains(stdout+stderr, "super-secret-token") {
		t.Fatalf("code %d, output %q %q", code, stdout, stderr)
	}
}

func TestCheck(t *testing.T) {
	bin := testutil.BuildTool(t, "fakeagent")
	tests := []struct {
		name     string
		setup    func(t *testing.T) (path string)
		args     []string
		wantCode int
		wantOut  []string
		wantNot  []string
	}{
		{
			name: "everything present",
			setup: func(t *testing.T) string {
				dir := testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{}), true)
				testutil.InstallTool(t, bin, filepath.Join(dir, "bin"), "claude")
				return os.Getenv("PATH")
			},
			wantCode: 0,
			wantOut:  []string{"found agent type claude", "the host is ready"},
			wantNot:  []string{"codex", "opencode"},
		},
		{
			name: "codex and opencode set by flag",
			setup: func(t *testing.T) string {
				testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{}), true)
				return os.Getenv("PATH")
			},
			args:     []string{"--claude-binary", bin, "--codex-binary", bin, "--opencode-binary", bin},
			wantCode: 0,
			wantOut:  []string{"found agent type claude", "found agent type codex", "found agent type opencode", "the host is ready"},
		},
		{
			name: "codex program missing",
			setup: func(t *testing.T) string {
				testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{}), true)
				return os.Getenv("PATH")
			},
			args:     []string{"--claude-binary", bin, "--codex-binary", "windkraft-no-such-codex"},
			wantCode: 1,
			wantOut:  []string{"found agent type claude", "problem: agent program", "windkraft-no-such-codex"},
		},
		{
			name: "agent missing",
			setup: func(t *testing.T) string {
				testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{}), true)
				return os.Getenv("PATH")
			},
			args:     []string{"--claude-binary", "windkraft-no-such-program"},
			wantCode: 1,
			wantOut:  []string{"problem: agent program", "windkraft-no-such-program"},
		},
		{
			name: "claude turned off by the config file",
			setup: func(t *testing.T) string {
				testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{}), true)
				return os.Getenv("PATH")
			},
			args:     []string{"--config", writeConfig(t, "claude_binary: \"\"\n")},
			wantCode: 0,
			wantOut:  []string{"the host is ready"},
			wantNot:  []string{"claude"},
		},
		{
			name: "gh not logged in and no identity",
			setup: func(t *testing.T) string {
				dir := testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{Auth: []testutil.GHStep{{Exit: 1, Stderr: "not logged in"}}}), false)
				testutil.InstallTool(t, bin, filepath.Join(dir, "bin"), "claude")
				return os.Getenv("PATH")
			},
			wantCode: 1,
			wantOut:  []string{"gh is not logged in", "user.name is not set", "user.email is not set"},
		},
		{
			name: "another binary named by flag",
			setup: func(t *testing.T) string {
				testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{}), true)
				return os.Getenv("PATH")
			},
			args:     []string{"--claude-binary", bin},
			wantCode: 0,
			wantOut:  []string{"the host is ready"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setup(t)
			// Keep the system PATH for git, put the fakes first.
			code, stdout, stderr := run(t, nil, append([]string{"check"}, tt.args...)...)
			if code != tt.wantCode {
				t.Fatalf("code %d, want %d\n%s\n%s", code, tt.wantCode, stdout, stderr)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(stdout, want) {
					t.Errorf("output lacks %q:\n%s", want, stdout)
				}
			}
			for _, not := range tt.wantNot {
				if strings.Contains(stdout, not) {
					t.Errorf("output has %q:\n%s", not, stdout)
				}
			}
		})
	}
}

// The check runs git in the temporary folder. A repository around that folder must not lend the
// test its identity.
func TestCheckIgnoresARepositoryAroundTheTemporaryFolder(t *testing.T) {
	bin := testutil.BuildTool(t, "fakeagent")
	repo := t.TempDir()
	testutil.Git(t, repo, "init", "--quiet")
	testutil.Git(t, repo, "config", "user.name", "Surrounding Owner")
	testutil.Git(t, repo, "config", "user.email", "surrounding@example.com")
	tmp := filepath.Join(repo, "tmp")
	if err := os.Mkdir(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	// With a separator at the end, as macOS sets TMPDIR. Windows reads TMP and TEMP.
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, tmp+string(os.PathSeparator))
	}
	dir := testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{}), false)
	testutil.InstallTool(t, bin, filepath.Join(dir, "bin"), "claude")

	code, stdout, stderr := run(t, nil, "check")
	if code != 1 {
		t.Fatalf("code %d, want 1\n%s\n%s", code, stdout, stderr)
	}
	for _, want := range []string{"user.name is not set", "user.email is not set"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, stdout)
		}
	}
}

// The check asks every agent program for its sign-in. When an agent runs this test inside its own
// run, that must not touch the brief and the result file of the run.
func TestCheckLeavesTheRunAroundItAlone(t *testing.T) {
	bin := testutil.BuildTool(t, "fakeagent")
	dir := testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{}), true)
	testutil.InstallTool(t, bin, filepath.Join(dir, "bin"), "claude")
	for _, name := range []string{"WINDKRAFT_RESULT_FILE", "WINDKRAFT_BRIEF_FILE"} {
		if v, ok := os.LookupEnv(name); ok {
			t.Errorf("%s=%s of the run around the tests is still set", name, v)
		}
	}
	brief, result := filepath.Join(t.TempDir(), "brief.md"), filepath.Join(t.TempDir(), "result.json")
	if err := os.WriteFile(brief, []byte("# Task"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WINDKRAFT_BRIEF_FILE", brief)
	t.Setenv("WINDKRAFT_RESULT_FILE", result)

	if code, stdout, stderr := run(t, nil, "check", "--codex-binary", bin, "--opencode-binary", bin, "--antigravity-binary", bin); code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
	}
	if _, err := os.Stat(result); !os.IsNotExist(err) {
		t.Fatalf("the check wrote a result into the run around it: %v", err)
	}
}

func TestCheckWithRepositoryDirReportsMissingPlugins(t *testing.T) {
	bin := testutil.BuildTool(t, "fakeagent")
	dir := testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{}), true)
	testutil.InstallTool(t, bin, filepath.Join(dir, "bin"), "claude")
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".claude"), 0o750); err != nil {
		t.Fatal(err)
	}
	settings := `{"enabledPlugins":{"skills@market":true,"other@market":true}}`
	if err := os.WriteFile(filepath.Join(repo, ".claude", "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_PLUGIN_LIST", `[{"id":"skills@market","version":"1.2","enabled":true},{"id":"x@builtin","version":"unknown","enabled":true}]`)

	code, out, _ := run(t, nil, "check", "--repository-dir", repo)
	if code != 1 {
		t.Fatalf("code %d, output %q", code, out)
	}
	for _, want := range []string{"found plugin skills@market 1.2", "problem: enabled plugin other@market is not loaded: install it with claude plugin install other@market"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "builtin") || strings.Contains(out, "skills@market is not loaded") {
		t.Errorf("unexpected output:\n%s", out)
	}

	// Without the flag the plugins are listed and nothing is a problem.
	code, out, _ = run(t, nil, "check")
	if code != 0 || !strings.Contains(out, "found plugin skills@market 1.2") {
		t.Fatalf("code %d, output %q", code, out)
	}
}

// The plugin list holds the installs of every folder. The check names the one a
// session in the clone, or without a clone on the host, loads.
func TestCheckPrintsOnlyTheInstallThatIsLoaded(t *testing.T) {
	bin := testutil.BuildTool(t, "fakeagent")
	dir := testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{}), true)
	testutil.InstallTool(t, bin, filepath.Join(dir, "bin"), "claude")
	repo := t.TempDir()
	list, err := json.Marshal([]map[string]any{
		{"id": "skills@market", "version": "old", "enabled": true, "projectPath": t.TempDir()},
		{"id": "skills@market", "version": "new", "enabled": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_PLUGIN_LIST", string(list))

	for _, args := range [][]string{{"check"}, {"check", "--repository-dir", repo}} {
		code, out, _ := run(t, nil, args...)
		if code != 0 {
			t.Fatalf("%v: code %d, output %q", args, code, out)
		}
		if strings.Count(out, "found plugin ") != 1 || !strings.Contains(out, "found plugin skills@market new") {
			t.Errorf("%v: want one line for the loaded install:\n%s", args, out)
		}
	}
}

func TestCheckWarnsAboutAPrivateRepositoryAndStillExitsWithZero(t *testing.T) {
	bin := testutil.BuildTool(t, "fakeagent")
	dir := testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{
		Repo:     []testutil.GHStep{{Stdout: "true\tmain\n"}},
		Runs:     []testutil.GHStep{{Exit: 1, Stderr: "HTTP 403"}},
		Statuses: []testutil.GHStep{{Stdout: "{}"}},
	}), true)
	testutil.InstallTool(t, bin, filepath.Join(dir, "bin"), "claude")
	remote := filepath.Join(t.TempDir(), "hosted", "acme", "secret.git")
	testutil.Git(t, t.TempDir(), "init", "--bare", "--quiet", remote)
	testutil.RedirectGitHub(t, remote, "https://github.com/", "git@github.com:")
	code, stdout, stderr := run(t, map[string]string{"WINDKRAFT_RUNNER_ALLOWED_REPOSITORIES": "acme/secret"}, "check")
	if code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
	}
	for _, want := range []string{"the host is ready", "warning: the token of gh cannot read the checks of the private repository acme/secret"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, stdout)
		}
	}
}

// A host with a login for HTTPS only cannot prepare the workspace of a project
// that names its repository with an SSH address.
func TestCheckReadsARepositoryOverBothAddresses(t *testing.T) {
	bin := testutil.BuildTool(t, "fakeagent")
	tests := []struct {
		name     string
		prefixes []string
		wantCode int
		wantOut  []string
		wantNot  []string
	}{
		{
			name: "both forms work", prefixes: []string{"https://github.com/", "git@github.com:"},
			wantOut: []string{"read the branches of acme/secret over its HTTPS and its SSH address", "the host is ready"},
		},
		{
			name: "only HTTPS works", prefixes: []string{"https://github.com/"}, wantCode: 1,
			wantOut: []string{"problem: git cannot read acme/secret over its SSH address git@github.com:acme/secret.git"},
			wantNot: []string{"the host is ready", "over its HTTPS address"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// No address may reach github.com: SSH runs a program that fails.
			t.Setenv("GIT_SSH_COMMAND", "false")
			remote := testutil.GitRemote(t, "acme", "secret")
			dir := testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{
				Repo:     []testutil.GHStep{{Stdout: "true\tmain\n"}},
				Statuses: []testutil.GHStep{{Stdout: "{}"}},
			}), true)
			testutil.InstallTool(t, bin, filepath.Join(dir, "bin"), "claude")
			testutil.RedirectGitHub(t, remote, tt.prefixes...)
			code, stdout, stderr := run(t, map[string]string{"WINDKRAFT_RUNNER_ALLOWED_REPOSITORIES": "acme/secret"}, "check")
			if code != tt.wantCode {
				t.Fatalf("code %d, want %d\n%s\n%s", code, tt.wantCode, stdout, stderr)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(stdout, want) {
					t.Errorf("output lacks %q:\n%s", want, stdout)
				}
			}
			for _, not := range tt.wantNot {
				if strings.Contains(stdout, not) {
					t.Errorf("output has %q:\n%s", not, stdout)
				}
			}
		})
	}
}

// writeConfig writes a config file of the runner.
func writeConfig(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCheckRejectsUnreadableInventoryWithoutRepository(t *testing.T) {
	dir := testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{}), true)
	testutil.InstallTool(t, testutil.BuildTool(t, "fakeagent"), filepath.Join(dir, "bin"), "claude")
	t.Setenv("FAKE_PLUGIN_LIST", "invalid")
	code, out, _ := run(t, nil, "check")
	if code != 1 || !strings.Contains(out, "claude: the plugins cannot be listed") {
		t.Fatalf("%d: %s", code, out)
	}
}
