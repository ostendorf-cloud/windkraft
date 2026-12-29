// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// claudeAllow is what a runner without extra names and without usage collection hands Claude Code.
var claudeAllow = envAllow{own: agent.Claude{}.EnvVars()}

func TestAgentEnvKeepsOnlyAllowedVariables(t *testing.T) {
	t.Parallel()
	passes := []string{
		"PATH=/bin", "HOME=/home/x", "USER=x", "LC_ALL=C", "XDG_CONFIG_HOME=/c", "https_proxy=http://proxy", "SSL_CERT_FILE=/ca",
		"MISE_DATA_DIR=/mise", "GIT_CONFIG_GLOBAL=/g", "SSH_AUTH_SOCK=/sock", "GH_CONFIG_DIR=/gh", "ANTHROPIC_API_KEY=a", "CLAUDE_CONFIG_DIR=/claude",
		"DATABASE_URL=named",
	}
	stays := []string{
		"MISE_GITHUB_TOKEN=m", "GITHUB_TOKEN=g", "GH_TOKEN=g", "OPENAI_API_KEY=o", "CODEX_HOME=/codex", "GEMINI_API_KEY=g",
		"SOMETHING_ELSE=1", "GOPATH=/go", "DATABASE_URL_2=not-named",
	}
	allow := envAllow{own: agent.Claude{}.EnvVars(), extra: []string{"DATABASE_URL"}}
	env := agentEnv(append(slices.Clone(passes), stays...), allow, workspace.Prepared{}, "", "", uuid.Nil)
	for _, want := range passes {
		if !slices.Contains(env, want) {
			t.Errorf("%q did not reach the agent", want)
		}
	}
	for _, gone := range stays {
		if slices.Contains(env, gone) {
			t.Errorf("%q reached the agent", gone)
		}
	}
}

func TestEveryProgramGetsItsOwnLoginOnly(t *testing.T) {
	t.Parallel()
	base := []string{"ANTHROPIC_API_KEY=1", "OPENAI_API_KEY=2", "CODEX_HOME=3", "GEMINI_API_KEY=4", "GOOGLE_API_KEY=5", "AGY_HOME=6", "OPENCODE_CONFIG=7", "OTEL_SERVICE_NAME=8"}
	for _, c := range []struct {
		program agent.Adapter
		want    []string
	}{
		{agent.Claude{}, []string{"ANTHROPIC_API_KEY=1", "OTEL_SERVICE_NAME=8"}},
		{agent.Codex{}, []string{"OPENAI_API_KEY=2", "CODEX_HOME=3"}},
		{agent.Antigravity{}, []string{"GEMINI_API_KEY=4", "GOOGLE_API_KEY=5", "AGY_HOME=6"}},
		{agent.OpenCode{}, []string{"OPENCODE_CONFIG=7"}},
	} {
		got := statusEnv(base, envAllow{own: c.program.EnvVars()})
		if want := slices.Concat(c.want, []string{"TERM=xterm-256color"}); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", c.program.Type(), got, want)
		}
	}
}

// The status and sign-in calls of agy use this environment and must not update it.
func TestStatusEnvKeepsAgyFromUpdatingItself(t *testing.T) {
	t.Parallel()
	entry := agent.EnvAgyNoUpdate + "=" + agent.AgyNoUpdateValue
	if got := statusEnv([]string{entry}, claudeAllow); !slices.Contains(got, entry) {
		t.Errorf("%q is missing from %v", entry, got)
	}
}

func TestWithheldNamesTheVariablesNoAgentGets(t *testing.T) {
	t.Parallel()
	r := newWithoutBox(t, Options{Adapters: []agent.Adapter{agent.Claude{}, agent.Codex{}}, AgentEnv: []string{"NAMED"}})
	got := r.withheld([]string{"PATH=/bin", "ANTHROPIC_API_KEY=1", "OPENAI_API_KEY=2", "NAMED=3", "AGY_CLI_DISABLE_AUTO_UPDATE=true", "DISABLE_AUTOUPDATER=1", "GOPATH=/go", "MISE_GITHUB_TOKEN=4", "WINDKRAFT_RUNNER_TOKEN=5"})
	if want := []string{"GOPATH", "MISE_GITHUB_TOKEN"}; !slices.Equal(got, want) {
		t.Errorf("withheld = %v, want %v", got, want)
	}
}

