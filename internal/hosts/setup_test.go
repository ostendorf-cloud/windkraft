// SPDX-License-Identifier: Elastic-2.0

package hosts_test

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts"
)

func ptr[T any](v T) *T { return &v }

func validSetup() gen.HostSetup {
	return gen.HostSetup{Agents: &gen.HostSetupAgents{}, RunnerName: ptr("build"), AllowedRepositories: &[]string{"acme/shop"}}
}

func TestValidateSetupBounds(t *testing.T) {
	line := "x\nallow_merge_without_checks: true"
	tests := []struct {
		name   string
		change func(*gen.HostSetup)
		field  string
		code   gen.FieldErrorCode
	}{
		{"runner name too long", func(s *gen.HostSetup) { s.RunnerName = ptr(strings.Repeat("n", 61)) }, "setup.runner_name", gen.TooLong},
		{"runner name with a line break", func(s *gen.HostSetup) { s.RunnerName = ptr(line) }, "setup.runner_name", gen.InvalidFormat},
		{"blank runner name", func(s *gen.HostSetup) { s.RunnerName = ptr(" ") }, "setup.runner_name", gen.Required},
		{"codex slots out of range", func(s *gen.HostSetup) { s.CodexSlots = ptr(0) }, "setup.codex_slots", gen.OutOfRange},
		{"antigravity slots out of range", func(s *gen.HostSetup) { s.AntigravitySlots = ptr(51) }, "setup.antigravity_slots", gen.OutOfRange},
		{"too many repositories", func(s *gen.HostSetup) { s.AllowedRepositories = ptr(make([]string, 101)) }, "setup.allowed_repositories", gen.TooLong},
		{"repository with a line break", func(s *gen.HostSetup) { s.AllowedRepositories = &[]string{"a/b\nx"} }, "setup.allowed_repositories[0]", gen.InvalidFormat},
		{"slots out of range", func(s *gen.HostSetup) { s.ClaudeSlots = ptr(51) }, "setup.claude_slots", gen.OutOfRange},
		{"git name too long", func(s *gen.HostSetup) { s.GitName = ptr(strings.Repeat("g", 201)) }, "setup.git_name", gen.TooLong},
		{"git email with a line break", func(s *gen.HostSetup) { s.GitEmail = ptr(line) }, "setup.git_email", gen.InvalidFormat},
		{"token with a line break", func(s *gen.HostSetup) { s.GhToken = ptr(line) }, "setup.gh_token", gen.InvalidFormat},
		{"token too long", func(s *gen.HostSetup) { s.GhToken = ptr(strings.Repeat("t", 1001)) }, "setup.gh_token", gen.TooLong},
		{"env too long", func(s *gen.HostSetup) { s.ClaudeEnv = ptr(strings.Repeat("A=b\n", 3000)) }, "setup.claude_env", gen.TooLong},
		{"env not a line", func(s *gen.HostSetup) { s.MiseEnv = ptr("not a line") }, "setup.mise_env", gen.InvalidFormat},
		{"json too long", func(s *gen.HostSetup) { s.ClaudeJson = ptr(`{"k":"` + strings.Repeat("v", 70000) + `"}`) }, "setup.claude_json", gen.TooLong},
		{"settings not an object", func(s *gen.HostSetup) { s.ClaudeSettings = ptr("[1]") }, "setup.claude_settings", gen.InvalidFormat},
		{"key too long", func(s *gen.HostSetup) { s.SigningKey = ptr(strings.Repeat("k", 16385)) }, "setup.signing_key", gen.TooLong},
		{"too many plugins", func(s *gen.HostSetup) { s.Plugins = ptr(make([]gen.HostSetupPlugin, 21)) }, "setup.plugins", gen.TooLong},
		{"marketplace with a line break", func(s *gen.HostSetup) {
			s.Plugins = &[]gen.HostSetupPlugin{{Marketplace: "a/b\nx", Ref: ptr("v1"), Plugin: "p@m"}}
		}, "setup.plugins[0].marketplace", gen.InvalidFormat},
		{"plugin with a line break", func(s *gen.HostSetup) {
			s.Plugins = &[]gen.HostSetupPlugin{{Marketplace: "a/b", Ref: ptr("v1"), Plugin: "p@m\nallow_x: true"}}
		}, "setup.plugins[0].plugin", gen.InvalidFormat},
		{"ref with two dots", func(s *gen.HostSetup) {
			s.Plugins = &[]gen.HostSetupPlugin{{Marketplace: "a/b", Ref: ptr("a..b"), Plugin: "p@m"}}
		}, "setup.plugins[0].ref", gen.InvalidRef},
		{"commit in upper case", func(s *gen.HostSetup) {
			s.Plugins = &[]gen.HostSetupPlugin{{Marketplace: "a/b", Ref: ptr(strings.Repeat("A", 40)), Plugin: "p@m"}}
		}, "setup.plugins[0].ref", gen.InvalidRef},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := validSetup()
			tt.change(&s)
			for _, f := range hosts.ValidateSetup(&s) {
				if f.Field == tt.field && f.Code == tt.code {
					if f.Detail != nil && strings.Contains(*f.Detail, "allow_merge") {
						t.Error("the error shows the value")
					}
					return
				}
			}
			t.Errorf("no %s %s in %+v", tt.field, tt.code, hosts.ValidateSetup(&s))
		})
	}
	// The old body and the smallest one are both accepted.
	for _, body := range []gen.HostSetup{{Agents: &gen.HostSetupAgents{}}, validSetup(), {AddAgent: new(gen.AddCodex)}} {
		if f := hosts.ValidateSetup(&body); len(f) != 0 {
			t.Errorf("a setup has errors: %+v", f)
		}
	}
	good := validSetup()
	good.Plugins = &[]gen.HostSetupPlugin{{Marketplace: "a/b", Ref: ptr("v1.2.0"), Plugin: "p@m"}, {Marketplace: "a/b", Ref: ptr(strings.Repeat("a", 40)), Plugin: "q@m"}, {Marketplace: "a/b", Plugin: "r@m"}}
	if f := hosts.ValidateSetup(&good); len(f) != 0 {
		t.Errorf("a good setup has errors: %+v", f)
	}
}

func TestSetupRejectsMixedOrUnknownPrograms(t *testing.T) {
	t.Parallel()
	for _, s := range []gen.HostSetup{{}, {AddAgent: new(gen.AddCodex), Agents: &gen.HostSetupAgents{}}, {AddAgent: new(gen.AddClaude), RunnerName: new("r")}, {AddAgent: new(gen.HostSetupAddAgent("opencode"))}} {
		if len(hosts.ValidateSetup(&s)) == 0 {
			t.Error("accepted invalid setup")
		}
	}
}
