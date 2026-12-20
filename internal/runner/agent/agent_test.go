// SPDX-License-Identifier: Elastic-2.0

package agent_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

func TestClaudeCommand(t *testing.T) {
	t.Parallel()
	id := uuid.NewString()
	c := agent.Claude{Binary: "claude"}
	tests := []struct {
		name string
		spec agent.Spec
		want []string
	}{
		{
			name: "first run",
			spec: agent.Spec{Model: "sonnet", SessionID: id, Arguments: []string{"--effort", "high"}},
			want: []string{"--model", "sonnet", "--permission-mode", "bypassPermissions", "--session-id", id, "--effort", "high", "--", agent.Prompt},
		},
		{
			name: "read-only directory",
			spec: agent.Spec{Model: "sonnet", SessionID: id, Arguments: []string{"--effort", "high"}, AddDirs: []string{"/work/tasks/t/readonly"}},
			want: []string{"--model", "sonnet", "--add-dir", "/work/tasks/t/readonly", "--permission-mode", "bypassPermissions", "--session-id", id, "--effort", "high", "--", agent.Prompt},
		},
		{
			name: "resume",
			spec: agent.Spec{Model: "opus", SessionID: id, Resume: true},
			want: []string{"--model", "opus", "--permission-mode", "bypassPermissions", "--resume", id, "--", agent.ResumePrompt},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cmd, err := c.Command(tt.spec)
			if err != nil {
				t.Fatal(err)
			}
			if cmd.Path != "claude" || !slices.Equal(cmd.Args, tt.want) {
				t.Fatalf("got %q %q", cmd.Path, cmd.Args)
			}
		})
	}
	if _, err := c.Command(agent.Spec{Model: "x", SessionID: "not-a-uuid"}); err == nil {
		t.Fatal("a session ID that is no UUID must be refused")
	}
}

func TestClaudeProbe(t *testing.T) {
	t.Parallel()
	if err := (agent.Claude{Binary: "windkraft-no-such-program"}).Probe(); err == nil {
		t.Fatal("missing program not reported")
	}
}

