// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestUnknownOutcomeDetailNamesOutcomeAndStep(t *testing.T) {
	t.Parallel()
	step := gen.Step{Key: "review", Outcomes: []gen.Outcome{{Key: "approved"}, {Key: "changes_requested"}}}

	got := unknownOutcomeDetail("implemented", step)
	want := `The outcome "implemented" is not an outcome of the step "review". It takes: approved, changes_requested, blocked.`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestUnknownOutcomeDetailCutsAndQuotesAgentText(t *testing.T) {
	t.Parallel()
	step := gen.Step{Key: "review"}

	got := unknownOutcomeDetail(strings.Repeat("a", 100)+"\n", step)
	if strings.Contains(got, strings.Repeat("a", 41)) {
		t.Fatalf("the outcome is not cut: %q", got)
	}
	if strings.Contains(got, "\n") {
		t.Fatalf("the outcome is not quoted: %q", got)
	}
}
