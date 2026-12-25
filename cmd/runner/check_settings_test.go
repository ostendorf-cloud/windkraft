// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// readyHost is a host on which check finds nothing but the settings.
func readyHost(t *testing.T) {
	t.Helper()
	dir := testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{}), true)
	testutil.InstallTool(t, testutil.BuildTool(t, "fakeagent"), filepath.Join(dir, "bin"), "claude")
}

func TestCheckFindsTheSettingsThatRunRefuses(t *testing.T) {
	readyHost(t)
	missing := filepath.Join(t.TempDir(), "no-token")
	for _, tt := range []struct {
		name string
		env  map[string]string
		file string
		args []string
		want string
	}{
		{name: "log level by flag", args: []string{"--log-level", "loud"}, want: `log level "loud"`},
		{name: "log level by file", file: "log_level: loud\n", want: `log level "loud"`},
		{name: "server in clear text", env: map[string]string{"SERVER": "http://api.example.com"}, want: "server URL must use https"},
		{name: "server as websocket", args: []string{"--server", "wss://api.example.com"}, want: `server URL scheme "wss" is not https`},
		{name: "usage", env: map[string]string{"USAGE": "perhaps"}, want: `usage "perhaps" is not true or false`},
		{name: "merge without checks", env: map[string]string{"ALLOW_MERGE_WITHOUT_CHECKS": "perhaps"}, want: `allow merge without checks "perhaps"`},
		{name: "enabled plugins", env: map[string]string{"REQUIRE_ENABLED_PLUGINS": "perhaps"}, want: `require enabled plugins "perhaps"`},
		{name: "without a box", env: map[string]string{"ALLOW_WITHOUT_BOUNDARY": "perhaps"}, want: `allow without boundary "perhaps"`},
		{name: "repositories", file: "allowed_repositories: [a/b/c]\n", want: `allowed repository "a/b/c"`},
		{name: "required plugin", args: []string{"--required-plugin", "nothing"}, want: `required plugin "nothing"`},
		{name: "agent variable", env: map[string]string{"AGENT_ENV": "WINDKRAFT_RUNNER_TOKEN"}, want: "agent env WINDKRAFT_RUNNER_TOKEN"},
		{name: "read path", args: []string{"--boundary-read-path", "relative"}, want: `boundary read path "relative"`},
		{name: "output limit", env: map[string]string{"MAX_OUTPUT_MIB": "much"}, want: `max output "much"`},
		{name: "token file", env: map[string]string{"TOKEN": "", "TOKEN_FILE": missing}, want: "read token file"},
		{name: "empty token file", env: map[string]string{"TOKEN": "", "TOKEN_FILE": writeConfig(t, "\n")}, want: "token is required"},
		{name: "token", env: map[string]string{"TOKEN": "made up"}, want: "token holds white space"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://api.example.com", "WINDKRAFT_RUNNER_TOKEN": "made-up"}
			for name, value := range tt.env {
				env["WINDKRAFT_RUNNER_"+name] = value
			}
			args := append([]string{"--work-dir", t.TempDir(), "--config", writeConfig(t, tt.file)}, tt.args...)

			// A setting that run takes would connect: the ended context stops it at once.
			ended, cancel := context.WithCancel(t.Context())
			cancel()
			var out, refusal strings.Builder
			code := execute(ended, append([]string{"run"}, args...), &out, &refusal,
				func(name string) (string, bool) { v, ok := env[name]; return v, ok })
			if code != 1 || !strings.Contains(refusal.String(), tt.want) {
				t.Errorf("run: code %d, stderr %q, want %q", code, refusal.String(), tt.want)
			}
			code, stdout, stderr := run(t, env, append([]string{"check"}, args...)...)
			if code != 1 {
				t.Errorf("check: code %d, want 1\n%s\n%s", code, stdout, stderr)
			}
			wantAll(t, stdout, []string{"found agent type claude", "problem: " + tt.want}, []string{"the host is ready", "warning: server", "warning: token", "made up"})
			if n := strings.Count(stdout, "problem:"); n != 1 {
				t.Errorf("%d problems, want 1:\n%s", n, stdout)
			}
		})
	}
}

func TestCheckWarnsAboutAMissingServerAndToken(t *testing.T) {
	readyHost(t)
	code, stdout, stderr := run(t, nil, "check")
	if code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
	}
	wantAll(t, stdout, []string{"the host is ready", "warning: server URL is required", "warning: token is required"}, []string{"problem:"})
}

// check passes the settings of the runner to no program it starts, like run.
func TestCheckKeepsTheTokenFromTheAgentProgram(t *testing.T) {
	dir := testutil.FakeGH(t, testutil.WithGHDefaults(testutil.GHScript{}), true)
	seen := filepath.Join(t.TempDir(), "seen")
	// A stand-in that notes the token it inherits at each start.
	script := "#!/bin/sh\n" +
		`echo "$1 token=$WINDKRAFT_RUNNER_TOKEN" >>'` + seen + "'\n" +
		"exec '" + testutil.BuildTool(t, "fakeagent") + `' "$@"` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "bin", "claude"), []byte(script), 0o700); err != nil { //nolint:gosec // a program of the test
		t.Fatal(err)
	}
	// The real environment, as in the program: a lookup of the test would not reach a child process.
	t.Setenv("WINDKRAFT_RUNNER_SERVER", "https://api.example.com")
	t.Setenv("WINDKRAFT_RUNNER_TOKEN", "made-up")
	t.Setenv(agent.EnvAgyNoUpdate, "")

	var out, errOut strings.Builder
	code := execute(t.Context(), []string{"check", "--work-dir", t.TempDir()}, &out, &errOut, os.LookupEnv)
	if code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, out.String(), errOut.String())
	}
	wantAll(t, out.String(), []string{"the host is ready"}, []string{"warning: server", "warning: token"})
	starts, err := os.ReadFile(filepath.Clean(seen))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(starts), "--version token=") || strings.Contains(string(starts), "made-up") {
		t.Errorf("starts of the agent program:\n%s", starts)
	}
}
