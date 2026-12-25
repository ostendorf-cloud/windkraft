// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"slices"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestTheStopsForAPersonThatASwitchTakesAway(t *testing.T) {
	t.Parallel()
	yes := true
	check := func(key string, action gen.CheckAction) gen.Step {
		return gen.Step{Key: key, Name: key, Check: &gen.CheckStep{Action: action}}
	}
	wait, merge := check("wait", gen.WaitForMerge), check("merge", gen.MergePullRequest)
	skipped := wait
	skipped.SkipForUserTasks = &yes
	ci := check("wait", gen.WaitForCi)
	for _, c := range []struct {
		name           string
		current, next  []gen.Step
		removed, added []string
	}{
		{name: "the wait stays", current: []gen.Step{wait}, next: []gen.Step{wait}},
		{name: "the wait is gone", current: []gen.Step{wait}, removed: []string{"wait"}},
		{name: "the step waits for something else", current: []gen.Step{wait}, next: []gen.Step{ci}, removed: []string{"wait"}},
		{name: "a task of a person skips the wait", current: []gen.Step{wait}, next: []gen.Step{skipped}, removed: []string{"wait"}},
		{name: "merges before the wait", current: []gen.Step{wait}, next: []gen.Step{merge, wait}, added: []string{"merge"}},
		{name: "ended at the open pull request", next: []gen.Step{merge}, added: []string{"merge"}},
		{name: "merged before", current: []gen.Step{merge}, next: []gen.Step{merge}},
		{name: "a person merges now", current: []gen.Step{merge}, next: []gen.Step{wait}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := removedPersonSteps(c.current, c.next); !slices.Equal(got, c.removed) {
				t.Errorf("removed = %v, want %v", got, c.removed)
			}
			if got := addedMergeSteps(c.current, c.next); !slices.Equal(got, c.added) {
				t.Errorf("added = %v, want %v", got, c.added)
			}
		})
	}
}
