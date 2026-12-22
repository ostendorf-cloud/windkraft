// SPDX-License-Identifier: Elastic-2.0

package hosts_test

import (
	"context"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts"
)

func TestRunSaysAlreadyDoneOnlyWhenNothingWasApplied(t *testing.T) {
	tests := []struct {
		name string
		// done is whether the step holds before the apply, and works whether it holds after it.
		done, works, keep bool
		message, want     string
	}{
		{name: "nothing to apply", done: true, message: "In place (already done).", want: "In place (already done)."},
		{name: "applied", works: true, message: "In place (already done).", want: "In place."},
		{name: "applied, text in the middle", works: true, message: "In place (already done). A note.", want: "In place. A note."},
		{name: "applied, message is kept", works: true, keep: true, message: "Running (already done).", want: "Running (already done)."},
		{name: "second check fails", message: "Not in place (already done).", want: "Not in place (already done)."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			applied := false
			st := hosts.Step{
				Key: "step",
				Check: func(context.Context, *hosts.Session) (bool, string, error) {
					return tt.done || applied && tt.works, tt.message, nil
				},
				Apply:       func(context.Context, *hosts.Session) error { applied = true; return nil },
				KeepMessage: tt.keep,
			}
			var steps []gen.HostStep
			hosts.Run(t.Context(), []hosts.Step{st}, &hosts.Session{}, time.Now, func(s []gen.HostStep) { steps = s })
			if got := steps[0].Message; got != tt.want {
				t.Errorf("message = %q, want %q", got, tt.want)
			}
		})
	}
}
