// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestTheLevelOfAResultOfATurn(t *testing.T) {
	t.Parallel()
	task := uuid.New()
	for name, c := range map[string]struct {
		operation string
		body      map[string]any
		valid     bool
	}{
		"set a level":            {opSetTaskLevel, map[string]any{"level": "urgent"}, true},
		"set an unknown level":   {opSetTaskLevel, map[string]any{"level": "loud"}, false},
		"pass on with a level":   {opPassOnTask, map[string]any{"reason": "Decide.", "level": "important"}, true},
		"pass on without one":    {opPassOnTask, map[string]any{"reason": "Decide."}, true},
		"pass on, unknown level": {opPassOnTask, map[string]any{"reason": "Decide.", "level": "loud"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := checkActions([]gen.OrchestratorTurnAction{
				{Operation: c.operation, TaskId: &task, Body: c.body, Reason: "Work stands still."},
			}, nil)
			if (err == nil) != c.valid {
				t.Errorf("error = %v, want valid %v", err, c.valid)
			}
		})
	}
}
