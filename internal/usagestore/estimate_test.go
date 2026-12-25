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

// sumsOfRun reads "costed/estimated/micros" of a run.
func sumsOfRun(t *testing.T, pool *pgxpool.Pool, run uuid.UUID) string {
	t.Helper()
	var costed, estimated, micros int64
	if err := pool.QueryRow(t.Context(), `SELECT usage_costed_requests, usage_estimated_requests, usage_cost_micros FROM runs WHERE id = $1`, run).
		Scan(&costed, &estimated, &micros); err != nil {
		t.Fatalf("read the cost of the run: %v", err)
	}
	return fmt.Sprintf("%d/%d/%d", costed, estimated, micros)
}

// codexReport is a report as the Codex adapter sends it: tokens and no cost.
func codexReport(model string) usage.Report {
	r := usage.Report{}
	e := usage.Event{
		RequestID: "total", Model: model, InputTokens: 1000, CacheReadTokens: 10000, OutputTokens: 500,
		OccurredAt: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC),
	}
	r.Add(e)
	r.Events = []usage.Event{e}
	return r
}

func TestRecordRunEstimatesAMissingCost(t *testing.T) {
	t.Parallel()
	mixed := codexReport("gpt-6.3-astra")
	reported := mixed.Events[0]
	reported.RequestID, reported.CostMicros = "reported", ptr(700)
	mixed.Add(reported)
	mixed.Events = append(mixed.Events, reported)

	onlyReported := usage.Report{}
	onlyReported.Add(reported)
	onlyReported.Events = []usage.Event{reported}

	for name, tt := range map[string]struct {
		report usage.Report
		want   string
	}{
		"a Codex report":        {codexReport("gpt-6.3-astra"), "1/1/32000"},
		"a reported cost stays": {onlyReported, "1/0/700"},
		"only the empty one":    {mixed, "2/1/32700"},
		"a model without price": {codexReport("gemini-4-argon"), "0/0/0"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pool := newPool(t)
			run := seedRun(t, pool)
			store := usagestore.New(pool)
			events := append([]usage.Event(nil), tt.report.Events...)
			// The second report is the same frame again: it changes nothing.
			for range 2 {
				if err := store.RecordRun(t.Context(), run, tt.report); err != nil {
					t.Fatalf("RecordRun: %v", err)
				}
				if got := sumsOfRun(t, pool, run); got != tt.want {
					t.Errorf("costed/estimated/micros = %s, want %s", got, tt.want)
				}
			}
			if diff := cmp.Diff(events, tt.report.Events); diff != "" {
				t.Errorf("RecordRun changed the events of the caller (-before +after):\n%s", diff)
			}
			var marked, stored int64
			if err := pool.QueryRow(t.Context(), `SELECT count(*) FILTER (WHERE cost_estimated), COALESCE(sum(cost_micros), 0)
				FROM usage_events WHERE run_id = $1`, run).Scan(&marked, &stored); err != nil {
				t.Fatal(err)
			}
			if got := sumsOfRun(t, pool, run); got != fmt.Sprintf("%d/%d/%d", tt.report.CostedRequests+marked, marked, stored) {
				t.Errorf("the requests hold %d estimates of %d micros, the run %s", marked, stored, got)
			}
		})
	}
}

// The estimated cost of a Codex run counts against the budget of its account and
// against the cost limit of its task.
func TestEstimatedCostReachesBudgetAndTaskLimit(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	run := seedRun(t, pool)
	store := usagestore.New(pool)
	now := time.Now()
	var task uuid.UUID
	if err := pool.QueryRow(t.Context(), `UPDATE runs r SET state = 'succeeded', ended_at = $2, account = 'codex' FROM sessions s
		WHERE s.id = r.session_id AND r.id = $1 RETURNING s.task_id`, run, now).Scan(&task); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceBudgets(t.Context(), []usagestore.Budget{{Account: "codex", DailyMicros: ptr(30_000)}}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordRun(t.Context(), run, codexReport("gpt-6.3-astra")); err != nil {
		t.Fatal(err)
	}
	over, err := store.OverBudget(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	if stop := over["codex"]; stop.SpentMicros != 32_000 {
		t.Errorf("stops = %+v, want one of codex at 32000 micros", over)
	}
	state, err := store.TaskLimitState(t.Context(), task, usagestore.Limits{CostMicros: ptr(30_000)})
	if err != nil {
		t.Fatal(err)
	}
	if !state.Reached || state.Kind != usagestore.LimitCost || state.Used.CostMicros != 32_000 {
		t.Errorf("limit state = %+v, want the cost limit reached at 32000 micros", state)
	}
}
