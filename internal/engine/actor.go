// SPDX-License-Identifier: Elastic-2.0

package engine

import "github.com/google/uuid"

// Actor is who changes a task: a person, or the orchestrator.
type Actor struct {
	// UserID is the person. Nil for the orchestrator.
	UserID       *uuid.UUID
	Orchestrator bool
}

// Person is the actor of a signed-in person.
func Person(id *uuid.UUID) Actor { return Actor{UserID: id} }

// Orchestrator is the actor of the orchestrator.
func Orchestrator() Actor { return Actor{Orchestrator: true} }

// Creator is the value a task or a link stores for who made it.
func (a Actor) Creator() string {
	if a.Orchestrator {
		return CreatorOrchestrator
	}
	return CreatorUser
}
