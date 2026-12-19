// SPDX-License-Identifier: Elastic-2.0

// Package agent holds the adapters for the agent programs a runner starts.
package agent

import (
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// Environment variables the agent finds in its environment.
const (
	EnvBriefFile  = "WINDKRAFT_BRIEF_FILE"
	EnvResultFile = "WINDKRAFT_RESULT_FILE"
)

// EnvTelemetryPrefixes name the variables of the agent that carry telemetry
// settings. The runner removes them from the environment it hands on when it
// collects usage, so the settings of the host never mix with its own.
var EnvTelemetryPrefixes = []string{"OTEL_", "CLAUDE_CODE_ENABLE_TELEMETRY"}

// Spec describes one start of an agent.
type Spec struct {
	// Model is the model name of the profile.
	Model string
	// Arguments are the extra arguments of the profile.
	Arguments []string
	// SessionID is the session ID the agent program uses. It is a UUID.
	SessionID string
	// Resume continues the session instead of creating it.
	Resume bool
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

// Adapter knows how to start one agent program and how to read its output.
type Adapter interface {
	// Type is the agent type of the contract.
	Type() gen.AgentType
	// Probe checks that the program is present. The error text is a problem of the hello.
	Probe() error
	// Command builds the command of a start. The prompt tells the agent to read the brief and write the result.
	Command(spec Spec) (Command, error)
	// DetectUsageLimit reads the tail of the terminal output.
	DetectUsageLimit(tail []byte, now time.Time) UsageLimit
	// TelemetryEnv returns the environment that makes the agent export the
	// usage of its requests as OTLP logs to the endpoint. It returns nil for an
	// agent that has no such export.
	TelemetryEnv(endpoint string) []string
	// Startup reads the output since the last answer and tells whether the session works, shows a known dialog or waits at an unknown prompt.
	Startup(screen []byte) Startup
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
