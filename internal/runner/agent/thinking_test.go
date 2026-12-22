// SPDX-License-Identifier: Elastic-2.0

package agent_test

import (
	"slices"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

const codexResumeID = "019b4f2c-7a3e-7d10-8a55-3f0c9d2e1b64"

// TestThinkingLevelReachesTheProgram checks the switch of every adapter that has one.
func TestThinkingLevelReachesTheProgram(t *testing.T) {
	t.Parallel()
	const sessionID = "6e0c7b8a-0e7c-4a88-9a0d-0c3c1d6f5a11"
	tests := []struct {
		name  string
		build func(level string) (agent.Command, error)
		// switchArgs is what the level adds.
		switchArgs func(level string) []string
	}{
		{
			"claude", func(l string) (agent.Command, error) {
				return agent.Claude{Binary: "claude"}.Command(agent.Spec{Model: "opus", Thinking: l, SessionID: sessionID})
			},
			func(l string) []string { return []string{"--effort", l} },
		},
		{
			"antigravity headless", func(l string) (agent.Command, error) {
				return agent.Antigravity{Binary: "agy"}.HeadlessCommand(agent.Spec{Model: "m", Thinking: l})
			},
			func(l string) []string { return []string{"--effort", l} },
		},
		{
			"antigravity terminal", func(l string) (agent.Command, error) {
				return agent.Antigravity{Binary: "agy"}.Command(agent.Spec{Model: "m", Thinking: l})
			},
			func(l string) []string { return []string{"--effort", l} },
		},
		{
			"codex exec", func(l string) (agent.Command, error) {
				return agent.Codex{Binary: "codex"}.HeadlessCommand(agent.Spec{Model: "gpt-5.5", Thinking: l})
			},
			func(l string) []string { return []string{"-c", "model_reasoning_effort=" + l} },
		},
		{
			"codex exec resume", func(l string) (agent.Command, error) {
				return agent.Codex{Binary: "codex"}.HeadlessCommand(agent.Spec{Model: "gpt-5.5", Thinking: l, Resume: true, AgentSessionID: codexResumeID})
			},
			func(l string) []string { return []string{"-c", "model_reasoning_effort=" + l} },
		},
		{
			"codex terminal", func(l string) (agent.Command, error) {
				return agent.Codex{Binary: "codex"}.Command(agent.Spec{Model: "gpt-5.5", Thinking: l})
			},
			func(l string) []string { return []string{"-c", "model_reasoning_effort=" + l} },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for _, level := range []string{"low", "medium", "high"} {
				cmd, err := tt.build(level)
				if err != nil {
					t.Fatal(err)
				}
				if !containsRun(cmd.Args, tt.switchArgs(level)) {
					t.Errorf("level %s: args = %v, want %v in them", level, cmd.Args, tt.switchArgs(level))
				}
			}
			cmd, err := tt.build("")
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range cmd.Args {
				if a == "--effort" || a == "-c" {
					t.Errorf("the default level passes %q: %v", a, cmd.Args)
				}
			}
		})
	}
}

func TestOpenCodePassesNoThinkingLevel(t *testing.T) {
	t.Parallel()
	with, err := agent.OpenCode{Binary: "opencode"}.Command(agent.Spec{Model: "fake/m1", Thinking: "high"})
	if err != nil {
		t.Fatal(err)
	}
	without, err := agent.OpenCode{Binary: "opencode"}.Command(agent.Spec{Model: "fake/m1"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(with.Args, without.Args) {
		t.Errorf("args with a level = %v, without = %v", with.Args, without.Args)
	}
}

// containsRun reports whether want is a run of consecutive items of args.
func containsRun(args, want []string) bool {
	for i := 0; i+len(want) <= len(args); i++ {
		if slices.Equal(args[i:i+len(want)], want) {
			return true
		}
	}
	return false
}
