// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/plugins"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
)

// Codex starts the Codex CLI headless with `codex exec --json`.
//
// The options and the events were observed with Codex CLI 0.179.0. A headless
// start has no terminal, so no start-up screen can stop it: the runner closes
// standard input and reads the event stream for the session ID, the token usage
// and the end of the turn. Codex chooses its session ID itself. The runner reads
// it from the stream and resumes with `codex exec resume <id>`.
//
// The events of a signed-in run are recorded on Linux with the bypass option
// (headless-run and headless-resume). A spent quota shows only as the text of
// turn.failed. ReadEvent reads it as UsageLimitReachedError of
// codex-rs/protocol/src/error.rs builds it at the tag rust-v0.179.0. No real
// event of a limit was seen: the fixture headless-quota-end is not recorded.
type Codex struct {
	// Binary is the program name or path.
	Binary string
	// Dir is the login directory of the account. Empty is the default login.
	Dir string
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

// EnvVars are the variables of Codex.
func (Codex) EnvVars() []string { return []string{"OPENAI_*", "CODEX_*"} }

// sessionIDPattern is what a session ID of an agent may look like when the runner
// keeps it: a bounded token that does not start with a dash, never a path or an option.
var sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,127}$`)

// ResumeWith accepts the ID Codex reported as `thread_id`.
func (Codex) ResumeWith(id string) bool { return sessionIDPattern.MatchString(id) }

// HeadlessCommand builds `codex exec --json` without approvals and without the
// sandbox, so that an unattended run never waits for a person. The arguments of
// the profile come before the prompt, and `--` ends the options so that the
// prompt is never read as a value. With Spec.Resume it builds `codex exec
// resume <id>`, which takes no --add-dir (checked with 0.179.0): the session
// keeps the directories it started with.
func (c Codex) HeadlessCommand(spec Spec) (Command, error) {
	args := []string{"exec"}
	if spec.Resume {
		if !c.ResumeWith(spec.AgentSessionID) {
			return Command{}, fmt.Errorf("the session ID %q cannot resume a Codex session", spec.AgentSessionID)
		}
		args = append(args, "resume")
	}
	args = append(args, "--json", "--skip-git-repo-check")
	args = append(args, modelArgs(spec.Model)...)
	// A resumed session has the level it started with: a changed level ends the session.
	args = append(args, reasoningArgs(spec.Thinking)...)
	if !spec.Resume {
		for _, dir := range spec.AddDirs {
			args = append(args, "--add-dir", dir)
		}
	}
	args = append(args, plugins.CodexConfig()...)
	if spec.CommandOutputChars > 0 {
		args = append(args, "-c", fmt.Sprintf("tool_output_token_limit=%d", spec.CommandOutputChars/4))
	}
	args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	if spec.Resume {
		args = append(args, spec.AgentSessionID)
	}
	prompt := Prompt
	if spec.Message != "" {
		prompt = spec.Message
	}
	args = append(args, "--", prompt)
	return Command{Path: c.Binary, Args: args}, nil
}

var omittedBytes = regexp.MustCompile(`\n\.\.\. [0-9]+ bytes omitted \.\.\.\n`)

