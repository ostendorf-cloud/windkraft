// SPDX-License-Identifier: Elastic-2.0

package usagereview

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/activity"
	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// Full lists with the longest names fit the bound, and the signals left out are
// the smallest ones, with their number stated.
func TestTheInputStaysWithinItsBound(t *testing.T) {
	t.Parallel()
	// Four bytes each, cut to 80.
	long := strings.Repeat("𝔸", 200)
	review := activity.Review{Signals: map[string]*activity.Signal{}, Tasks: map[uuid.UUID]activity.ReviewTask{}, Returns: map[string]int64{}, Checks: map[string]*activity.CheckTotals{}}
	accounts := map[string]int64{}
	tasks := map[uuid.UUID]int64{}
	for i := range 3 {
		id := uuid.New()
		accounts[fmt.Sprint(i)+long] = 1
		tasks[id] = 1
		review.Tasks[id] = activity.ReviewTask{ID: id, Number: int64(i), Title: long}
	}
	for i := range 40 {
		review.Signals[fmt.Sprintf("failed:%02d", i)] = &activity.Signal{Runs: 1, Tokens: activity.Tokens{Input: int64(1000 - i)}, Accounts: accounts, Tasks: tasks}
	}
	for i := range 15 {
		review.Checks[fmt.Sprintf("%02d%s", i, long)] = &activity.CheckTotals{Failed: 1}
	}
	n := gen.UsageReviewNumbers{Totals: gen.UsageReviewRow{Id: "totals"}, Counts: counts(review)}
	n.Signals, n.MissingSignals = signals(review, 100000, nil)
	if len(n.Signals) != maxSignals || n.MissingSignals != 10 || n.Signals[0].Id != "failed:00" {
		t.Fatalf("%d signals, %d missing", len(n.Signals), n.MissingSignals)
	}
	full := make([]gen.UsageReviewRow, maxSteps)
	for i := range full {
		full[i] = gen.UsageReviewRow{Id: fmt.Sprintf("step:%d", i), Name: ptr(cut(long)), TotalTokens: ptr(int64(1e12))}
	}
	n.Accounts, n.Steps, n.Projects, n.Tasks = full[:maxAccounts], full, full[:maxProjects], full[:maxTasks]
	if err := bound(&n); err != nil {
		t.Fatal(err)
	}
	raw, err := engine.EncodeUsageNumbers(n)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > MaxInputBytes {
		t.Errorf("%d bytes", len(raw))
	}
	if n.MissingSignals != 40-len(n.Signals) || n.Signals[0].Id != "failed:00" {
		t.Errorf("%d signals, %d missing", len(n.Signals), n.MissingSignals)
	}
	checks := 0
	for _, r := range n.Counts {
		if strings.HasPrefix(r.Id, "check:") {
			checks++
		}
	}
	if checks > maxChecks {
		t.Errorf("%d checks", checks)
	}
}
