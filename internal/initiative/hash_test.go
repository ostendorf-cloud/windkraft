// SPDX-License-Identifier: Elastic-2.0

package initiative_test

import (
	"regexp"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/initiative"
)

var (
	projectA = uuid.MustParse("0190a000-0000-7000-8000-00000000000a")
	projectB = uuid.MustParse("0190a000-0000-7000-8000-00000000000b")
)

func baseConcept() gen.ConceptInput {
	limit := int64(5000000)
	return gen.ConceptInput{
		Concept:            "Pay by invoice.",
		AcceptanceCriteria: []string{"Invoice is offered at checkout."},
		OutOfScope:         []string{"Refunds."},
		CostFrame:          gen.CostFrame{Text: "Small.", MaxCostMicros: &limit},
		ProjectIds:         []uuid.UUID{projectA, projectB},
	}
}

func TestHashIsStableAndHex(t *testing.T) {
	t.Parallel()
	a := initiative.HashHex("idea", baseConcept())
	if b := initiative.HashHex("idea", baseConcept()); a != b {
		t.Errorf("the same input gives %s and %s", a, b)
	}
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(a) {
		t.Errorf("hash = %q, want 64 lowercase hex characters", a)
	}
}

func TestHashCoversEveryScopeField(t *testing.T) {
	t.Parallel()
	other := int64(1)
	base := initiative.HashHex("idea", baseConcept())
	cases := []struct {
		name   string
		idea   string
		change func(*gen.ConceptInput)
		same   bool
	}{
		{"idea", "another idea", func(*gen.ConceptInput) {}, false},
		{"concept", "idea", func(c *gen.ConceptInput) { c.Concept += " " }, false},
		{"an acceptance criterion", "idea", func(c *gen.ConceptInput) { c.AcceptanceCriteria[0] = "Other." }, false},
		{"another acceptance criterion", "idea", func(c *gen.ConceptInput) { c.AcceptanceCriteria = append(c.AcceptanceCriteria, "More.") }, false},
		{"out of scope", "idea", func(c *gen.ConceptInput) { c.OutOfScope = nil }, false},
		{"the cost text", "idea", func(c *gen.ConceptInput) { c.CostFrame.Text = "Large." }, false},
		{"the cost limit", "idea", func(c *gen.ConceptInput) { c.CostFrame.MaxCostMicros = &other }, false},
		{"no cost limit", "idea", func(c *gen.ConceptInput) { c.CostFrame.MaxCostMicros = nil }, false},
		{"a project", "idea", func(c *gen.ConceptInput) { c.ProjectIds = []uuid.UUID{projectA} }, false},
		{"the order of the projects", "idea", func(c *gen.ConceptInput) { c.ProjectIds = []uuid.UUID{projectB, projectA} }, true},
		{"an empty list instead of none", "idea", func(c *gen.ConceptInput) { c.OutOfScope = []string{"Refunds."} }, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := baseConcept()
			c.change(&in)
			got := initiative.HashHex(c.idea, in)
			if (got == base) != c.same {
				t.Errorf("changing %s: same hash = %v, want %v", c.name, got == base, c.same)
			}
		})
	}
}

func TestHashDoesNotChangeTheInput(t *testing.T) {
	t.Parallel()
	in := baseConcept()
	in.ProjectIds = []uuid.UUID{projectB, projectA}
	initiative.Hash("idea", in)
	if in.ProjectIds[0] != projectB {
		t.Error("Hash sorted the slice of the caller")
	}
}