// codexEvent is one line of `codex exec --json`: the fields the runner reads.
type codexEvent struct {
	Type     string `json:"type"`
	ThreadID string `json:"thread_id"`
	Item     *struct {
		ID       string  `json:"id"`
		Type     string  `json:"type"`
		Command  string  `json:"command"`
		Output   *string `json:"aggregated_output"`
		ExitCode *int    `json:"exit_code"`
		Status   string  `json:"status"`
	} `json:"item"`
	Usage *struct {
		InputTokens       int64 `json:"input_tokens"`
		CachedInputTokens int64 `json:"cached_input_tokens"`
		CacheWriteTokens  int64 `json:"cache_write_input_tokens"`
		OutputTokens      int64 `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// ReadEvent reads one line of the event stream:
//
//   - thread.started gives the session ID (thread_id).
//   - turn.completed ends the turn and reports the tokens of the whole thread, not
//     of the turn (a resume of 17402 input tokens showed 34823, seen with 0.179.0).
//     The event is marked UsageTotal and the runner reports the difference. The
//     model is left empty, the runner fills in the model of the start. Codex counts
//     the cached tokens in its input tokens, the usage of the runner does not.
//     cache_write_input_tokens is the cache creation, taken out of the input tokens
//     as well (it was 0 in every recording, so that is unverified).
//     reasoning_output_tokens is not read: the output tokens count the reasoning,
//     as OpenAI defines them, and adding it would count it twice.
//   - turn.failed ends the turn with a failure and its message. A message that
//     starts with "You’ve hit your usage limit" is a usage limit as well, with
//     the reset time when the message ends with one. The messages about spent
//     credits and a spend cap are none: waiting for a reset does not clear them.
//   - item.started and item.completed of a command_execution name the command
//     that is open.
//
// An `error` event is no failure: Codex prints one for a connection it retries.
// A line that is no JSON object is no event.
func (Codex) ReadEvent(line []byte, now time.Time) Event {
	var e codexEvent
	if json.Unmarshal(line, &e) != nil {
		return Event{}
	}
	switch e.Type {
	case "thread.started":
		return Event{SessionID: e.ThreadID}
	case "item.started", "item.completed":
		if e.Item == nil || e.Item.Type != "command_execution" || e.Item.ID == "" {
			return Event{}
		}
		if e.Type == "item.completed" {
			event := Event{CommandEnded: e.Item.ID, CommandSucceeded: e.Item.ExitCode != nil && *e.Item.ExitCode == 0 && e.Item.Status == "completed"}
			if output := e.Item.Output; output != nil {
				n := int64(len(*output))
				if marker := omittedBytes.FindStringIndex(*output); marker != nil {
					event.CommandTruncated = true
					n -= int64(marker[1] - marker[0])
				}
				event.CommandBytes = &n
			}
			return event
		}
		return Event{CommandStarted: &OpenCommand{ID: e.Item.ID, Line: e.Item.Command}}
	case "turn.completed":
		ev := Event{Final: true}
		if u := e.Usage; u != nil {
			cached, written := max(u.CachedInputTokens, 0), max(u.CacheWriteTokens, 0)
			ev.UsageTotal = true
			ev.Usage = []usage.Event{{
				RequestID:           "codex-" + strconv.FormatInt(now.UnixNano(), 10),
				InputTokens:         max(u.InputTokens-cached-written, 0),
				OutputTokens:        max(u.OutputTokens, 0),
				CacheReadTokens:     cached,
				CacheCreationTokens: written,
				OccurredAt:          now,
			}}
		}
		return ev
	case "turn.failed":
		var text string
		if e.Error != nil {
			text = strings.TrimSpace(e.Error.Message)
		}
		msg := "the Codex turn failed"
		if text != "" {
			msg += ": " + text
		}
		return Event{Final: true, Failure: msg, UsageLimit: codexUsageLimit(text, now)}
	}
	return Event{}
}

var (
	// The curly apostrophe is the one Codex writes.
	codexLimitMessage = regexp.MustCompile(`^You[’']ve hit your usage limit`)
	// "Try again at 3:45 PM." on the same day, "or try again at Jan 5th, 2027 3:45 PM." on another one.
	codexResetTime = regexp.MustCompile(`[Tt]ry again at (?:([A-Z][a-z]{2} \d{1,2})(?:st|nd|rd|th)(, \d{4}) )?(\d{1,2}:\d{2} [AP]M)\.$`)
)

// codexUsageLimit reads the message of a failed turn. Codex writes the reset time
// in the local time of its host, which is the one of now. A time without a date is
// today, also when it has just passed: the server then pauses for a short time,
// while the next day would pause the account for a day.
func codexUsageLimit(message string, now time.Time) UsageLimit {
	if !codexLimitMessage.MatchString(message) {
		return UsageLimit{}
	}
	limit := UsageLimit{Hit: true}
	m := codexResetTime.FindStringSubmatch(message)
	if m == nil {
		return limit
	}
	date := m[1] + m[2]
	if date == "" {
		date = now.Format("Jan 2, 2006")
	}
	if until, err := time.ParseInLocation("Jan 2, 2006 3:04 PM", date+" "+m[3], now.Location()); err == nil {
		limit.Until = &until
	}
	return limit
}

// VerifiedVersion is the Codex version the options and events were observed with.
func (Codex) VerifiedVersion() string { return "0.179.0" }

// TelemetryEnv is nil: Codex has no OTLP export, the usage comes from the event stream.
func (Codex) TelemetryEnv(string) []string { return nil }

// PluginBinary lists the plugins of the current account.
func (c Codex) PluginBinary() string { return c.Binary }
