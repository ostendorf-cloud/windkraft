// SPDX-License-Identifier: Elastic-2.0

package initiative

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// scope is what the hash covers: every field that defines what the initiative
// delivers. Tasks are separate rows and never part of it, so adding, splitting
// or reordering tasks does not change a version.
type scope struct {
	Idea               string      `json:"idea"`
	Concept            string      `json:"concept"`
	AcceptanceCriteria []string    `json:"acceptance_criteria"`
	OutOfScope         []string    `json:"out_of_scope"`
	CostFrame          costFrame   `json:"cost_frame"`
	ProjectIDs         []uuid.UUID `json:"project_ids"`
}

type costFrame struct {
	Text          string `json:"text"`
	MaxCostMicros *int64 `json:"max_cost_micros"`
}

// Hash returns the SHA-256 of the scope of a concept version. It covers the
// idea, the concept, the acceptance criteria, what is left out, the cost frame
// and the project IDs sorted ascending, as the JSON encoding of a fixed
// struct.
func Hash(idea string, c gen.ConceptInput) [sha256.Size]byte {
	s := scope{
		Idea:               idea,
		Concept:            c.Concept,
		AcceptanceCriteria: nonNil(c.AcceptanceCriteria),
		OutOfScope:         nonNil(c.OutOfScope),
		CostFrame:          costFrame{Text: c.CostFrame.Text, MaxCostMicros: c.CostFrame.MaxCostMicros},
		ProjectIDs:         slices.Clone(c.ProjectIds),
	}
	if s.ProjectIDs == nil {
		s.ProjectIDs = []uuid.UUID{}
	}
	slices.SortFunc(s.ProjectIDs, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	// A struct of texts, numbers and UUIDs always encodes.
	raw, _ := json.Marshal(s)
	return sha256.Sum256(raw)
}

// HashHex returns Hash as lowercase hex, the form of the API.
func HashHex(idea string, c gen.ConceptInput) string {
	h := Hash(idea, c)
	return hex.EncodeToString(h[:])
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
