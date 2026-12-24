// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package agent_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

// emptyConfigEnv is an environment with an empty home, so no program finds a login or a key.
func emptyConfigEnv(t *testing.T) []string {
	t.Helper()
	home := t.TempDir()
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + home + "/.config", "CODEX_HOME=" + home + "/.codex", "CLAUDE_CONFIG_DIR=" + home + "/.claude", agent.EnvAgyNoUpdate + "=" + agent.AgyNoUpdateValue}
}

// TestRealSignInStatusWithAnEmptyConfig runs the real status commands of the installed
// programs. With an empty config directory none is signed in, and the answer is not unknown.
// The commands call no model.
func TestRealSignInStatusWithAnEmptyConfig(t *testing.T) {
	tests := []struct {
		name     string
		reporter func(path string) agent.SignInReporter
		program  string
	}{
		{"claude", func(p string) agent.SignInReporter { return agent.Claude{Binary: p} }, "claude"},
		{"codex", func(p string) agent.SignInReporter { return agent.Codex{Binary: p} }, "codex"},
		{"antigravity", func(p string) agent.SignInReporter { return agent.Antigravity{Binary: p} }, "agy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := runningProgram(t, tt.program)
			got := tt.reporter(path).SignInStatus(context.Background(), emptyConfigEnv(t), nil)
			if got.State != agent.StateSignedOut {
				t.Fatalf("state = %q (reason %q), want %q", got.State, got.Reason, agent.StateSignedOut)
			}
		})
	}
}

// runningProgram is realProgram for a program that runs. A shim of a tool manager that has no
// version exits 1, as a signed out program does.
func runningProgram(t *testing.T, program string) string {
	t.Helper()
	path := realProgram(t, program)
	if err := exec.CommandContext(t.Context(), path, "--version").Run(); err != nil { //nolint:gosec // the program of the test
		t.Skipf("%s does not run: %v", program, err)
	}
	return path
}

// TestRealCodexSignInStatusWithAKey checks the text of the installed Codex that the status depends
// on. The keys are made up, and no command calls the vendor.
func TestRealCodexSignInStatusWithAKey(t *testing.T) {
	apiKey := agent.SignInStatus{State: agent.StateSignedIn, Kind: agent.KindAPIKey}
	tests := []struct {
		name   string
		env    []string
		stored bool
		want   agent.SignInStatus
	}{
		{"codex key only", []string{"CODEX_API_KEY=made-up"}, false, apiKey},
		{"openai key only", []string{"OPENAI_API_KEY=made-up"}, false, agent.SignInStatus{State: agent.StateSignedOut, Reason: agent.ReasonNotSignedIn}},
		{"stored key", nil, true, apiKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := runningProgram(t, "codex")
			env := append(emptyConfigEnv(t), tt.env...)
			// Codex exits 1 with a configuration error when CODEX_HOME does not exist.
			for _, kv := range env {
				if dir, ok := strings.CutPrefix(kv, "CODEX_HOME="); ok {
					if err := os.MkdirAll(dir, 0o700); err != nil {
						t.Fatal(err)
					}
				}
			}
			if tt.stored {
				login := exec.CommandContext(t.Context(), path, "login", "--with-api-key") //nolint:gosec // the program of the test
				login.Env, login.Stdin = env, strings.NewReader("made-up")
				if out, err := login.CombinedOutput(); err != nil {
					t.Fatalf("codex login --with-api-key: %v: %s", err, out)
				}
			}
			if got := (agent.Codex{Binary: path}).SignInStatus(t.Context(), env, nil); got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}
