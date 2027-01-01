// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"strings"
	"testing"
)

func TestTurnResultOrder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, raw, want string }{
		{"key", `{"outcome":"blocked","comment":"No access.","ignored":[{"bad\u0000":1}]}`, "NUL"},
		{"value", `{"outcome":"blocked","ignored":["\u0000"]}`, "NUL"},
		{"unknown", `{"outcome":"done","comment":"todo","extra":"private"}`, "does not match the contract"},
		{"placeholder", `{"outcome":"done","comment":"todo"}`, "placeholder"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := parseResult(tc.raw)
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") {
				t.Fatalf("error = %v, want %s", err, tc.want)
			}
		})
	}
}
