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
