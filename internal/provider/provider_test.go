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

func TestSignInUsesLatestProgramReport(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		reported bool
		programs []string
		missing  bool
	}{{false, nil, false}, {true, nil, true}, {true, []string{"claude"}, true}, {true, []string{"codex"}, false}} {
		s, cmd := provider.SignIn(tc.reported, tc.programs, "codex", "", true, "signed_in", new("subscription"), nil, nil, nil)
		if tc.missing {
			if s.State != "unknown" || s.Reason == nil || *s.Reason != "program_missing" || s.Kind != nil || s.Checking || cmd != nil {
				t.Errorf("missing = %+v, %v", s, cmd)
			}
		} else if s.State != "signed_in" || s.Reason != nil || cmd == nil {
			t.Errorf("available = %+v, %v", s, cmd)
		}
	}
}
