// SPDX-License-Identifier: Elastic-2.0

// Package agent holds the adapters for the agent programs a runner starts.
package agent

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
)

// Environment variables the agent finds in its environment.
const (
	EnvBriefFile  = "WINDKRAFT_BRIEF_FILE"
	EnvResultFile = "WINDKRAFT_RESULT_FILE"
	// EnvReadonlyDir names the directory of the read-only copies of other repositories.
	EnvReadonlyDir = "WINDKRAFT_READONLY_DIR"
	// EnvServerURL is the base URL of the server, set when the run has a read
	// token. The API is at this URL plus /v1.
	EnvServerURL = "WINDKRAFT_SERVER_URL"
	// EnvServer holds the same value under the name the windkraft command reads,
	// so the command works in a run without a flag.
	EnvServer = "WINDKRAFT_SERVER"
	// EnvToken is the read-only token of the run for the API of the server. It
	// is set only when the runner allows read access for the run.
	EnvToken = "WINDKRAFT_TOKEN"
	// EnvTokenFile names a token file the windkraft command reads before it reads
	// EnvToken. The runner never passes it on, so the command cannot pick up a
	// personal token in place of the token of the run.
	EnvTokenFile = "WINDKRAFT_TOKEN_FILE"
	// EnvContext names a context of the config file of the windkraft command. The
	// runner never passes it on.
	EnvContext = "WINDKRAFT_CONTEXT"
	// EnvNoConfig makes the windkraft command ignore its config directory. The
	// runner always sets it: the contexts and token files there belong to the
	// person who runs the host, and a run without read access would use them.
	EnvNoConfig = "WINDKRAFT_NO_CONFIG"
	// EnvRunMarker carries the ID of the run to every process the agent starts, so the runner
	// finds them again at the end of the run, also outside the process group of the agent. The
	// name stays outside WINDKRAFT_RUNNER_, which config.ChildEnv strips, and outside
	// WINDKRAFT_, which test helpers such as testutil.Main clear in their own process, so the
	// children of a test suite would lose it. The value is no secret.
	EnvRunMarker = "WK_RUN_ID"
	// EnvAgyNoUpdate keeps agy at its installed version: without it the program replaces its
	// own file with a newer release in the background. The runner sets it to AgyNoUpdateValue
	// for every agent session and for its own calls of agy.
	EnvAgyNoUpdate = "AGY_CLI_DISABLE_AUTO_UPDATE"
	// AgyNoUpdateValue is the only value agy accepts for EnvAgyNoUpdate: "1" does not work.
	AgyNoUpdateValue = "true"
	// EnvClaudeNoUpdate keeps Claude Code at its installed version where it was installed with
	// the installer of Anthropic, which updates itself. The package of apt does not. The runner
	// sets it to ClaudeNoUpdateValue for every agent session and for its own calls.
	EnvClaudeNoUpdate = "DISABLE_AUTOUPDATER"
	// ClaudeNoUpdateValue turns the self-update off.
	ClaudeNoUpdateValue = "1"
)

// EnvTelemetryPrefixes name the variables of the agent that carry telemetry
// settings. The runner removes them from the environment it hands on when it
// collects usage, so the settings of the host never mix with its own.
var EnvTelemetryPrefixes = []string{"OTEL_", "CLAUDE_CODE_ENABLE_TELEMETRY"}

// Spec describes one start of an agent.
type Spec struct {
	CommandOutputChars int
	// Model is the model name of the choice. Empty is the default of the program,
	// and the adapter passes no --model then.
	Model string
	// Thinking is the thinking level of the choice: low, medium or high. Empty is
	// the default of the program, and the adapter passes no level then.
	Thinking string
	// SessionID is the session ID the agent program uses. It is a UUID.
	SessionID string
	// Resume continues the session instead of creating it.
	Resume bool
	// AddDirs are directories the agent may read besides its working directory.
	AddDirs []string
	// AgentSessionID is the session ID an agent chose itself, as an earlier run
	// reported it. It is set only for an agent that picks its own ID.
	AgentSessionID string
	// Message is the prompt of a start in place of the usual one, when it is not empty.
	Message string
}

// Command is a program and its arguments. Never a shell line.
type Command struct {
	Path string
	Args []string
}

// UsageLimit is the verdict of a usage limit detection.
type UsageLimit struct {
	// Hit is true when the output shows that the agent stopped at a usage limit.
	Hit bool
	// Until is the reset time when the output names it.
	Until *time.Time
}

// Adapter knows one agent program. How the runner runs it, the adapter says by
// implementing Headless or Terminal. One with both runs headless.
type Adapter interface {
	// Type is the agent type of the contract.
	Type() gen.AgentType
	// Program is the name or path of the program, which the checks of the host and the box start.
	Program() string
	// Probe checks that the program is present. The error text is a problem of the hello.
	Probe() error
	// EnvVars names the variables of the environment of the runner this program
	// reads, its login above all. A name that ends in * is a prefix. No other
	// program gets them.
	EnvVars() []string
	// TelemetryEnv returns the environment that makes the agent export the
	// usage of its requests as OTLP logs to the endpoint. It returns nil for an
	// agent that has no such export.
	TelemetryEnv(endpoint string) []string
	// Limits returns the limits of the account the program is signed in with: the five hour
	// window, the week and the limit of a model. It reads them from the program itself and
	// guesses none. A limit the program does not show has a reason instead of a value.
	Limits(ctx context.Context) []Limit
}

