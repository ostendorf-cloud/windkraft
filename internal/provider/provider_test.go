// SPDX-License-Identifier: Elastic-2.0

package provider_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/provider"
)

func TestFitsTakesOnlyTheFamilyOfTheProgram(t *testing.T) {
	t.Parallel()
	families := []string{provider.Anthropic, provider.OpenAI, provider.Google, provider.Other}
	for agentType, own := range map[string]string{
		"claude": provider.Anthropic, "codex": provider.OpenAI, "antigravity": provider.Google, "opencode": provider.Other,
	} {
		for _, family := range families {
			if got := provider.Fits(agentType, family); got != (family == own) {
				t.Errorf("Fits(%s, %s) = %v, want %v", agentType, family, got, family == own)
			}
		}
	}
}
