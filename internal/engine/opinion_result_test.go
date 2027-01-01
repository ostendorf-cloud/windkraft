// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/brief"
)

func TestOpinionResultOrder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, kind, raw, want string }{
		{"key", brief.OpinionKindSummary, `{"outcome":"blocked","comment":"No access.","ignored":[{"bad\u0000":1}]}`, "NUL"},
		{"value", brief.OpinionKindSummary, `{"outcome":"blocked","ignored":["\u0000"]}`, "NUL"},
		{"required", brief.OpinionKindSummary, `{"outcome":"summary","comment":"todo"}`, "needs the field agreed"},
		{"placeholder", brief.OpinionKindOpinion, `{"outcome":"opinion","comment":"todo"}`, "holds no opinion"},
		{"limit", brief.OpinionKindOpinion, `{"outcome":"blocked","comment":"` + strings.Repeat("ü", 20001) + `"}`, "comment (too_long)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := parseOpinionResult(tc.kind, tc.raw)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %s", err, tc.want)
			}
		})
	}
}