// Versioned is implemented by an adapter that knows the version of its program
// its screens and options were verified with.
type Versioned interface {
	// VerifiedVersion is the version the adapter was verified with.
	VerifiedVersion() string
}

// Event is what an adapter reads from one line of the event stream of a
// headless agent. The zero value is a line that says nothing.
type Event struct {
	// SessionID is the session ID the agent chose, when the line names it.
	SessionID string
	// Usage holds the requests the line reports. A request without a model gets
	// the model of the start.
	Usage []usage.Event
	// Final is true when the line ends the work of the agent: the turn is over.
	Final bool
	// Failure is why the run cannot succeed, for example a missing sign-in or a
	// denied tool. The run fails at once with this text.
	Failure string
	// UsageTotal is true when Usage holds the totals of the whole agent session and
	// not the tokens of one turn. The runner then reports the difference to the totals
	// it kept from the earlier runs of the session.
	UsageTotal bool
	// UsageLimit is set when the line shows that the agent stopped at a usage limit.
	UsageLimit UsageLimit
	// CommandStarted is set when the line starts a command of the agent, CommandEnded holds the
	// ID of one that ended.
	CommandStarted   *OpenCommand
	CommandEnded     string
	CommandBytes     *int64
	CommandTruncated bool
	CommandSucceeded bool
}

// Headless is implemented by an adapter whose agent runs without a terminal:
// the runner starts it with closed standard input and pipes, and reads its event
// stream instead of a screen. Such an agent never meets a start-up screen. It
// is one of the two ways to run an agent, the other is Terminal.
type Headless interface {
	// HeadlessCommand builds the command of a start. The prompt tells the agent to
	// read the brief and write the result. With Spec.Resume it continues the session
	// Spec.AgentSessionID.
	HeadlessCommand(spec Spec) (Command, error)
	// ReadEvent reads one line of standard output. A line that is no event gives the zero Event.
	ReadEvent(line []byte, now time.Time) Event
	// ResumeWith is true when the adapter resumes with the ID it read from its own
	// stream. The runner passes only such an ID back.
	ResumeWith(id string) bool
}

// Terminal is implemented by an adapter whose agent runs in a pseudo terminal: the
// runner reads its screen and answers the known start-up dialogs.
type Terminal interface {
	// Command builds the command of a start. The prompt tells the agent to read the brief and write the result.
	Command(spec Spec) (Command, error)
	// Resumable tells that the agent continues a session with the session ID the
	// runner chose. An agent that is not resumable starts a fresh session in every run.
	Resumable() bool
	// Startup reads the output since the last answer and tells whether the session works, shows a known dialog or waits at an unknown prompt.
	Startup(screen []byte) Startup
	// DetectUsageLimit reads the tail of the terminal output.
	DetectUsageLimit(tail []byte, now time.Time) UsageLimit
}

// KeyStep is a write to the terminal of the agent, then a pause.
type KeyStep struct {
	Keys  []byte
	Pause time.Duration
}

// Startup is what an adapter reads from the screen of an agent that starts.
type Startup struct {
	// Working is true once the session shows it works: no dialog follows.
	Working bool
	// Dialog names a known start-up dialog on the screen. Keys answers it.
	Dialog string
	Keys   []KeyStep
	// Blocked is the first line of a prompt that waits for input and is not known.
	Blocked string
}

// WarningPrefix starts a line of the problems of a runner that is a warning and no failure.
const WarningPrefix = "warning: "

// versionNumber finds the first dotted number in the output of a program.
var versionNumber = regexp.MustCompile(`\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?`)

// waitDelay is how long os/exec waits for the output of a program that has ended or was killed. A
// child of the program can hold the output open.
const waitDelay = 5 * time.Second

// VersionWarning asks the program of an adapter for its version and returns a
// warning when it differs from the verified one. It returns the empty text when
// the versions match, the adapter does not name a version or the program does
// not answer: a missing answer is not a reason to warn about the version.
func VersionWarning(ctx context.Context, a Adapter) string {
	v, ok := a.(Versioned)
	if !ok {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, a.Program(), "--version") //nolint:gosec // The program is the one of the adapter.
	cmd.WaitDelay = waitDelay
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return versionMessage(string(a.Type()), v.VerifiedVersion(), string(out))
}

// versionMessage compares the output of `--version` with the verified version.
func versionMessage(name, verified, output string) string {
	found := versionNumber.FindString(output)
	if found == "" || found == verified {
		return ""
	}
	return fmt.Sprintf("%s%s is version %s, windkraft was verified with %s", WarningPrefix, name, found, verified)
}

// effortArgs is the option that sets the thinking level of Claude Code and
// Antigravity, or nothing for the default of the program. Both take the levels
// of the contract under their own names.
func effortArgs(level string) []string {
	if level == "" {
		return nil
	}
	return []string{"--effort", level}
}

// reasoningArgs is the option that sets the thinking level of Codex, or nothing
// for the default of the program. Codex 0.179.0 has no flag of its own: `codex
// exec --help` names the config key model_reasoning_effort, and -c sets it.
func reasoningArgs(level string) []string {
	if level == "" {
		return nil
	}
	return []string{"-c", "model_reasoning_effort=" + level}
}

// modelArgs is the option that selects the model, or nothing for the default of
// the program.
func modelArgs(model string) []string {
	if model == "" {
		return nil
	}
	return []string{"--model", model}
}
