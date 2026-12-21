// SPDX-License-Identifier: Elastic-2.0

package initiative_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/initiative"
)

func TestSystemMoveAllowedOnlyForTheSystemRows(t *testing.T) {
	t.Parallel()
	states := []initiative.State{
		initiative.Asking, initiative.ConceptReady, initiative.Approved, initiative.Building,
		initiative.WaitingForOwner, initiative.Live, initiative.Failed, initiative.Canceled,
	}
	// The rows of the table in the plan that only the system changes.
	allowed := map[[2]initiative.State]bool{
		{initiative.Approved, initiative.Building}:        true,
		{initiative.Building, initiative.WaitingForOwner}: true,
		{initiative.WaitingForOwner, initiative.Building}: true,
		{initiative.Building, initiative.Live}:            true,
		{initiative.Approved, initiative.Failed}:          true,
		{initiative.Building, initiative.Failed}:          true,
		{initiative.WaitingForOwner, initiative.Failed}:   true,
	}
	for _, from := range states {
		for _, to := range states {
			if got, want := initiative.SystemMoveAllowed(from, to), allowed[[2]initiative.State{from, to}]; got != want {
				t.Errorf("%s -> %s: allowed = %v, want %v", from, to, got, want)
			}
		}
	}
}

func TestFinalStates(t *testing.T) {
	t.Parallel()
	for state, want := range map[initiative.State]bool{
		initiative.Asking: false, initiative.ConceptReady: false, initiative.Approved: false, initiative.Building: false,
		initiative.WaitingForOwner: false, initiative.Live: true, initiative.Failed: true, initiative.Canceled: true,
	} {
		if got := initiative.Final(state); got != want {
			t.Errorf("Final(%s) = %v, want %v", state, got, want)
		}
	}
}
