// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package agent_test

import (
	"context"
	"os"
	"os/exec"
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
			path := realProgram(t, tt.program)
			// A shim of a tool manager that has no version exits 1 as well: only a program that runs counts.
			if err := exec.CommandContext(t.Context(), path, "--version").Run(); err != nil { //nolint:gosec // the program of the test
				t.Skipf("%s does not run: %v", tt.program, err)
			}
			got := tt.reporter(path).SignInStatus(context.Background(), emptyConfigEnv(t))
			if got.State != agent.StateSignedOut {
				t.Fatalf("state = %q (reason %q), want %q", got.State, got.Reason, agent.StateSignedOut)
			}
		})
	}
}
