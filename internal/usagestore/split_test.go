// SPDX-License-Identifier: Elastic-2.0

package usagestore_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/usage"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// splitOfRun reads "requests/input/output/read/write/saved" of a run.
func splitOfRun(t *testing.T, pool *pgxpool.Pool, run uuid.UUID) string {
	t.Helper()
	var n [6]int64
	if err := pool.QueryRow(t.Context(), `SELECT usage_split_requests, usage_input_cost_micros, usage_output_cost_micros,
		usage_cache_read_cost_micros, usage_cache_write_cost_micros, usage_cache_saved_micros FROM runs WHERE id = $1`, run).
		Scan(&n[0], &n[1], &n[2], &n[3], &n[4], &n[5]); err != nil {
		t.Fatalf("read the split of the run: %v", err)
	}
	return fmt.Sprintf("%d/%d/%d/%d/%d/%d", n[0], n[1], n[2], n[3], n[4], n[5])
}

func TestRecordRunSplitsTheCost(t *testing.T) {
	t.Parallel()
	when := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	reported := usage.Event{
		RequestID: "reported", Model: "claude-haiku-5-5", InputTokens: 2, CacheReadTokens: 3546, CacheCreationTokens: 4168,
		OutputTokens: 4, CostMicros: ptr(871), OccurredAt: when,
	}
	estimated := usage.Event{RequestID: "estimated", Model: "gpt-6.3-astra", InputTokens: 1000, CacheReadTokens: 10000, OutputTokens: 500, OccurredAt: when}
	unpriced := usage.Event{RequestID: "unpriced", Model: "gemini-4-argon", InputTokens: 10, CostMicros: ptr(50), OccurredAt: when}
	report := func(events ...usage.Event) usage.Report {
		r := usage.Report{}
		for _, e := range events {
			r.Add(e)
		}
		r.Events = events
		return r
	}
	for name, tt := range map[string]struct {
		report usage.Report
		want   string
	}{
		"a reported cost":            {report(reported), "1/0/2/36/833/-97"},
		"an estimated cost":          {report(estimated), "1/8000/20000/4000/0/76000"},
		"one model without a price":  {report(reported, estimated, unpriced), "2/8000/20002/4036/833/75903"},
		"only a model without price": {report(unpriced), "0/0/0/0/0/0"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pool := newPool(t)
			run := seedRun(t, pool)
			store := usagestore.New(pool)
			// The second report is the same frame again: it changes nothing.
			for range 2 {
				if err := store.RecordRun(t.Context(), run, tt.report); err != nil {
					t.Fatalf("RecordRun: %v", err)
				}
				if got := splitOfRun(t, pool, run); got != tt.want {
					t.Errorf("split = %s, want %s", got, tt.want)
				}
			}
		})
	}
}

func TestCacheShare(t *testing.T) {
	t.Parallel()
	if got, ok := (usagestore.Sums{InputTokens: 100, CacheReadTokens: 40, CacheCreationTokens: 10, OutputTokens: 1000}).CacheShare(); !ok || got != 40.0/150 {
		t.Errorf("share = %v, %v; want %v", got, ok, 40.0/150)
	}
	if got, ok := (usagestore.Sums{OutputTokens: 5}).CacheShare(); ok {
		t.Errorf("output alone has the share %v", got)
	}
}

// The groups of a report and of a series are the sums of their rows.
func TestGroupsAddUpTheRows(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	seedReport(w)
	store := usagestore.New(w.pool)
	sum := func(groups []usagestore.GroupSums) (runs, input, cost int64) {
		for _, g := range groups {
			runs, input, cost = runs+g.Runs, input+g.InputTokens, cost+g.CostMicros
		}
		return runs, input, cost
	}
	for _, group := range []usagestore.Group{usagestore.GroupProject, usagestore.GroupAccount, usagestore.GroupModel, usagestore.GroupTask} {
		rep, err := store.Report(t.Context(), day(12, 1), day(12, 3), group, usagestore.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		ser, err := store.Series(t.Context(), day(12, 1), day(12, 3), usagestore.Bucket1h, group, usagestore.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		for _, groups := range [][]usagestore.GroupSums{rep.Groups, ser.Groups} {
			runs, input, cost := sum(groups)
			if runs != rep.Totals.Runs || input != rep.Totals.InputTokens || cost != rep.Totals.CostMicros {
				t.Errorf("%s: groups add up to %d/%d/%d, totals %+v", group, runs, input, cost, rep.Totals)
			}
		}
		if diff := cmp.Diff(rep.Groups, ser.Groups); diff != "" {
			t.Errorf("%s: report and series differ (-report +series):\n%s", group, diff)
		}
	}
	rep, err := store.Report(t.Context(), day(12, 1), day(12, 3), usagestore.GroupAccount, usagestore.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	// Most tokens first: acc1 has 100+50 and more, acc2 the rest.
	if len(rep.Groups) != 2 || rep.Groups[0].Key != "acc1" || rep.Groups[1].Key != "acc2" {
		t.Errorf("groups = %+v", rep.Groups)
	}
	if rep, err = store.Report(t.Context(), day(12, 1), day(12, 3), usagestore.GroupNone, usagestore.Filter{}); err != nil || len(rep.Groups) != 0 {
		t.Errorf("groups without a group = %+v, %v", rep.Groups, err)
	}
}

func TestRangeNumbers(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	seedReport(w)
	// The run of 30 November is in the two days before 1 December, the one of 29
	// November too, the one of 28 November is not.
	w.run(runSpec{project: "beta", account: "acc2", model: "m2", endedAt: at(2026, 11, 29, 0, 0), usage: u(1, 7, 7, 7)})
	w.run(runSpec{project: "beta", account: "acc2", model: "m2", endedAt: at(2026, 11, 28, 23, 59), usage: u(1, 1000, 1000, 1000)})
	// A run that failed and is a repeat of its step counts once.
	w.run(runSpec{project: "alpha", task: "again", stepKey: "make", account: "acc1", state: "failed", endedAt: at(2026, 12, 1, 1, 0), usage: u(1, 1, 1, 10)})
	w.run(runSpec{project: "alpha", task: "again", stepKey: "make", account: "acc1", state: "failed", endedAt: at(2026, 12, 1, 2, 0), usage: u(1, 1, 1, 200)})
	store := usagestore.New(w.pool)
	got, err := store.RangeNumbers(t.Context(), day(12, 1), day(12, 3), usagestore.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if got.PreviousFrom != day(11, 29) || got.PreviousTo != day(12, 1) {
		t.Errorf("previous range %s to %s", got.PreviousFrom, got.PreviousTo)
	}
	if got.Previous.Runs != 2 || got.Previous.CostMicros != 16 {
		t.Errorf("previous = %+v", got.Previous)
	}
	if got.FailedRuns != 2 || got.FailedCostMicros != 210 {
		t.Errorf("failed or repeated: %d runs for %d", got.FailedRuns, got.FailedCostMicros)
	}
	account := "acc2"
	filtered, err := store.RangeNumbers(t.Context(), day(12, 1), day(12, 3), usagestore.Filter{Account: &account})
	if err != nil {
		t.Fatal(err)
	}
	if filtered.Previous.Runs != 1 || filtered.Previous.CostMicros != 7 || filtered.FailedRuns != 0 {
		t.Errorf("filtered = %+v", filtered)
	}
}
