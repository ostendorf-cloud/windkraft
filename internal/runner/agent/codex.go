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
// Open: the event of a usage limit is not recorded yet, so the adapter detects
// none (record the fixture headless-quota-end on a signed-in host). The
// events of a signed-in run are read as the documentation of `codex exec --json`
// shows them, until the fixtures headless-run and headless-resume are recorded.
//
// Command and Startup describe the interactive session of the terminal. The
// Adapter interface asks for them and the runner no longer uses them for Codex.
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

// Resumable is false: Codex picks the session ID itself, so the runner cannot
// hand it one. It resumes through Headless.ResumeWith with the ID of the stream.
func (Codex) Resumable() bool { return false }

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
	args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	if spec.Resume {
		args = append(args, spec.AgentSessionID)
	}
	args = append(args, "--", Prompt)
	return Command{Path: c.Binary, Args: args}, nil
}

// codexEvent is one line of `codex exec --json`: the fields the runner reads.
type codexEvent struct {
	Type     string `json:"type"`
	ThreadID string `json:"thread_id"`
	Usage    *struct {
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
//   - turn.failed ends the turn with a failure and its message.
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
		msg := "the Codex turn failed"
		if e.Error != nil && strings.TrimSpace(e.Error.Message) != "" {
			msg += ": " + strings.TrimSpace(e.Error.Message)
		}
		return Event{Final: true, Failure: msg}
	}
	return Event{}
}

// Command builds an interactive session of the terminal without approvals and without the
// sandbox, so that an unattended run never waits for a person. --no-daemon
// keeps the session out of the shared background server: that server would keep
// the environment of the first run. `--` ends the options so that the prompt is
// never read as a value. The session ID of the spec is not used and Resume is ignored.
func (c Codex) Command(spec Spec) (Command, error) {
	args := append([]string{"--no-daemon"}, modelArgs(spec.Model)...)
	args = append(args, reasoningArgs(spec.Thinking)...)
	for _, dir := range spec.AddDirs {
		args = append(args, "--add-dir", dir)
	}
	args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	args = append(args, "--", Prompt)
	return Command{Path: c.Binary, Args: args}, nil
}

// DetectUsageLimit finds no limit: the limit screens of Codex are not known.
func (Codex) DetectUsageLimit([]byte, time.Time) UsageLimit { return UsageLimit{} }

// VerifiedVersion is the Codex version the screens and options were observed with.
func (Codex) VerifiedVersion() string { return "0.179.0" }

// ProgramPath is the program of the adapter.
func (c Codex) ProgramPath() string { return c.Binary }

// TelemetryEnv is nil: Codex has no OTLP export, the usage comes from the event stream.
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
