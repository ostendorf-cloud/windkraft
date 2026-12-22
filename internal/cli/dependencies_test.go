// SPDX-License-Identifier: Elastic-2.0

package cli_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

func TestChangedDependencies(t *testing.T) {
	t.Parallel()
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	current := []gen.TaskDependency{{Id: a, Number: 12}, {Id: b, Number: 13}}
	for name, tc := range map[string]struct {
		add    []uuid.UUID
		remove []string
		want   []uuid.UUID
	}{
		"add":              {add: []uuid.UUID{c, a, c}, want: []uuid.UUID{a, b, c}},
		"remove by number": {remove: []string{"#12"}, want: []uuid.UUID{b}},
		"remove by ID":     {remove: []string{b.String()}, want: []uuid.UUID{a}},
		"remove all":       {remove: []string{"12", "13"}, want: []uuid.UUID{}},
	} {
		if got := cli.ChangedDependencies(current, tc.add, tc.remove); !slices.Equal(got, tc.want) || got == nil {
			t.Errorf("%s = %v, want %v", name, got, tc.want)
		}
	}
	if got := cli.NotLinked(current, []string{"12", "#99"}); got != "#99" {
		t.Errorf("NotLinked = %q", got)
	}
}
