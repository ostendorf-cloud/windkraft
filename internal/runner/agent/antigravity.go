// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// Antigravity starts the Antigravity CLI, the program `agy`, in an interactive session.
//
// The options and the sign-in screen were observed with agy 1.6.1. What is not
// proven by a recorded fixture is not built: the screen of a working session,
// the limit message, the denial of a tool call and the quota reading are open
// until scripts/record_agent_fixtures.py ran on a signed-in host. Until then
// the adapter detects no usage limit, reads no quota and cannot resume.
// The report page docs/04.reference/9.agent-programs.md lists what is open.
type Antigravity struct {
	// Binary is the program name or path.
	Binary string
}

// Type returns the agent type.
func (Antigravity) Type() gen.AgentType { return gen.Antigravity }

// Probe looks for the program.
func (a Antigravity) Probe() error {
	if _, err := exec.LookPath(a.Binary); err != nil {
		return fmt.Errorf("agent program %q not found: %w", a.Binary, err)
	}
	return nil
}

// Resumable is false: the conversation ID of agy is chosen by the program and no
// fixture shows where a run can read it.
func (Antigravity) Resumable() bool { return false }

// VerifiedVersion is the agy version the options and the sign-in screen were observed with.
func (Antigravity) VerifiedVersion() string { return "1.6.1" }

// ProgramPath is the program of the adapter.
func (a Antigravity) ProgramPath() string { return a.Binary }

// Command builds an interactive session that approves every tool call itself, so
// that an unattended run never waits for a person. -i starts the session with the
// prompt and keeps it open; `--no-server` keeps it out of the shared background
// server, which would keep the environment of the first run. The arguments of the
// profile come before the prompt. The session ID of the spec is not used and Resume
// is ignored.
func (a Antigravity) Command(spec Spec) (Command, error) {
	args := []string{"--dangerously-skip-permissions", "--no-server", "--model", spec.Model}
	for _, dir := range spec.AddDirs {
		args = append(args, "--add-dir", dir)
	}
	args = append(args, spec.Arguments...)
	args = append(args, "-i", Prompt)
	return Command{Path: a.Binary, Args: args}, nil
}

// DetectUsageLimit finds no limit: the limit message of agy is not recorded.
func (Antigravity) DetectUsageLimit([]byte, time.Time) UsageLimit { return UsageLimit{} }

// TelemetryEnv is nil: the runner collects no usage of agy.
func (Antigravity) TelemetryEnv(string) []string { return nil }

// Quota is nil: `agy usage` shows the quota, but no signed-in output is recorded.
func (Antigravity) Quota() *int { return nil }

var (
	// "Welcome to the Antigravity CLI. You are currently not signed in." with "Select login method".
	antigravityLogin = regexp.MustCompile(`you are currently not signed in|select login method|authentication required`)
	// The same waiting prompts as for the other programs.
	antigravityWaiting = regexp.MustCompile(`enter to confirm|esc to cancel|\(y/n\)|\[y/n\]`)
)

// Startup reads the screen of a starting session. It knows the sign-in screen only: a login
// is never automated, so the answer is a stop. A screen of a working session is not recorded,
// so Working is never reported and the start watch ends with its window.
func (Antigravity) Startup(screen []byte) Startup {
	rows := lastRows(plainCase(afterLastErase(screen)), screenRows)
	lower := strings.ToLower(strings.Join(strings.Fields(rows), " "))
	end := func(re *regexp.Regexp) int {
		if m := re.FindAllStringIndex(lower, -1); len(m) > 0 {
			return m[len(m)-1][1]
		}
		return -1
	}
	login, wait := end(antigravityLogin), end(antigravityWaiting)
	switch {
	case login < 0 && wait < 0:
		return Startup{}
	case login >= wait:
		return Startup{Blocked: "Antigravity is not signed in: sign in once as the user of the runner"}
	default:
		return Startup{Blocked: firstPromptLine(rows)}
	}
}
