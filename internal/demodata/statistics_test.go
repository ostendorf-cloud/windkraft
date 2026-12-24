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

// Every table of the view "Orchestrator" shows something on a test instance.
func TestLoadFillsTheOrchestratorReport(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	mustLoad(t, pool)

	now := time.Now()
	got, err := activity.New(pool, 0).Orchestrator(t.Context(), now.Add(-24*time.Hour), now)
	if err != nil {
		t.Fatalf("Orchestrator: %v", err)
	}
	var alone, accepted, passedOn, declined, takenBack int64
	for _, d := range got.Decisions {
		alone, accepted, passedOn = alone+d.Alone, accepted+d.Accepted, passedOn+d.PassedOn
		declined, takenBack = declined+d.Declined, takenBack+d.TakenBack
	}
	for name, n := range map[string]int64{
		"sort turns": got.Turns[0].Turns, "decide turns": got.Turns[1].Turns, "runs with usage": got.Turns[1].RunsWithUsage,
		"actions done alone": alone, "accepted proposals": accepted, "tasks passed on": passedOn,
		"declined proposals": declined, "actions taken back": takenBack, "answered proposals": got.Answers.Proposals.Count,
		"answered questions": got.Answers.Questions.Count, "answered tasks passed on": got.Answers.PassedOn.Count,
	} {
		if n == 0 {
			t.Errorf("the demo data shows no %s", name)
		}
	}
}
