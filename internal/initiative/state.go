// SPDX-License-Identifier: Elastic-2.0

package initiative

import "slices"

// State is the state of an initiative.
type State string

// The states of an initiative.
const (
	Asking          State = "asking"
	ConceptReady    State = "concept_ready"
	Approved        State = "approved"
	Building        State = "building"
	WaitingForOwner State = "waiting_for_owner"
	Live            State = "live"
	Failed          State = "failed"
	Canceled        State = "canceled"
)

// systemMoves are the changes only the system makes, through Transition: no
// route offers them.
var systemMoves = map[State][]State{
	Approved:        {Building, Failed},
	Building:        {WaitingForOwner, Live, Failed},
	WaitingForOwner: {Building, Failed},
}

// SystemMoveAllowed reports whether Transition may move an initiative from one
// state to the other.
func SystemMoveAllowed(from, to State) bool {
	return slices.Contains(systemMoves[from], to)
}

// Final reports whether no action changes an initiative in the state any more.
func Final(s State) bool { return s == Live || s == Failed || s == Canceled }

// Scope changes: a concept round is valid from these states.
var conceptFrom = []State{Asking, ConceptReady, Approved, Building, WaitingForOwner}

// MaxRounds is how many rounds an initiative holds.
const MaxRounds = 50
