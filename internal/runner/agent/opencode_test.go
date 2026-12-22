// SPDX-License-Identifier: Elastic-2.0

package agent_test

import (
	"slices"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

func TestOpenCodeCommand(t *testing.T) {
	t.Parallel()
	o := agent.OpenCode{Binary: "opencode"}
	tests := []struct {
		name string
		spec agent.Spec
		want []string
	}{
		{
			name: "first run",
			spec: agent.Spec{Model: "anthropic/claude-sonnet-4"},
			want: []string{"run", "--standalone", "--auto", "--model", "anthropic/claude-sonnet-4", "--", agent.Prompt},
		},
		{
			name: "read-only directories are not passed",
			spec: agent.Spec{Model: "fake/m1", AddDirs: []string{"/ro"}},
			want: []string{"run", "--standalone", "--auto", "--model", "fake/m1", "--", agent.Prompt},
		},
		{
			name: "the default model passes no --model",
			spec: agent.Spec{},
			want: []string{"run", "--standalone", "--auto", "--", agent.Prompt},
		},
		{
			name: "resume is ignored",
			spec: agent.Spec{Model: "fake/m1", SessionID: "not a uuid", Resume: true},
			want: []string{"run", "--standalone", "--auto", "--model", "fake/m1", "--", agent.Prompt},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := o.Command(tt.spec)
			if err != nil {
				t.Fatal(err)
			}
			if got.Path != "opencode" || !slices.Equal(got.Args, tt.want) {
				t.Fatalf("got %s %q, want %q", got.Path, got.Args, tt.want)
			}
		})
	}
}

func TestOpenCodeIsNotResumableAndHasNoUsage(t *testing.T) {
	t.Parallel()
	o := agent.OpenCode{}
	if o.Resumable() {
		t.Error("OpenCode must not be resumable")
	}
	if got := o.TelemetryEnv("http://127.0.0.1:4318/x"); got != nil {
		t.Errorf("TelemetryEnv = %v, want nil", got)
	}
	if got := o.DetectUsageLimit([]byte("usage limit reached"), time.Now()); got.Hit {
		t.Errorf("DetectUsageLimit = %+v, want no hit", got)
	}
	if o.Type() != "opencode" {
		t.Errorf("Type = %s", o.Type())
	}
}

func TestOpenCodeStartup(t *testing.T) {
	t.Parallel()
	// The output of `opencode run` 2.6.6: the agent and the model of the message come first.
	tests := []struct {
		name    string
		screen  string
		working bool
		blocked string
	}{
		{"nothing yet", "", false, ""},
		{"working", "\x1b[0m\r\n> build · m1\r\n", true, ""},
		{"retrying after an error", "\r\n> build · m1\r\n\r\n! \r\nretrying (attempt 2): fake server\r\n", true, ""},
		{"unknown y/n prompt", "Overwrite the file? (y/n)", false, "Overwrite the file? (y/n)"},
		{"prompt after the header", "> build · m1\r\nAllow this? (y/n)", false, "> build · m1"},
		{"ordinary output", "installing\r\n", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := agent.OpenCode{}.Startup([]byte(tt.screen))
			if got.Working != tt.working || got.Blocked != tt.blocked || got.Dialog != "" {
				t.Fatalf("got %+v", got)
			}
		})
	}
}
