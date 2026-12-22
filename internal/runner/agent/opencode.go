// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// OpenCode starts the OpenCode CLI with `opencode run`.
//
// The options and the output were observed with OpenCode 2.6.6. The terminal
// interface of OpenCode has no option for the model, so the runner starts
// `run`, which takes the message, the model and the option --auto. It ends
// after the answer, and the result file is what the run delivers. OpenCode
// chooses its session ID itself, so the runner cannot resume a session: every
// run starts a fresh one with the full prompt. The runner collects no usage of
// OpenCode and detects no usage limit of it.
//
// OpenCode has no option like --add-dir. With --auto it approves every
// permission that its configuration does not deny, which includes reading a
// directory outside the working directory. Spec.AddDirs is therefore not
// passed on; the agent finds the path in WINDKRAFT_READONLY_DIR.
type OpenCode struct {
	// Binary is the program name or path.
	Binary string
}

// Type returns the agent type.
func (OpenCode) Type() gen.AgentType { return gen.Opencode }

// Program is the program name or path.
func (o OpenCode) Program() string { return o.Binary }

// Probe looks for the program.
func (o OpenCode) Probe() error {
	if _, err := exec.LookPath(o.Binary); err != nil {
		return fmt.Errorf("agent program %q not found: %w", o.Binary, err)
	}
	return nil
}

// Resumable is false: OpenCode picks the session ID itself.
func (OpenCode) Resumable() bool { return false }

// EnvVars are the variables of OpenCode. The key of a model provider has any
// name, so a person names it in the settings of the runner.
func (OpenCode) EnvVars() []string { return []string{"OPENCODE_*"} }

// Command builds a run that approves the permissions itself, so that an
// unattended run never waits for a person. --standalone keeps it out of the
// shared background service: that service would keep the environment of the
// first run. The model is passed on as the choice holds it, as provider/model.
// No thinking level is passed: no switch is verified for the pinned version, so
// spec.Thinking is ignored and the server offers no level for OpenCode.
// `--` ends the options. The session ID of the spec is not used and Resume is ignored.
func (o OpenCode) Command(spec Spec) (Command, error) {
	args := append([]string{"run", "--standalone", "--auto"}, modelArgs(spec.Model)...)
	args = append(args, "--", Prompt)
	return Command{Path: o.Binary, Args: args}, nil
}

// DetectUsageLimit finds no limit: the limit messages of OpenCode are not known.
func (OpenCode) DetectUsageLimit([]byte, time.Time) UsageLimit { return UsageLimit{} }

// Limits reports that OpenCode has no limit of its own to read.
func (OpenCode) Limits(context.Context) []Limit { return unavailable(wire.LimitProgramHasNoReading) }

// TelemetryEnv is nil: the runner collects no usage of OpenCode.
func (OpenCode) TelemetryEnv(string) []string { return nil }

var (
	// `opencode run` prints the agent and the model of the message first: "> build · m1".
	openCodeWorking = regexp.MustCompile(`(?m)^ ?> \S+ . \S+`)
	// A confirmation prompt that waits for a key.
	openCodeWaiting = regexp.MustCompile(`enter to confirm|esc to cancel|\(y/n\)|\[y/n\]`)
)

// Startup reads the output of a starting run. OpenCode shows no start-up
// dialog in this mode, so the answer to a screen that waits is always a stop.
func (OpenCode) Startup(screen []byte) Startup {
	rows := lastRows(plainCase(afterLastErase(screen)), screenRows)
	lower := strings.ToLower(rows)
	end := func(re *regexp.Regexp) int {
		if m := re.FindAllStringIndex(lower, -1); len(m) > 0 {
			return m[len(m)-1][1]
		}
		return -1
	}
	work, wait := end(openCodeWorking), end(openCodeWaiting)
	switch {
	case work < 0 && wait < 0:
		return Startup{}
	case work > wait:
		return Startup{Working: true}
	default:
		return Startup{Blocked: firstPromptLine(rows)}
	}
}