func TestDetectUsageLimit(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	berlin3pm := time.Date(2026, 12, 17, 14, 0, 0, 0, time.UTC) // 15:00 CET
	epoch := time.Unix(1781690000, 0).UTC()
	tests := []struct {
		name  string
		out   string
		hit   bool
		until *time.Time
	}{
		{"no limit", "all good\r\nwrote the result\r\n", false, nil},
		{"empty", "", false, nil},
		{"old format with epoch", "working\r\nClaude AI usage limit reached|1781690000\r\n", true, &epoch},
		{"session limit with zone", "5-hour limit reached ∙ resets 3pm (Europe/Berlin)", true, &berlin3pm},
		{"hit your limit", "You've hit your limit · resets 3pm (Europe/Berlin)\r\n", true, &berlin3pm},
		{"typographic apostrophe", "You’ve hit your weekly limit · resets 3pm (UTC)", true, ptr(time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC))},
		{"with a date", "weekly limit reached ∙ resets dec 18, 9am (UTC)", true, ptr(time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC))},
		{"inside a box", "│ You've hit your limit · resets 3pm (UTC) │", true, ptr(time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC))},
		{"color codes and cursor moves", "\x1b[31mClaude\x1b[0m usage\x1b[1Climit\x1b[1Creached. Your limit will reset at 3:30pm (UTC).\x1b[0m", true, ptr(time.Date(2026, 12, 17, 15, 30, 0, 0, time.UTC))},
		{"time already passed rolls to the next day", "session limit reached ∙ resets 9am (UTC)", true, ptr(time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC))},
		{"zone missing uses the zone of the clock", "session limit reached ∙ resets 11am", true, ptr(time.Date(2026, 12, 17, 11, 0, 0, 0, time.UTC))},

		// Negative: the phrase inside ordinary output.
		{"phrase without reset part", "Claude usage limit reached. Try again later.", false, nil},
		{"phrase far above the tail", "session limit reached ∙ resets 3pm (UTC)\r\n" + strings.Repeat("line of output\r\n", 200), false, nil},
		{"prose about limits", "I added a rate limit to the handler", false, nil},
		{"in a diff", "+\t\treturn errors.New(\"usage limit reached|1781690000\")\r\n-\t// you've hit your limit · resets 3pm (UTC)\r\n", false, nil},
		{"diff line with the whole message", "+ Claude AI usage limit reached|1781690000\r\n", false, nil},
		{"quoted question", "Did you see \"5-hour limit reached ∙ resets 3pm (UTC)\" in the log?\r\n", false, nil},
		{"quoted in a sentence", "The CLI prints: session limit reached ∙ resets 3pm (UTC) when it stops.\r\n", false, nil},
		{"markdown quote", "> You've hit your limit · resets 3pm (UTC)\r\n", false, nil},
		{"test source", "assert out == \"you've hit your limit · resets 3pm (utc)\"\r\n", false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := agent.DetectUsageLimit([]byte(tt.out), now)
			if got.Hit != tt.hit {
				t.Fatalf("Hit = %v, want %v", got.Hit, tt.hit)
			}
			switch {
			case tt.until == nil && got.Until != nil:
				t.Fatalf("Until = %v, want none", got.Until)
			case tt.until != nil && (got.Until == nil || !got.Until.Equal(*tt.until)):
				t.Fatalf("Until = %v, want %v", got.Until, tt.until)
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }

// The screens are the ones Claude Code 2.1.345 drew in a pseudo terminal: words placed
// with "ESC [ n G" instead of spaces.
const (
	trustScreen = "\x1b[38;2;255;193;7m\x1b[1mAccessing\x1b[12Gworkspace:\x1b[22m\x1b[39m\r\r\n\r\r\n\x1b[2G/tmp/x\r\r\n\r\r\n" +
		"\x1b[2GQuick\x1b[8Gsafety\x1b[15Gcheck:\x1b[22GIs\x1b[25Gthis\x1b[30Ga\x1b[32Gproject\x1b[40Gyou\x1b[44Gcreated\x1b[52Gor\x1b[55Gone\x1b[59Gyou\x1b[63Gtrust?\r\r\n" +
		"\x1b[2G\x1b[36m❯\x1b[39m No,\x1b[8Gexit\r\r\n\x1b[5GYes,\x1b[10GI\x1b[12Gtrust\x1b[18Gthis\x1b[23Gfolder\r\r\n\r\r\n\x1b[2Genter\x1b[8Gto\x1b[11Gconfirm\x1b[19G·\x1b[21Gesc\x1b[25Gto\x1b[28Gcancel"
	bypassScreen = "\x1b[2GWARNING:\x1b[10GClaude\x1b[17GCode\x1b[22Grunning\x1b[30Gin\x1b[33GBypass\x1b[40GPermissions\x1b[52Gmode\r\r\n" +
		"\x1b[2G❯ No,\x1b[8Gexit\r\r\n\x1b[5GYes,\x1b[10GI\x1b[12Gaccept\r\r\n\x1b[2Genter\x1b[8Gto\x1b[11Gconfirm\x1b[19G·\x1b[21Gesc\x1b[25Gto\x1b[28Gcancel"
	workingScreen = "\x1b[2GClaude\x1b[9GCode\r\n\x1b[2Gv2.1.345\r\n\x1b[2G⏵⏵ bypass\x1b[12Gpermissions\x1b[24Gon\r\n"
)

func TestClaudeStartup(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		screen  string
		dialog  string
		working bool
		blocked string
	}{
		{"nothing yet", "\x1b[?25l\x1b[?2004h", "", false, ""},
		{"trust dialog", trustScreen, "workspace trust", false, ""},
		{"bypass dialog", bypassScreen, "bypass permissions", false, ""},
		{"working session", workingScreen, "", true, ""},
		{"working after a dialog", trustScreen + workingScreen, "", true, ""},
		{"unknown prompt", "\x1b[2GDo you want to proceed?\r\n\x1b[2G❯ 1. Yes\r\n\x1b[2Genter to confirm · esc to cancel", "", false, "Do you want to proceed?"},
		{"yes no prompt", "Overwrite the file? (y/n)", "", false, "Overwrite the file? (y/n)"},
		{"a dialog far above later output", trustScreen + strings.Repeat("compiling a file\r\n", 20), "", false, ""},
		{"a dialog above a working screen of many rows", bypassScreen + strings.Repeat("a row\r\n", 14) + workingScreen, "", true, ""},
		{"erased dialog", trustScreen + "\x1b[H\x1b[2J", "", false, ""},
		{"dialog erased below the cursor", bypassScreen + "\x1b[J", "", false, ""},
		{"dialog erased line by line", trustScreen + strings.Repeat("\x1b[2K\x1b[1A", 6), "", false, ""},
		{"dialog drawn after an erase", "\x1b[2J" + trustScreen, "workspace trust", false, ""},
		{"erase to the end of a line inside a dialog", strings.ReplaceAll(trustScreen, "\r\r\n", "\x1b[K\r\r\n"), "workspace trust", false, ""},
		{"theme picker without a footer", "\x1b[2GLet's\x1b[8Gget\x1b[12Gstarted.\r\n\x1b[2GChoose\x1b[9Gthe\x1b[13Gtext\x1b[18Gstyle\r\n\x1b[2G❯ 1. Dark mode\r\n\x1b[5G2. Light mode\r\n", "", false, ""},
		{"ordinary output", "building the project\r\nall tests passed\r\n", "", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := agent.Claude{}.Startup([]byte(tt.screen))
			if got.Dialog != tt.dialog || got.Working != tt.working || got.Blocked != tt.blocked {
				t.Fatalf("got %+v", got)
			}
			if tt.dialog != "" {
				// One step down selects "yes", then Enter confirms.
				if len(got.Keys) != 2 || string(got.Keys[0].Keys) != "\x1b[B" || string(got.Keys[1].Keys) != "\r" {
					t.Fatalf("keys %q", got.Keys)
				}
			}
		})
	}
}

