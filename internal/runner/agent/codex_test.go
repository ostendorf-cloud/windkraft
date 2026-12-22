// SPDX-License-Identifier: Elastic-2.0

package agent_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

func TestCodexCommand(t *testing.T) {
	t.Parallel()
	c := agent.Codex{Binary: "codex"}
	bypass := "--dangerously-bypass-approvals-and-sandbox"
	tests := []struct {
		name string
		spec agent.Spec
		want []string
	}{
		{
			name: "first run",
			spec: agent.Spec{Model: "gpt-5"},
			want: []string{"--no-daemon", "--model", "gpt-5", bypass, "--", agent.Prompt},
		},
		{
			name: "read-only directories",
			spec: agent.Spec{Model: "gpt-5", AddDirs: []string{"/ro", "/ro2"}},
			want: []string{"--no-daemon", "--model", "gpt-5", "--add-dir", "/ro", "--add-dir", "/ro2", bypass, "--", agent.Prompt},
		},
		{
			name: "the default model passes no --model",
			spec: agent.Spec{},
			want: []string{"--no-daemon", bypass, "--", agent.Prompt},
		},
		{
			name: "resume is ignored",
			spec: agent.Spec{Model: "gpt-5", SessionID: "not a uuid", Resume: true},
			want: []string{"--no-daemon", "--model", "gpt-5", bypass, "--", agent.Prompt},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := c.Command(tt.spec)
			if err != nil {
				t.Fatal(err)
			}
			if got.Path != "codex" || !slices.Equal(got.Args, tt.want) {
				t.Fatalf("got %s %q, want %q", got.Path, got.Args, tt.want)
			}
		})
	}
}

func TestCodexIsNotResumableAndHasNoUsage(t *testing.T) {
	t.Parallel()
	c := agent.Codex{}
	if c.Resumable() {
		t.Error("Codex must not be resumable")
	}
	if got := c.TelemetryEnv("http://127.0.0.1:4318/x"); got != nil {
		t.Errorf("TelemetryEnv = %v, want nil", got)
	}
	if got := c.DetectUsageLimit([]byte("usage limit reached, try again at 5pm"), time.Now()); got.Hit {
		t.Errorf("DetectUsageLimit = %+v, want no hit", got)
	}
	if c.Type() != "codex" {
		t.Errorf("Type = %s", c.Type())
	}
}

// The screens are the ones Codex CLI 0.179.0 drew in a pseudo terminal: every run of text is
// placed with "ESC [ row ; column H".
const (
	codexEraseScreen = "\x1b[1;1H\x1b[J\x1b[?2026h"
	codexTrustScreen = codexEraseScreen + "\x1b[2;1H\x1b[1m  Folder access\x1b[3;3H\x1b[22m\x1b[2m/tmp/work       \x1b[5;3H\x1b[22mTrust\x1b[5;9Hthis\x1b[5;14Hfolder?\x1b[5;22HCodex\x1b[5;28Hcan\x1b[5;32Hread,\x1b[5;38Hedit,\x1b[5;44Hand\x1b[5;48Hrun\x1b[5;52Hfiles\x1b[5;58Hhere,\x1b[5;64Hsubject\x1b[5;72Hto\x1b[5;75Hyour\x1b[5;80Hpermission\x1b[5;91Hsettings.\x1b[6;61HContinue\x1b[6;70Honly\x1b[6;75Hif\x1b[6;78Hyou\x1b[6;82Htrust\x1b[6;88Hthese\x1b[6;94Hfiles.\x1b[7;3Hdecision\x1b[7;12Hwill\x1b[7;17Hbe\x1b[7;20Hsaved." +
		"\x1b[9;1H\x1b[7m\x1b[1m› 1. Trust and continue       \x1b[10;3H\x1b[27m\x1b[22m2.\x1b[10;6HBack\x1b[10;11Hto\x1b[10;14HAgent\x1b[10;20HCommand\x1b[10;28HCenter\x1b[12;3H\x1b[1menter\x1b[22m\x1b[2m continue · \x1b[22m\x1b[1mesc\x1b[22m\x1b[2m back · \x1b[22m\x1b[1m^c\x1b[22m\x1b[2m quit\x1b[37;1H"
	codexBanner        = "\x1b[2;3H>_ \x1b[1mOpenAI Codex\x1b[22m (v0.179.0)\x1b[3;3Hloading"
	codexWorkingScreen = "\x1b[1;1H\x1b[J\x1b[4;1H\x1b[2m  permissions: \x1b[22m\x1b[1mYOLO mode\x1b[36;1H" +
		"\x1b[34;1H•\x1b[34;3H\x1b[2mWorking\x1b[34;11H(0s • \x1b[22m\x1b[1mesc\x1b[22m\x1b[2m to interrupt)\x1b[37;3H"
	codexLoginScreen = "\x1b[3;3HWelcome to \x1b[1mCodex\x1b[22m, OpenAI's command-line coding agent\x1b[5;3HChoose how you want to use Codex.\x1b[6;1H› 1. Sign in with ChatGPT\x1b[7;3H2. Sign in with Device Code\x1b[10;3HPress \x1b[1menter\x1b[22m to continue"
)

func TestCodexStartup(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		screen  string
		dialog  string
		working bool
		blocked string
	}{
		{"nothing yet", "\x1b[?25l\x1b[?2004h", "", false, ""},
		{"banner only", codexBanner, "", false, ""},
		{"trust dialog", codexBanner + codexTrustScreen, "workspace trust", false, ""},
		{"trust dialog without its footer", strings.Split(codexTrustScreen, "\x1b[12;3H")[0], "workspace trust", false, ""},
		{"working session", codexBanner + codexWorkingScreen, "", true, ""},
		{"working after the trust dialog", codexBanner + codexTrustScreen + codexWorkingScreen, "", true, ""},
		{"erased dialog", codexTrustScreen + "\x1b[1;1H\x1b[J", "", false, ""},
		{"sign-in screen", codexLoginScreen, "", false, "Welcome to Codex, OpenAI's command-line coding agent"},
		{"unknown y/n prompt", "\x1b[5;3HOverwrite the file? (y/n)", "", false, "Overwrite the file? (y/n)"},
		{"ordinary output", "building the project\r\nall tests passed\r\n", "", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := agent.Codex{}.Startup([]byte(tt.screen))
			if got.Dialog != tt.dialog || got.Working != tt.working || got.Blocked != tt.blocked {
				t.Fatalf("got %+v", got)
			}
			if tt.dialog != "" {
				// "Trust and continue" is selected: Enter answers.
				if len(got.Keys) != 1 || string(got.Keys[0].Keys) != "\r" {
					t.Fatalf("keys %q", got.Keys)
				}
			}
		})
	}
}
