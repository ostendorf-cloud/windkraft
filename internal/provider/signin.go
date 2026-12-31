// SPDX-License-Identifier: Elastic-2.0

package provider

import (
	"slices"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// SignIn hides stale login details only after the runner has reported its programs.
func SignIn(version *string, programs []string, agentType, login string, checking bool, state string, kind *string, endsAt *time.Time, reason *string, checkedAt *time.Time) (gen.RunnerSignIn, *string) {
	if version != nil && !slices.Contains(programs, agentType) {
		return gen.RunnerSignIn{State: gen.RunnerSignInStateUnknown, Reason: new(string(gen.ProgramMissing))}, nil
	}
	out := gen.RunnerSignIn{State: gen.RunnerSignInState(state), EndsAt: endsAt, Reason: reason, CheckedAt: checkedAt}
	if kind != nil {
		k := gen.RunnerSignInKind(*kind)
		out.Kind = &k
	}
	out.Checking = checking
	if cmd := AccountSignInCommand(agentType, login); cmd != "" {
		return out, &cmd
	}
	return out, nil
}
