// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func TestAgentEnvKeepsTheEnvironmentWithoutUsageCollection(t *testing.T) {
	t.Parallel()
	base := []string{"PATH=/bin", "OTEL_SERVICE_NAME=mine", "CLAUDE_CODE_ENABLE_TELEMETRY=1", "WINDKRAFT_RUNNER_TOKEN=secret", "TERM=dumb"}
	env := agentEnv(base, workspace.Prepared{BriefFile: "/b", ResultFile: "/r"}, "", "")
	for _, want := range []string{"PATH=/bin", "OTEL_SERVICE_NAME=mine", "CLAUDE_CODE_ENABLE_TELEMETRY=1", "TERM=xterm-256color", "WINDKRAFT_BRIEF_FILE=/b"} {
		if !slices.Contains(env, want) {
			t.Errorf("%q is missing from %v", want, env)
		}
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, "WINDKRAFT_RUNNER_") {
			t.Errorf("%q reached the agent", kv)
		}
	}
}

func TestAgentEnvReplacesTheTelemetrySettingsWithUsageCollection(t *testing.T) {
	t.Parallel()
	base := []string{
		"PATH=/bin", "OTEL_SERVICE_NAME=mine", "OTEL_EXPORTER_OTLP_ENDPOINT=https://collector.example", "OTEL_LOG_USER_PROMPTS=1",
		"OTEL_LOG_TOOL_DETAILS=1", "CLAUDE_CODE_ENABLE_TELEMETRY=0", "HOME=/home/x",
	}
	env := agentEnv(base, workspace.Prepared{BriefFile: "/b", ResultFile: "/r"}, "", "", agent.Claude{}.TelemetryEnv("http://127.0.0.1:1/t/v1/logs")...)
	for _, kv := range env {
		for _, gone := range []string{"OTEL_SERVICE_NAME", "OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_LOG_USER_PROMPTS", "OTEL_LOG_TOOL_DETAILS", "CLAUDE_CODE_ENABLE_TELEMETRY=0"} {
			if strings.HasPrefix(kv, gone) {
				t.Errorf("%q was inherited", kv)
			}
		}
	}
	for _, want := range []string{"PATH=/bin", "HOME=/home/x", "CLAUDE_CODE_ENABLE_TELEMETRY=1", "OTEL_LOGS_EXPORTER=otlp", "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT=http://127.0.0.1:1/t/v1/logs"} {
		if !slices.Contains(env, want) {
			t.Errorf("%q is missing from %v", want, env)
		}
	}
}
