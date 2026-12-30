// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// Prompt is the first message of every run. The brief holds everything else.
const Prompt = "Read the brief in the file named by the environment variable " + EnvBriefFile +
	" and do what it says. When you are done, write your result as JSON to the file named by the environment variable " +
	EnvResultFile + ". The brief describes the result. " + outcomeRule

// ResumePrompt is the first message of a run that continues an earlier session.
// The session already holds the first prompt, an old brief and an old result,
// so the same words again read as a repetition: the agent then writes its old
// result once more without doing the work. This prompt says what is new.
const ResumePrompt = "This is a new run of your step. The task came back to you, and there is a new brief with new results and comments. " +
	"The paths in the environment variables " + EnvBriefFile + " and " + EnvResultFile + " changed, so read both variables again. " +
	"Read the new brief in full, do what it asks now, and do not repeat your earlier result: an earlier result does not count for this run. " +
	"When the brief has the section \"Why this step runs again\", that section is what it asks. " +
	"When you are done, write your result as JSON to the file named by " + EnvResultFile + ". " + outcomeRule

// outcomeRule closes both prompts. Agents wrote the outcome "done" for steps
// that do not have it, and the run failed after the work was finished.
const outcomeRule = "The outcome in the result must be exactly one of the outcome keys the brief lists for this step, or blocked. " +
	"Never write another word such as done: the server then rejects the result and the run counts as failed."

// Claude starts the Claude Code CLI in an interactive session.
type Claude struct {
	// Binary is the program name or path.
	Binary string
	// StatusLineCommand is the shell line Claude Code runs as its status line command. It
	// makes the program hand its limits to the runner. Empty sets none.
	StatusLineCommand string
	// StatusLineFile is the file that command writes the JSON to, and Limits reads.
	StatusLineFile string
	// StatusLineFor gives the two fields above for an account whose login is in a
	// directory. Nil leaves such an account without limits.
	StatusLineFor func(dir string) (command, file string)
	// TurnFile is the file the hooks write the end of a turn to, see WithTurnFile. Empty sets
	// no hooks.
	TurnFile string
	// Dir is the login directory of the account. Empty is the default login.
	Dir string
}

// Type returns the agent type.
func (Claude) Type() gen.AgentType { return gen.Claude }

// Resumable is true: Claude Code continues the session with the ID the runner chose.
func (Claude) Resumable() bool { return true }

// EnvVars are the variables of Claude Code. The runner drops the telemetry ones
// when it collects usage itself. The host setup sets
// DISABLE_EXTRA_USAGE_COMMAND, which hides the command that buys extra usage.
func (Claude) EnvVars() []string {
	return []string{"ANTHROPIC_*", "CLAUDE_*", "OTEL_*", "DISABLE_EXTRA_USAGE_COMMAND"}
}

// Program is the program name or path.
func (c Claude) Program() string { return c.Binary }

// Probe looks for the program.
func (c Claude) Probe() error {
	if _, err := exec.LookPath(c.Binary); err != nil {
		return fmt.Errorf("agent program %q not found: %w", c.Binary, err)
	}
	return nil
}

// PluginBinary is the program that lists the plugins of the host.
func (c Claude) PluginBinary() string { return c.Binary }

// Command builds an interactive session without permission prompts, so that an
// unattended run never waits for a person. The session ID is fixed on the first
// run and resumed afterwards. The arguments of the profile come before the
// prompt, and `--` ends the options so that the prompt is never read as a value.
func (c Claude) Command(spec Spec) (Command, error) {
	if _, err := uuid.Parse(spec.SessionID); err != nil {
		return Command{}, errors.New("agent session ID is not a UUID")
	}
	// The directories of spec.AddDirs are not passed with --add-dir. In the mode
	// bypassPermissions Claude Code reads a file outside its working directory
	// without it (observed with 2.1.345 on 2026-12-21), and every --add-dir
	// directory brings a dialog at each start of a session, with "No, exit"
	// selected and a wording that changes with the directory. That dialog stopped
	// every run of two releases. The start watch still knows it, as a second net.
	args := append(modelArgs(spec.Model), effortArgs(spec.Thinking)...)
	args = append(args, "--permission-mode", "bypassPermissions")
	if spec.Resume {
		args = append(args, "--resume", spec.SessionID)
	} else {
		args = append(args, "--session-id", spec.SessionID)
	}
	settings, err := claudeSettings(c.StatusLineCommand, c.TurnFile, spec.CommandOutputChars)
	if err != nil {
		return Command{}, fmt.Errorf("settings: %w", err)
	}
	args = append(args, "--settings", settings)
	prompt := Prompt
	if spec.Resume {
		prompt = ResumePrompt
	}
	if spec.Message != "" {
		prompt = spec.Message
	}
	args = append(args, "--", prompt)
	return Command{Path: c.Binary, Args: args}, nil
}

// claudeSettings is the JSON for the option --settings of Claude Code.
//
// attribution is always empty, which hides the lines: Claude Code otherwise tells the agent to
// name itself in commit messages and pull request descriptions, and the built-in workflows forbid
// that. The option wins over the settings of the user.
//
// A command that is not empty is set as the status line command. Claude Code runs it after each
// answer and hands it a JSON with the session on stdin. That JSON is where the program shows the
// limits of the plan, so the command is the runner itself, which keeps the JSON in a file.
// command is a shell line.
//
// A turn file that is not empty sets the hooks of the end of a turn, see TurnReporter.
func claudeSettings(command, turnFile string, chars int) (string, error) {
	settings := map[string]any{"attribution": map[string]any{"commit": "", "pr": ""}}
	if chars > 0 {
		settings["bashOutputMaxChars"] = chars
	}
	if command != "" {
		settings["statusLine"] = map[string]any{"type": "command", "command": command}
	}
	if turnFile != "" {
		hook := []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": turnHook(turnFile)}}}}
		settings["hooks"] = map[string]any{"Stop": hook, "StopFailure": hook}
	}
	b, err := json.Marshal(settings)
	return string(b), err
}

// DetectUsageLimit reads the tail of the output.
func (Claude) DetectUsageLimit(tail []byte, now time.Time) UsageLimit {
	return DetectUsageLimit(tail, now)
}

// VerifiedVersion is the Claude Code version the screens and options were observed with.
func (Claude) VerifiedVersion() string { return "2.1.354" }

// TelemetryEnv makes Claude Code send log records to the endpoint, among them
// one per request to the model API and one per used skill. Metrics and traces
// stay off, and so do the prompts, which Claude Code leaves out unless asked.
// The details of tools are on, because without them a skill of the user or of a
// plugin is named only "custom_skill". The receiver of the runner drops the
// commands and the tool input that come with them.
func (Claude) TelemetryEnv(endpoint string) []string {
	return []string{
		"CLAUDE_CODE_ENABLE_TELEMETRY=1",
		"OTEL_LOGS_EXPORTER=otlp",
		"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL=http/protobuf",
		"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT=" + endpoint,
		"OTEL_LOGS_EXPORT_INTERVAL=1000",
		"OTEL_METRICS_EXPORTER=none",
		"OTEL_TRACES_EXPORTER=none",
		"OTEL_LOG_TOOL_DETAILS=1",
	}
}
