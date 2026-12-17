// SPDX-License-Identifier: Elastic-2.0

package agent_test

import (
	"slices"
	"strings"
	"testing"
	"time"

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
			name: "resume",
			spec: agent.Spec{Model: "opus", SessionID: id, Resume: true},
			want: []string{"--model", "opus", "--permission-mode", "bypassPermissions", "--resume", id, "--", agent.Prompt},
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
		{"colour codes and cursor moves", "\x1b[31mClaude\x1b[0m usage\x1b[1Climit\x1b[1Creached. Your limit will reset at 3:30pm (UTC).\x1b[0m", true, ptr(time.Date(2026, 12, 17, 15, 30, 0, 0, time.UTC))},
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
