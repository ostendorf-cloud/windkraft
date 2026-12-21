// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func TestCheckCycles(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		edges []engine.Edge
		want  []int64
	}{
		{"no edges", nil, nil},
		{"a chain", []engine.Edge{{From: 1, To: 2}, {From: 2, To: 3}}, nil},
		{"a diamond is no cycle", []engine.Edge{{From: 1, To: 2}, {From: 1, To: 3}, {From: 2, To: 4}, {From: 3, To: 4}}, nil},
		{"a link to itself", []engine.Edge{{From: 5, To: 5}}, []int64{5, 5}},
		{"two tasks wait on each other", []engine.Edge{{From: 12, To: 14}, {From: 14, To: 12}}, []int64{12, 14, 12}},
		{
			"a cycle through an existing task",
			[]engine.Edge{{From: 20, To: 3}, {From: 3, To: 9}, {From: 9, To: 21}, {From: 21, To: 20}},
			[]int64{3, 9, 21, 20, 3},
		},
		{"a cycle behind a chain", []engine.Edge{{From: 1, To: 2}, {From: 2, To: 3}, {From: 3, To: 2}}, []int64{2, 3, 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, engine.CheckCycles(tt.edges)); diff != "" {
				t.Errorf("cycle (-want +got):\n%s", diff)
			}
		})
	}
}