func TestAgentEnvKeepsTheEnvironmentWithoutUsageCollection(t *testing.T) {
	t.Parallel()
	base := []string{"PATH=/bin", "OTEL_SERVICE_NAME=mine", "CLAUDE_CODE_ENABLE_TELEMETRY=1", "WINDKRAFT_RUNNER_TOKEN=secret", "TERM=dumb"}
	env := agentEnv(base, claudeAllow, workspace.Prepared{BriefFile: "/b", ResultFile: "/r"}, "", "", uuid.Nil)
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
		"OTEL_LOG_TOOL_DETAILS=0", "CLAUDE_CODE_ENABLE_TELEMETRY=0", "HOME=/home/x",
	}
	env := agentEnv(base, claudeAllow, workspace.Prepared{BriefFile: "/b", ResultFile: "/r"}, "", "", uuid.Nil, agent.Claude{}.TelemetryEnv("http://127.0.0.1:1/t/v1/logs")...)
	for _, kv := range env {
		for _, gone := range []string{"OTEL_SERVICE_NAME", "OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_LOG_USER_PROMPTS", "OTEL_LOG_TOOL_DETAILS=0", "CLAUDE_CODE_ENABLE_TELEMETRY=0"} {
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

func TestAgentEnvHoldsTheMarkerOfTheRunOnce(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	base := []string{"PATH=/bin", "WK_RUN_ID=" + uuid.NewString(), "WINDKRAFT_RUNNER_TOKEN=secret"}
	env := agentEnv(base, claudeAllow, workspace.Prepared{BriefFile: "/b", ResultFile: "/r"}, "", "", id, agent.Claude{}.TelemetryEnv("http://127.0.0.1:1/t/v1/logs")...)
	var got []string
	for _, kv := range env {
		if strings.HasPrefix(kv, agent.EnvRunMarker+"=") {
			got = append(got, kv)
		}
		if strings.HasPrefix(kv, "WINDKRAFT_RUNNER_") {
			t.Errorf("%q reached the agent", kv)
		}
	}
	if len(got) != 1 || got[0] != "WK_RUN_ID="+id.String() {
		t.Errorf("marker entries = %v, want exactly WK_RUN_ID=%s", got, id)
	}
}

func TestAgentEnvKeepsAgyFromUpdatingItself(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		base []string
	}{
		{name: "not set on the host", base: []string{"PATH=/bin"}},
		{name: "another value on the host", base: []string{"PATH=/bin", "AGY_CLI_DISABLE_AUTO_UPDATE=false"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := agentEnv(tt.base, claudeAllow, workspace.Prepared{BriefFile: "/b", ResultFile: "/r"}, "", "", uuid.Nil)
			var got []string
			for _, kv := range env {
				if strings.HasPrefix(kv, agent.EnvAgyNoUpdate+"=") {
					got = append(got, kv)
				}
			}
			if want := []string{"AGY_CLI_DISABLE_AUTO_UPDATE=true"}; !slices.Equal(got, want) {
				t.Errorf("entries = %v, want %v", got, want)
			}
		})
	}
}

// A Claude Code of the installer of Anthropic updates itself without the switch.
func TestAgentEnvKeepsClaudeCodeFromUpdatingItself(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		base []string
	}{
		{name: "not set on the host", base: []string{"PATH=/bin"}},
		{name: "another value on the host", base: []string{"PATH=/bin", "DISABLE_AUTOUPDATER=0"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := agentEnv(tt.base, claudeAllow, workspace.Prepared{BriefFile: "/b", ResultFile: "/r"}, "", "", uuid.Nil)
			var got []string
			for _, kv := range env {
				if strings.HasPrefix(kv, agent.EnvClaudeNoUpdate+"=") {
					got = append(got, kv)
				}
			}
			if want := []string{"DISABLE_AUTOUPDATER=1"}; !slices.Equal(got, want) {
				t.Errorf("entries = %v, want %v", got, want)
			}
		})
	}
}

// The status and sign-in calls of Claude Code use this environment and must not update it.
func TestStatusEnvKeepsClaudeCodeFromUpdatingItself(t *testing.T) {
	t.Parallel()
	entry := agent.EnvClaudeNoUpdate + "=" + agent.ClaudeNoUpdateValue
	if got := statusEnv([]string{entry}, claudeAllow); !slices.Contains(got, entry) {
		t.Errorf("%q is missing from %v", entry, got)
	}
}

func TestAgentEnvNamesTheTemporaryFolderOfTheRunAndNothingElse(t *testing.T) {
	t.Parallel()
	base := []string{"PATH=/bin", "TMPDIR=/inherited", "CLAUDE_CODE_TMPDIR=/inherited"}
	env := agentEnv(base, claudeAllow, workspace.Prepared{BriefFile: "/b", ResultFile: "/r", TempDir: "/work/tmp/1"}, "", "", uuid.Nil)
	var got []string
	for _, kv := range env {
		if strings.HasPrefix(kv, "TMPDIR=") || strings.HasPrefix(kv, "CLAUDE_CODE_TMPDIR=") {
			got = append(got, kv)
		}
	}
	slices.Sort(got)
	want := []string{"CLAUDE_CODE_TMPDIR=/work/tmp/1", "TMPDIR=/work/tmp/1"}
	if !slices.Equal(got, want) {
		t.Errorf("temporary folder entries = %v, want %v", got, want)
	}
}

func TestAnUnreadableLoginOfGhIsSaidOncePerChange(t *testing.T) {
	t.Parallel()
	var log bytes.Buffer
	fail := true
	r := newWithoutBox(t, Options{Logger: slog.New(slog.NewTextHandler(&log, nil)), GitHubToken: func(context.Context) (string, error) {
		if fail {
			return "", errors.New("not logged in")
		}
		return "", nil
	}})
	for _, f := range []bool{true, true, false, true, true} {
		fail = f
		r.secretSet(context.Background(), "")
	}
	if n := strings.Count(log.String(), "the login of gh cannot be read"); n != 2 {
		t.Errorf("warned %d times, want 2:\n%s", n, log.String())
	}
}

func TestAgentEnvKeepsPlaywrightBrowsers(t *testing.T) {
	t.Parallel()
	const name = "PLAYWRIGHT_SKIP_BROWSER_GC"
	for _, tt := range []struct {
		name  string
		base  []string
		allow envAllow
	}{
		{"absent", nil, claudeAllow},
		{"enabled", []string{name + "=1"}, claudeAllow},
		{"allowed conflict", []string{name + "=0"}, envAllow{extra: []string{name}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := agentEnv(tt.base, tt.allow, workspace.Prepared{}, "", "", uuid.Nil)
			var got []string
			for _, entry := range env {
				if strings.HasPrefix(entry, name+"=") {
					got = append(got, entry)
				}
			}
			if !slices.Equal(got, []string{"PLAYWRIGHT_SKIP_BROWSER_GC=1"}) {
				t.Errorf("Playwright assignments = %q, want exactly one %s=1", got, name)
			}
		})
	}
}
