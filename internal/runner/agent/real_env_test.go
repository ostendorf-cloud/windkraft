// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package agent_test

import (
	"os"
	"slices"
	"testing"
)

// The environments that the tests build for a real program turn the self-update of agy off.
// The test needs no agy and no network.
func TestRealProgramEnvironmentsKeepAgyPinned(t *testing.T) {
	const want = "AGY_CLI_DISABLE_AUTO_UPDATE=true"
	for name, env := range map[string][]string{"startEnv": startEnv(t.TempDir()), "emptyConfigEnv": emptyConfigEnv(t)} {
		if !slices.Contains(env, want) {
			t.Errorf("%s does not hold %s", name, want)
		}
	}
}

// realProgram sets the variable for every start that inherits the environment of the test.
func TestRealProgramKeepsAgyPinned(t *testing.T) {
	// mise.toml sets the variable too: empty it, so only realProgram can make the test pass.
	t.Setenv("AGY_CLI_DISABLE_AUTO_UPDATE", "")
	realProgram(t, "sh")
	if got := os.Getenv("AGY_CLI_DISABLE_AUTO_UPDATE"); got != "true" {
		t.Fatalf("AGY_CLI_DISABLE_AUTO_UPDATE = %q, want %q", got, "true")
	}
}
