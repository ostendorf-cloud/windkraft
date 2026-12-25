// SPDX-License-Identifier: Elastic-2.0

package activity_test

import (
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/activity"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// The usage reports count failed or repeated runs with a query of their own.
// This ties its rule to the one of the statistics.
func TestUsageReportsCountFailedOrRepeatedRunsLikeTheStatistics(t *testing.T) {
	t.Parallel()
	w := newStats(t)
	w.seedMix()
	// Costs on every kind: a first run, a failed one, a repeat that failed too
	// and counts once, a repeat that succeeded, and a live run before a repeat.
	task := w.newTask("user", 30)
	w.agent(task, agentRun{step: "make", account: "a", outcome: "made", minute: 31, cost: 1})
	w.agent(task, agentRun{step: "judge", account: "a", state: "stopped", minute: 32, cost: 20})
	w.agent(task, agentRun{step: "judge", account: "b", state: "failed", failure: "exit_code", minute: 33, cost: 300})
	w.agent(task, agentRun{step: "judge", account: "a", outcome: "approve", minute: 34, cost: 4000})
	w.agent(task, agentRun{step: "make", account: "b", outcome: "made", minute: 35, cost: 50000})

	activities := activity.New(w.pool, 365*24*time.Hour)
	usage := usagestore.New(w.pool)
	account := "a"
	for name, tt := range map[string]struct {
		from, to int
		account  *string
	}{
		"everything":                    {from: 0, to: 1000},
		"one account":                   {from: 0, to: 1000, account: &account},
		"the first run is before it":    {from: 33, to: 1000},
		"a range with no run":           {from: 900, to: 1000},
		"a range that ends in the task": {from: 0, to: 33},
	} {
		runs, cost, err := activity.FailedOrRepeated(t.Context(), activities, at(tt.from), at(tt.to), activity.Filter{Account: tt.account})
		if err != nil {
			t.Fatal(err)
		}
		got, err := usage.RangeNumbers(t.Context(), at(tt.from), at(tt.to), usagestore.Filter{Account: tt.account})
		if err != nil {
			t.Fatal(err)
		}
		if got.FailedRuns != runs || got.FailedCostMicros != cost {
			t.Errorf("%s: the usage report counts %d runs for %d, the statistics %d for %d", name, got.FailedRuns, got.FailedCostMicros, runs, cost)
		}
		if name == "everything" && (runs == 0 || cost == 0) {
			t.Errorf("the statistics count %d runs for %d: the test proves nothing", runs, cost)
		}
	}
}
