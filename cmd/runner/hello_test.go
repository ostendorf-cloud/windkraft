// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// The problems of the hello stay until the next connection, so a program whose sign-in state the runner
// reports must not be in them: after a sign-in the server would still show it as signed out. OpenCode
// reports no state, so its problem is the only sign.
func TestHelloProblemsLeaveOutTheProgramsThatReportTheirSignIn(t *testing.T) {
	bin := testutil.BuildTool(t, "fakeagent")
	// Codex is asked through its adapter, which starts the program itself.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "signin.json"), []byte(`{"login status": {"exit": 1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_AGENT_DIR", dir)
	t.Setenv("CODEX_API_KEY", "")
	signedOut := func(_ context.Context, _ string, args ...string) (checks.Output, error) {
		switch strings.Join(args, " ") {
		case "auth status":
			return checks.Output{Stdout: `{"loggedIn":false}`}, nil
		case "auth list":
			return checks.Output{Stdout: "0 credentials"}, nil
		}
		return checks.Output{}, nil
	}
	adapters := []agent.Adapter{agent.Claude{Binary: bin}, agent.Codex{Binary: bin}, agent.OpenCode{Binary: bin}}
	got := strings.Join(preflight{exec: signedOut}.helloProblems(context.Background(), adapters), "\n")
	for _, absent := range []string{"the agent claude reports", "the agent codex reports"} {
		if strings.Contains(got, absent) {
			t.Errorf("problems have %q:\n%s", absent, got)
		}
	}
	if !strings.Contains(got, "the agent opencode reports") {
		t.Errorf("problems lack opencode:\n%s", got)
	}
}