func TestScreen(t *testing.T) {
	t.Parallel()
	var many strings.Builder
	for i := range 30 {
		fmt.Fprintf(&many, "row %02d\r\n\r\n", i)
	}
	got := agent.Screen([]byte(many.String()))
	rows := strings.Split(got, "\n")
	if len(rows) != 15 || rows[0] != "row 15" || rows[14] != "row 29" {
		t.Fatalf("the last 15 rows expected, got %q", got)
	}
	if got := agent.Screen([]byte("\x1b[2GChoose\x1b[9Gthe\x1b[13Gstyle\r\n")); !strings.Contains(got, "Choose the style") || strings.Contains(got, "\x1b") {
		t.Fatalf("control sequences must go, got %q", got)
	}
	if got := agent.Screen([]byte(trustScreen + "\x1b[2J" + "after")); got != "after" {
		t.Fatalf("only the output after the last erase counts, got %q", got)
	}
	long := agent.Screen([]byte(strings.Repeat("ü", 3000)))
	if len(long) > agent.MaxScreenSize || !utf8.ValidString(long) || !strings.HasSuffix(long, "ü") {
		t.Fatalf("a screen is cut to %d valid bytes, got %d", agent.MaxScreenSize, len(long))
	}
	if got := agent.Screen(nil); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestClaudeTelemetryEnv(t *testing.T) {
	t.Parallel()
	got := agent.Claude{}.TelemetryEnv("http://127.0.0.1:4318/tok/v1/logs")
	want := []string{
		"CLAUDE_CODE_ENABLE_TELEMETRY=1",
		"OTEL_LOGS_EXPORTER=otlp",
		"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL=http/protobuf",
		"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT=http://127.0.0.1:4318/tok/v1/logs",
		"OTEL_LOGS_EXPORT_INTERVAL=1000",
		"OTEL_METRICS_EXPORTER=none",
		"OTEL_TRACES_EXPORTER=none",
	}
	if !slices.Equal(got, want) {
		t.Errorf("TelemetryEnv = %v, want %v", got, want)
	}
	for _, kv := range got {
		if strings.HasPrefix(kv, "OTEL_LOG_USER_PROMPTS") || strings.HasPrefix(kv, "OTEL_LOG_TOOL_DETAILS") {
			t.Errorf("%q would export prompts or tools", kv)
		}
	}
}
