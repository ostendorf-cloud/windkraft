// SPDX-License-Identifier: Elastic-2.0

package initiative

import (
	"context"

	"github.com/google/uuid"
)

// Decision is a decision record that binds the work on an initiative. A turn
// reads its short form. The full text is read through the read token of the run.
type Decision struct {
	ID string
	// Scope says where the decision applies: the instance, a project or a topic.
	Scope string
	// Short is the rule in a line or two.
	Short string
	// Link points to the full text.
	Link string
}

// DecisionSource says which decisions apply to the projects of an initiative.
// It is the seam to the decision records: until a source exists, NoDecisions
// stands in.
type DecisionSource interface {
	// Applying returns the binding decisions by scope for the projects, not only
	// the top hits of a search. Without projects it returns those of the instance.
	Applying(ctx context.Context, projectIDs []uuid.UUID) ([]Decision, error)
}

// NoDecisions is the source that holds no decisions.
type NoDecisions struct{}

// Applying returns no decision.
func (NoDecisions) Applying(context.Context, []uuid.UUID) ([]Decision, error) { return nil, nil }
