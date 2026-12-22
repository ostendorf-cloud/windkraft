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

// Antigravity starts the Antigravity CLI, the program `agy`, headless with
// `agy -p --output-format stream-json`.
//
// The options and the events were observed with agy 1.6.1. The run has full
// rights, like Codex: `--dangerously-skip-permissions`. The owner chose this over
// allow rules because tests showed that a narrow allow list does not hold (with
// `command(git)` allowed, `git --version | head -1` was still refused, and the
// first refusal ended the run with exit code 0 and `status: SUCCESS`), and that the
// rules could not reach the run folder of the brief and the result file. A refused
// action still fails the run: the result names it in `denied_actions`.
//
// Open: the usage limit is not recorded, so the adapter detects none (record the
// fixture headless-quota-end), and a run on a Linux host is not proven yet. The
// recordings of a signed-in run were made by hand on macOS.
// The report page docs/04.reference/9.agent-programs.md lists what is open.
//
// Command and Startup describe the interactive session of the terminal. The
// Adapter interface asks for them and the runner no longer uses them for agy.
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

// Resumable is false: agy picks the conversation ID itself, so the runner cannot
// hand it one. It resumes through Headless.ResumeWith with the ID of the result line.
func (Antigravity) Resumable() bool { return false }

// EnvVars are the variables of Antigravity.
func (Antigravity) EnvVars() []string { return []string{"GEMINI_*", "GOOGLE_API_KEY", "AGY_*"} }

// VerifiedVersion is the agy version the options and the sign-in screen were observed with.
func (Antigravity) VerifiedVersion() string { return "1.6.1" }

// ProgramPath is the program of the adapter.
func (a Antigravity) ProgramPath() string { return a.Binary }

// ResumeWith accepts the ID agy reported as `conversation_id`.
func (Antigravity) ResumeWith(id string) bool { return sessionIDPattern.MatchString(id) }

// antigravitySettings is the value of --settings. useG1Credits false keeps the run
// on the subscription and never spends credits.
type antigravitySettings struct {
	UseG1Credits bool `json:"useG1Credits"`
}

// HeadlessCommand builds `agy -p` with the stream as JSON lines, full rights and no
// shared background server (it would keep the environment of the first run). `-p` takes its prompt from the
// next argument (1.6.1), so the prompt is glued to it as `-p=<Prompt>` and comes
// last: the form `-p ... -- <Prompt>` exits 2. With Spec.Resume it adds
// `--conversation <id>`. --add-dir is passed on a resume as well.
func (a Antigravity) HeadlessCommand(spec Spec) (Command, error) {
	settings, err := json.Marshal(antigravitySettings{})
	if err != nil {
		return Command{}, err
	}
	args := []string{"--output-format", "stream-json", "--no-server", "--dangerously-skip-permissions"}
	args = append(args, modelArgs(spec.Model)...)
	args = append(args, effortArgs(spec.Thinking)...)
	for _, dir := range spec.AddDirs {
		args = append(args, "--add-dir", dir)
	}
	args = append(args, "--settings", string(settings))
	if spec.Resume {
		if !a.ResumeWith(spec.AgentSessionID) {
			return Command{}, fmt.Errorf("the session ID %q cannot resume an Antigravity conversation", spec.AgentSessionID)
		}
		args = append(args, "--conversation", spec.AgentSessionID)
	}
	args = append(args, "-p="+Prompt)
	return Command{Path: a.Binary, Args: args}, nil
}

// antigravityEvent is one line of the stream: the fields the runner reads.
type antigravityEvent struct {
	Event  string `json:"event"`
	Result *struct {
		ConversationID string `json:"conversation_id"`
		Status         string `json:"status"`
		Error          string `json:"error"`
		FinishedReason string `json:"finished_reason"`
		Usage          *struct {
			InputTokens     int64 `json:"input_tokens"`
			OutputTokens    int64 `json:"output_tokens"`
			CacheReadTokens int64 `json:"cache_read_tokens"`
		} `json:"usage"`
		DeniedActions []struct {
			Action      string `json:"action"`
			DisplayName string `json:"display_name"`
		} `json:"denied_actions"`
	} `json:"result"`
}

// ReadEvent reads one line of the stream. Only the `result` event says anything:
//
//   - It ends the run (Final) and gives the conversation ID.
//   - status ERROR is a failure with the error text. Signed out, that is "authentication
//     failed or timed out", and agy does not exit: the runner ends it after the settle time.
//   - A non-empty denied_actions is a failure that names each action, even with status
//     SUCCESS: the first refusal ended a run with exit code 0 and no work.
//   - The usage is a total of the whole conversation (a resume of 15570 input tokens
//     reported 18010), so it is marked UsageTotal and the runner reports the difference.
//     The cache reads are not part of the input tokens. thinking_tokens are not read: the
//     output tokens count them. A usage with only zeros (signed out) gives none.
//
// Every other event, step_update included, and every line that is no JSON is no event.
func (Antigravity) ReadEvent(line []byte, now time.Time) Event {
	var e antigravityEvent
	if json.Unmarshal(line, &e) != nil || e.Event != "result" || e.Result == nil {
		return Event{}
	}
	r := e.Result
	ev := Event{Final: true, SessionID: r.ConversationID}
	if u := r.Usage; u != nil {
		in, out, cache := max(u.InputTokens, 0), max(u.OutputTokens, 0), max(u.CacheReadTokens, 0)
		if in+out+cache > 0 {
			ev.UsageTotal = true
			ev.Usage = []usage.Event{{
				RequestID:       "antigravity-" + strconv.FormatInt(now.UnixNano(), 10),
				InputTokens:     in,
				OutputTokens:    out,
				CacheReadTokens: cache,
				OccurredAt:      now,
			}}
		}
	}
	switch {
	case r.Status == "ERROR":
		msg := strings.TrimSpace(r.Error)
		if msg == "" {
			msg = "(" + strings.TrimSpace(r.FinishedReason) + ")"
			if r.FinishedReason == "" {
				msg = "no reason given"
			}
		}
		ev.Failure = "the Antigravity run failed: " + msg
	case len(r.DeniedActions) > 0:
		names := make([]string, len(r.DeniedActions))
		for i, d := range r.DeniedActions {
			names[i] = d.Action + " (" + d.DisplayName + ")"
		}
		ev.Failure = "Antigravity denied the action " + strings.Join(names, ", ")
	}
	return ev
}

// Command builds an interactive session that approves every tool call itself, so
// that an unattended run never waits for a person. -i starts the session with the
// prompt and keeps it open; `--no-server` keeps it out of the shared background
// server, which would keep the environment of the first run. The session ID of the spec is not used and Resume
// is ignored.
func (a Antigravity) Command(spec Spec) (Command, error) {
	args := append([]string{"--dangerously-skip-permissions", "--no-server"}, modelArgs(spec.Model)...)
	args = append(args, effortArgs(spec.Thinking)...)
	for _, dir := range spec.AddDirs {
		args = append(args, "--add-dir", dir)
	}
	args = append(args, "-i", Prompt)
	return Command{Path: a.Binary, Args: args}, nil
}

// DetectUsageLimit finds no limit: the limit message of agy is not recorded.
func (Antigravity) DetectUsageLimit([]byte, time.Time) UsageLimit { return UsageLimit{} }

// TelemetryEnv is nil: the runner collects no usage of agy.
func (Antigravity) TelemetryEnv(string) []string { return nil }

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
