// SPDX-License-Identifier: Elastic-2.0

package agent_test

import (
	"slices"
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
		{"old format with epoch", "Claude AI usage limit reached|1781690000\r\n", true, &epoch},
		{"session limit with zone", "5-hour limit reached ∙ resets 3pm (Europe/Berlin)", true, &berlin3pm},
		{"hit your limit", "You've hit your limit · resets 3pm (Europe/Berlin)", true, &berlin3pm},
		{"typographic apostrophe", "You’ve hit your weekly limit", true, nil},
		{"usage limit without time", "Claude usage limit reached. Try again later.", true, nil},
		{"colour codes and cursor moves", "\x1b[31mClaude\x1b[0m usage\x1b[1Climit\x1b[1Creached \x1b[2K resets 3:30pm (UTC)", true, ptr(time.Date(2026, 12, 17, 15, 30, 0, 0, time.UTC))},
		{"time already passed rolls to the next day", "usage limit reached, resets 9am (UTC)", true, ptr(time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC))},
		{"unknown zone uses local zone of the clock", "usage limit reached, resets 11am", true, ptr(time.Date(2026, 12, 17, 11, 0, 0, 0, time.UTC))},
		{"phrase far above the tail", "usage limit reached\r\n" + string(make([]byte, 40000)) + "fine", false, nil},
		{"talk about limits in prose", "I added a rate limit to the handler", false, nil},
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
