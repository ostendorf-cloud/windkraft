// SPDX-License-Identifier: Elastic-2.0

package wire_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestSignInFramesRoundTrip(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	ends := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	frames := []any{
		&wire.SignInCheck{Type: wire.TypeSignInCheck},
		&wire.SignInStart{Type: wire.TypeSignInStart, SignInID: id, AgentType: gen.Codex},
		&wire.SignInCancel{Type: wire.TypeSignInCancel, SignInID: id},
	}
	for _, f := range frames {
		data, err := wire.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		got, err := wire.Parse(data)
		if err != nil {
			t.Fatalf("%s: %v", data, err)
		}
		if a, _ := json.Marshal(got); string(a) != string(data) {
			t.Errorf("round trip: got %s, want %s", a, data)
		}
	}
	// The frames the runner sends decode with the plain decoder of the server.
	status := wire.SignInStatus{Type: wire.TypeSignInStatus, Statuses: []wire.SignInStatusEntry{
		{AgentType: gen.Claude, State: wire.SignedIn, Kind: wire.KindSubscription, EndsAt: &ends},
		{AgentType: gen.Codex, State: wire.SignedOut, Reason: "not_signed_in"},
	}}
	data, err := wire.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	var back wire.SignInStatus
	if err := json.Unmarshal(data, &back); err != nil || back.Statuses[0].EndsAt == nil || !back.Statuses[0].EndsAt.Equal(ends) || back.Statuses[1].Reason != "not_signed_in" {
		t.Fatalf("status round trip: %v %+v", err, back)
	}
	if _, err := wire.Parse([]byte(`{"type":"sign_in_status"}`)); !errors.Is(err, wire.ErrUnknownType) {
		t.Errorf("a runner frame is unknown to the runner: %v", err)
	}
}

func TestSignInStartValidate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   wire.SignInStart
		ok   bool
	}{
		{"codex", wire.SignInStart{SignInID: uuid.New(), AgentType: gen.Codex}, true},
		{"claude has no web sign-in", wire.SignInStart{SignInID: uuid.New(), AgentType: gen.Claude}, false},
		{"antigravity has no web sign-in", wire.SignInStart{SignInID: uuid.New(), AgentType: gen.Antigravity}, false},
		{"opencode has no web sign-in", wire.SignInStart{SignInID: uuid.New(), AgentType: gen.Opencode}, false},
		{"no id", wire.SignInStart{AgentType: gen.Codex}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := tt.in.Validate(); (err == nil) != tt.ok {
				t.Fatalf("err = %v, want ok = %v", err, tt.ok)
			}
		})
	}
}

func TestSignInPromptValidate(t *testing.T) {
	t.Parallel()
	good := wire.SignInPrompt{SignInID: uuid.New(), URL: "https://auth.openai.com/codex/device", UserCode: "ABCD-EFGH1", ExpiresAt: time.Now()}
	if err := good.Validate(gen.Codex); err != nil {
		t.Fatalf("good prompt: %v", err)
	}
	tests := []struct {
		name   string
		mutate func(p *wire.SignInPrompt)
		agent  gen.AgentType
	}{
		{"http", func(p *wire.SignInPrompt) { p.URL = "http://auth.openai.com/codex/device" }, gen.Codex},
		{"other host", func(p *wire.SignInPrompt) { p.URL = "https://example.com/codex/device" }, gen.Codex},
		{"look-alike host", func(p *wire.SignInPrompt) { p.URL = "https://auth.openai.com.evil.example/x" }, gen.Codex},
		{"userinfo trick", func(p *wire.SignInPrompt) { p.URL = "https://auth.openai.com@evil.example/x" }, gen.Codex},
		{"port", func(p *wire.SignInPrompt) { p.URL = "https://auth.openai.com:8443/x" }, gen.Codex},
		{"space", func(p *wire.SignInPrompt) { p.URL = "https://auth.openai.com/a b" }, gen.Codex},
		{"too long", func(p *wire.SignInPrompt) { p.URL = "https://auth.openai.com/" + strings.Repeat("a", 600) }, gen.Codex},
		{"agent type without a sign-in", func(*wire.SignInPrompt) {}, gen.Claude},
		{"lower case code", func(p *wire.SignInPrompt) { p.UserCode = "abcd-efgh" }, gen.Codex},
		{"short code", func(p *wire.SignInPrompt) { p.UserCode = "ABC-EFGH" }, gen.Codex},
		{"long code", func(p *wire.SignInPrompt) { p.UserCode = "ABCD-EFGHIJK" }, gen.Codex},
		{"code with text", func(p *wire.SignInPrompt) { p.UserCode = "ABCD-EFGH rm -rf" }, gen.Codex},
		{"no id", func(p *wire.SignInPrompt) { p.SignInID = uuid.Nil }, gen.Codex},
		{"no expiry", func(p *wire.SignInPrompt) { p.ExpiresAt = time.Time{} }, gen.Codex},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := good
			tt.mutate(&p)
			if err := p.Validate(tt.agent); err == nil {
				t.Fatalf("accepted %+v", p)
			}
		})
	}
}

func TestSignInFinishedValidate(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	for _, f := range []wire.SignInFinished{
		{SignInID: id, Outcome: "ok"},
		{SignInID: id, Outcome: "failed", Reason: "no_prompt"},
		{SignInID: id, Outcome: "failed", Reason: "program_missing"},
		{SignInID: id, Outcome: "timeout", Reason: "timeout"},
		{SignInID: id, Outcome: "canceled", Reason: "canceled"},
	} {
		if err := f.Validate(); err != nil {
			t.Errorf("%+v: %v", f, err)
		}
	}
	for _, f := range []wire.SignInFinished{
		{Outcome: "ok"},
		{SignInID: id, Outcome: "done"},
		{SignInID: id, Outcome: "failed", Reason: "Error: the vendor said something"},
	} {
		if err := f.Validate(); err == nil {
			t.Errorf("accepted %+v", f)
		}
	}
}

func TestSignInStatusValidate(t *testing.T) {
	t.Parallel()
	good := wire.SignInStatusEntry{AgentType: gen.Claude, State: wire.SignedIn, Kind: wire.KindAPIKey}
	tests := []struct {
		name string
		e    wire.SignInStatusEntry
		ok   bool
	}{
		{"good", good, true},
		{"signed out with a reason", wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut, Reason: "not_signed_in"}, true},
		{"unknown agent type", wire.SignInStatusEntry{AgentType: "vim", State: wire.SignedIn}, false},
		{"unknown state", wire.SignInStatusEntry{AgentType: gen.Codex, State: "maybe"}, false},
		{"unknown kind", wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedIn, Kind: "token"}, false},
		{"free text reason", wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut, Reason: "Not logged in"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := tt.e.Validate(); (err == nil) != tt.ok {
				t.Fatalf("err = %v, want ok = %v", err, tt.ok)
			}
		})
	}

	many := wire.SignInStatus{Type: wire.TypeSignInStatus}
	for range wire.MaxSignInStatuses + 1 {
		many.Statuses = append(many.Statuses, good)
	}
	if many.Validate() == nil {
		t.Error("a frame above the limit is valid")
	}
	mixed := wire.SignInStatus{Statuses: []wire.SignInStatusEntry{good, {AgentType: "vim", State: wire.SignedIn}, good, {AgentType: gen.Codex, State: wire.Unknown}}}
	if got := mixed.Valid(); len(got) != 2 || got[0].AgentType != gen.Claude || got[1].AgentType != gen.Codex {
		t.Errorf("Valid() = %+v", got)
	}
}
