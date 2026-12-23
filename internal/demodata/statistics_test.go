// SPDX-License-Identifier: Elastic-2.0

package demodata_test

import (
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/activity"
	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// Every section of the view "Results" shows something on a test instance.
func TestLoadFillsTheStatistics(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	mustLoad(t, pool)

	now := time.Now()
	answer, err := activity.NewHandlers(activity.New(pool, 0), time.Now).GetRunStatistics(t.Context(), gen.GetRunStatisticsRequestObject{
		Params: gen.GetRunStatisticsParams{From: now.Add(-90 * 24 * time.Hour), To: now},
	})
	if err != nil {
		t.Fatalf("GetRunStatistics: %v", err)
	}
	got, ok := answer.(gen.GetRunStatistics200JSONResponse)
	if !ok || got.Findings == nil {
		t.Fatalf("answer = %#v", answer)
	}
	r := got.Totals.Returns
	for name, n := range map[string]int64{
		"returns for a finding": r.Finding, "returns for a red check": r.RedCheck, "returns for a conflict": r.Conflict,
		"returns without a reason": r.NotRecorded, "first results": got.Totals.FirstPass.Cases,
		"failed runs": got.Totals.FailedRuns, "repeated runs": got.Totals.Repeated.Total.Runs, "checks": int64(len(got.Checks)),
		"duplicates": got.Findings.Rejected.Duplicate, "not wanted": got.Findings.Rejected.NotWanted,
		"rejected without a reason": got.Findings.Rejected.NotRecorded,
	} {
		if n == 0 {
			t.Errorf("the demo data shows no %s", name)
		}
	}
}
