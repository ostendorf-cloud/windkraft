// SPDX-License-Identifier: Elastic-2.0

package problem_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

func TestReasonIsInTheDetail(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		err          *problem.Error
		title, text  string
		detail, full string
	}{
		{
			name:   "conflict",
			err:    problem.Conflict("The name is taken."),
			title:  "The request conflicts with the current state",
			detail: "The name is taken.",
			text:   "The name is taken.",
			full:   "conflict: The name is taken.",
		},
		{
			name:   "invalid state",
			err:    problem.InvalidState("Switch it off instead."),
			title:  "The action is not valid in the current state",
			detail: "Switch it off instead.",
			text:   "Switch it off instead.",
			full:   "invalid_state: Switch it off instead.",
		},
		{
			name:  "without a reason",
			err:   problem.ErrConflict,
			title: "The resource changed in the meantime",
			text:  "The resource changed in the meantime",
			full:  "conflict: The resource changed in the meantime",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.err.Title != tt.title || tt.err.Detail != tt.detail {
				t.Errorf("title %q, detail %q, want %q and %q", tt.err.Title, tt.err.Detail, tt.title, tt.detail)
			}
			if got := tt.err.Reason(); got != tt.text {
				t.Errorf("Reason() = %q, want %q", got, tt.text)
			}
			if got := tt.err.Error(); got != tt.full {
				t.Errorf("Error() = %q, want %q", got, tt.full)
			}
		})
	}
}
