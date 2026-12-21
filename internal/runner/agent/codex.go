// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// Codex starts the Codex CLI in an interactive session.
//
// The options and the screens were observed with Codex CLI 0.179.0. Codex
// chooses its session ID itself, so the runner cannot resume a session: every
// run starts a fresh one with the full prompt. The runner collects no usage of
// Codex and detects no usage limit of it.
type Codex struct {
	// Binary is the program name or path.
	Binary string
}

// Type returns the agent type.
func (Codex) Type() gen.AgentType { return gen.Codex }

// Program is the program name or path.
func (c Codex) Program() string { return c.Binary }

// Probe looks for the program.
func (c Codex) Probe() error {
	if _, err := exec.LookPath(c.Binary); err != nil {
		return fmt.Errorf("agent program %q not found: %w", c.Binary, err)
	}
	return nil
}

// Resumable is false: Codex picks the session ID itself.
func (Codex) Resumable() bool { return false }

// Command builds an interactive session without approvals and without the
// sandbox, so that an unattended run never waits for a person. --no-daemon
// keeps the session out of the shared background server: that server would keep
// the environment of the first run. The arguments of the profile come before
// the prompt, and `--` ends the options so that the prompt is never read as a
// value. The session ID of the spec is not used and Resume is ignored.
func (c Codex) Command(spec Spec) (Command, error) {
	args := []string{"--no-daemon", "--model", spec.Model}
	for _, dir := range spec.AddDirs {
		args = append(args, "--add-dir", dir)
	}
	args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	args = append(args, spec.Arguments...)
	args = append(args, "--", Prompt)
	return Command{Path: c.Binary, Args: args}, nil
}

// DetectUsageLimit finds no limit: the limit screens of Codex are not known.
func (Codex) DetectUsageLimit([]byte, time.Time) UsageLimit { return UsageLimit{} }

// VerifiedVersion is the Codex version the screens and options were observed with.
func (Codex) VerifiedVersion() string { return "0.179.0" }

// ProgramPath is the program of the adapter.
func (c Codex) ProgramPath() string { return c.Binary }

// Quota is nil: no reading of the quota of Codex is recorded yet.
func (Codex) Quota(context.Context) *int { return nil }

// TelemetryEnv is nil: the runner collects no usage of Codex.
func (Codex) TelemetryEnv(string) []string { return nil }

var (
	// "Trust this folder? ... 1. Trust and continue (selected) 2. Back to Agent Command Center".
	codexTrustDialog = regexp.MustCompile(`trust this folder\?.*trust and continue.*back to agent command center(?: enter to continue . esc back . \^c quit)?`)
	// A running session shows the interrupt hint, or the row "permissions: YOLO mode" that the
	// option --dangerously-bypass-approvals-and-sandbox sets.
	codexWorking = regexp.MustCompile(`esc to interrupt|permissions: yolo mode`)
	// The same waiting prompts as for Claude Code, and the sign-in screen: "Press enter to continue".
	codexWaiting = regexp.MustCompile(`enter to continue|enter to confirm|esc to cancel|\(y/n\)|\[y/n\]`)
)

// Startup reads the screen of a starting Codex session. The trust dialog
// selects "Trust and continue", so Enter answers it. Codex draws every word at
// a screen position, which positionedText turns into spaces and line breaks.
func (Codex) Startup(screen []byte) Startup {
	rows := lastRows(plainCase(positionedText(afterLastErase(screen))), screenRows)
	flat := strings.ToLower(strings.Join(strings.Fields(rows), " "))
	end := func(re *regexp.Regexp) int {
		if m := re.FindAllStringIndex(flat, -1); len(m) > 0 {
			return m[len(m)-1][1]
		}
		return -1
	}
	trust, work, wait := end(codexTrustDialog), end(codexWorking), end(codexWaiting)
	newest := max(trust, work, wait)
	switch {
	case newest < 0:
	case newest == work:
		return Startup{Working: true}
	case newest == trust:
		return Startup{Dialog: "workspace trust", Keys: []KeyStep{{Keys: keyEnter}}}
	default:
		return Startup{Blocked: firstPromptLine(rows)}
	}
	return Startup{}
}

// absoluteMove is "ESC [ row ; column H", the cursor move Codex puts before every run of text.
var absoluteMove = regexp.MustCompile(`\x1b\[(\d+);(\d+)H`)

// positionedText replaces each absolute cursor move by a line break when the
// row changes and by a space when it stays in the row.
func positionedText(raw []byte) []byte {
	last := -1
	return absoluteMove.ReplaceAllFunc(raw, func(m []byte) []byte {
		row, _ := strconv.Atoi(string(absoluteMove.FindSubmatch(m)[1]))
		defer func() { last = row }()
		if row == last {
			return []byte(" ")
		}
		return []byte("\r\n")
	})
}
