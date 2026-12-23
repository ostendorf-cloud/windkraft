// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestWorkLeft(t *testing.T) {
	for _, c := range []struct {
		runs, checks int
		want         string
	}{
		{0, 0, "the machine can be switched off"},
		{1, 0, "1 run left"},
		{0, 2, "2 checks left"},
		{3, 1, "3 runs and 1 check left"},
	} {
		if got := WorkLeft(gen.Runner{LiveRuns: c.runs, LiveChecks: c.checks}); got != c.want {
			t.Errorf("WorkLeft(%d, %d) = %q, want %q", c.runs, c.checks, got, c.want)
		}
	}
}
