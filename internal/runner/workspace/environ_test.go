// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// hooked is a workspace whose git starts from the environment of this process
// and the given variables.
func hooked(t *testing.T, env ...string) *workspace.Workspace {
	t.Helper()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws.Environ = func() []string { return append(os.Environ(), env...) }
	return ws
}

func gitOutput(t *testing.T, ws *workspace.Workspace, args ...string) string {
	t.Helper()
	out, err := workspace.GitOutput(ws, t.Context(), time.Minute, t.TempDir(), args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWorkspacesDoNotShareTheirEnvironment(t *testing.T) {
	t.Parallel()
	first := hooked(t, "GIT_AUTHOR_NAME=first", "GIT_AUTHOR_EMAIL=first@example.com")
	second := hooked(t, "GIT_AUTHOR_NAME=second", "GIT_AUTHOR_EMAIL=second@example.com")

	for want, ws := range map[string]*workspace.Workspace{"first": first, "second": second} {
		if got := gitOutput(t, ws, "var", "GIT_AUTHOR_IDENT"); !strings.HasPrefix(got, want+" <"+want+"@example.com>") {
			t.Errorf("git of the %s workspace has the author %q", want, got)
		}
	}
}

func TestVariablesOfTheRunnerFromTheHookDoNotReachGit(t *testing.T) {
	t.Parallel()
	// The alias lets git print the environment it got.
	ws := hooked(t, "WINDKRAFT_RUNNER_TOKEN=secret-of-the-hook", "WK_FROM_HOOK=here",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=alias.printenv", "GIT_CONFIG_VALUE_0=!env")

	got := gitOutput(t, ws, "printenv")

	if !strings.Contains(got, "WK_FROM_HOOK=here") {
		t.Fatalf("git did not get the environment of the hook:\n%s", got)
	}
	if strings.Contains(got, "secret-of-the-hook") {
		t.Error("a variable of the runner reached git")
	}
}
