// SPDX-License-Identifier: Elastic-2.0

package provider_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/provider"
)

func TestFamilyOfModel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		model  string
		family string
		ok     bool
	}{
		{"claude-opus-5-5", provider.Anthropic, true},
		{"opus", provider.Anthropic, true},
		{"sonnet", provider.Anthropic, true},
		{"opus[1m]", provider.Anthropic, true},
		{"claude-sonnet-5-5[1m]", provider.Anthropic, true},
		{"claude-haiku-5-5-20261201", provider.Anthropic, true},
		{"claude-opus-5-6", provider.Anthropic, true},
		{"gpt-6.3-astra", provider.OpenAI, true},
		{"gemini-4-carbon", provider.Google, true},
		{"gemini-4-carbon-high", provider.Google, true},
		{"", "", false},
		{"gpt-9-unknown", "", false},
		{"claude-unknown-1", "", false},
		{"claude-opus-5-5-extra", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.model, func(t *testing.T) {
			t.Parallel()
			family, ok := provider.FamilyOfModel(tt.model)
			if family != tt.family || ok != tt.ok {
				t.Fatalf("FamilyOfModel(%q) = %q, %v; want %q, %v", tt.model, family, ok, tt.family, tt.ok)
			}
		})
	}
}

// Every model the app offers has a family, and it is the family of the agent
// type that offers it. Antigravity also offers Claude models.
func TestKnownModelsHaveAFamily(t *testing.T) {
	t.Parallel()
	for agentType, names := range provider.AllKnownModels() {
		if agentType == "opencode" && len(names) != 0 {
			t.Errorf("opencode has no list, got %v", names)
		}
		for _, name := range names {
			family, ok := provider.FamilyOfModel(name)
			if !ok {
				t.Errorf("%s offers %q, which has no family", agentType, name)
				continue
			}
			if agentType != "antigravity" && !provider.Fits(agentType, family) {
				t.Errorf("%s offers %q of the family %s", agentType, name, family)
			}
		}
	}
}

func TestKnownModelsReturnsACopy(t *testing.T) {
	t.Parallel()
	got := provider.KnownModels("claude")
	got[0] = "changed"
	if provider.KnownModels("claude")[0] == "changed" {
		t.Fatal("the list of the package was changed through the copy")
	}
}
