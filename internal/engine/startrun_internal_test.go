// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"fmt"
	"slices"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// The repository of the global records must not fall to the limit of the list.
func TestTheGlobalRepositoryStaysAmongTheReadonlyOnes(t *testing.T) {
	t.Parallel()
	var others []ReadonlyRepository
	for i := range wire.MaxReadonlyRepositories {
		others = append(others, ReadonlyRepository{URL: fmt.Sprintf("https://github.com/example/r%03d", i), DefaultBranch: "main"})
	}
	global := ReadonlyRepository{URL: "https://github.com/example/records", DefaultBranch: "trunk"}
	listed := ReadonlyRepository{URL: "git@github.com:Example/Records.git", DefaultBranch: "other"}
	for name, list := range map[string][]ReadonlyRepository{
		"cut off before": slices.Clone(others),
		"listed last":    append(slices.Clone(others), listed),
	} {
		got := withRepository(list, global)
		if len(got) != wire.MaxReadonlyRepositories || got[0] != global || slices.Contains(got, listed) {
			t.Errorf("%s: %d entries, first %+v", name, len(got), got[0])
		}
	}
}
