// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestCheckReturnReason(t *testing.T) {
	t.Parallel()
	steps := []gen.Step{
		{Key: "implement", Outcomes: []gen.Outcome{{Key: "implemented", To: "next"}}},
		{Key: "review", Outcomes: []gen.Outcome{{Key: "changes_requested", To: "implement"}, {Key: "needs_work", To: "implement"}}},
		{Key: "triage", Outcomes: []gen.Outcome{{Key: "changes_requested", To: "next"}}},
		{Key: "done"},
	}
	finding, conflict := gen.AgentReturnReasonFinding, gen.AgentReturnReasonConflict
	for name, tc := range map[string]struct {
		step    int
		outcome string
		reason  *gen.AgentResultReturnReason
		refused bool
	}{
		"back without a reason":           {step: 1, outcome: "changes_requested", refused: true},
		"back with a finding":             {step: 1, outcome: "changes_requested", reason: &finding},
		"back with a conflict":            {step: 1, outcome: "changes_requested", reason: &conflict},
		"forward without a reason":        {step: 2, outcome: "changes_requested"},
		"another outcome that leads back": {step: 1, outcome: "needs_work"},
		"blocked":                         {step: 1, outcome: "blocked"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := checkReturnReason(gen.AgentResult{Outcome: tc.outcome, ReturnReason: tc.reason}, steps, steps[tc.step])
			if (err != nil) != tc.refused {
				t.Fatalf("err = %v, refused %v", err, tc.refused)
			}
			if err == nil {
				return
			}
			for _, want := range []string{"return_reason", `"finding"`, `"conflict"`, "blocked"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal lacks %q: %s", want, err)
				}
			}
		})
	}
}
