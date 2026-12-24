// SPDX-License-Identifier: Elastic-2.0

package agent_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

func TestParseClaudeStatus(t *testing.T) {
	t.Parallel()
	ends := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		out  string
		want agent.SignInStatus
	}{
		{"logged out", `{"loggedIn": false, "authMethod": "none"}`, agent.SignInStatus{State: "signed_out", Reason: "not_signed_in"}},
		{
			"oauth with an end", `{"loggedIn": true, "authMethod": "claude.ai", "loginExpiresAt": "2026-12-24T10:00:00Z", "apiKeySource": "none"}`,
			agent.SignInStatus{State: "signed_in", Kind: "subscription", EndsAt: &ends},
		},
		{"oauth without an end", `{"loggedIn": true, "authMethod": "claude.ai"}`, agent.SignInStatus{State: "signed_in", Kind: "subscription"}},
		{"api key by method", `{"loggedIn": true, "authMethod": "api_key"}`, agent.SignInStatus{State: "signed_in", Kind: "api_key"}},
		{"api key by source", `{"loggedIn": true, "authMethod": "claude.ai", "apiKeySource": "ANTHROPIC_API_KEY"}`, agent.SignInStatus{State: "signed_in", Kind: "api_key"}},
		{"not json", `Not logged in`, agent.SignInStatus{State: "unknown", Reason: "status_failed"}},
		{"no loggedIn field", `{}`, agent.SignInStatus{State: "unknown", Reason: "status_failed"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := agent.ParseClaudeStatus([]byte(tt.out))
			if got.State != tt.want.State || got.Kind != tt.want.Kind || got.Reason != tt.want.Reason {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
			if (got.EndsAt == nil) != (tt.want.EndsAt == nil) || (got.EndsAt != nil && !got.EndsAt.Equal(*tt.want.EndsAt)) {
				t.Fatalf("EndsAt = %v, want %v", got.EndsAt, tt.want.EndsAt)
			}
		})
	}
}

func TestOpenCodeSignInStatusIsUnknown(t *testing.T) {
	t.Parallel()
	if got := (agent.OpenCode{}).SignInStatus(context.Background(), nil, nil); got.State != "unknown" {
		t.Fatalf("got %+v", got)
	}
}

func TestParseCodexSignInPrompt(t *testing.T) {
	t.Parallel()
	screen, err := os.ReadFile("testdata/codex/device-auth.bin")
	if err != nil {
		t.Fatal(err)
	}
	c := agent.Codex{Binary: "codex"}
	got, ok := c.ParseSignInPrompt(screen)
	if !ok || got.URL != "https://auth.openai.com/codex/device" || got.UserCode != "WXYZ-12345" {
		t.Fatalf("got %+v, %v", got, ok)
	}
	if cmd := c.SignInCommand(); cmd.Path != "codex" || len(cmd.Args) != 2 || cmd.Args[0] != "login" || cmd.Args[1] != "--device-auth" {
		t.Fatalf("command = %+v", cmd)
	}
}

func TestParseCodexSignInPromptRefusesWhatDoesNotFit(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, screen string }{
		{"empty", ""},
		{"link only", "open https://auth.openai.com/codex/device now\n"},
		{"code only", "ABCD-EFGH\n"},
		{"link of another host", "https://evil.example/codex/device\nABCD-EFGH\n"},
		{"look-alike host", "https://auth.openai.com.evil.example/x\nABCD-EFGH\n"},
		{"plain http", "http://auth.openai.com/codex/device\nABCD-EFGH\n"},
		{"code of the wrong shape", "https://auth.openai.com/codex/device\nabcd-efgh\nABC-EFGH\nABCD-EFGHIJK\nABCDEFGH\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got, ok := (agent.Codex{}).ParseSignInPrompt([]byte(tt.screen)); ok {
				t.Fatalf("accepted %+v", got)
			}
		})
	}
}
