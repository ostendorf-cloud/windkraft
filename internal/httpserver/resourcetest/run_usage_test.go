// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

func startUsageRun(t *testing.T) (*schedEnv, engine.RunStart, uuid.UUID) {
	t.Helper()
	e := newSchedEnv(t)
	workflow := e.workflow("flow", "build")
	project := e.project("shop", workflow.Id)
	runner := e.runnerOf("runner", "personal", 1, true)
	return e, e.startOne(project.Id, "Measure usage"), runner
}

func event(id, model string, input, output int64, cost *int64) usage.Event {
	return usage.Event{
		RequestID: id, Model: model, InputTokens: input, OutputTokens: output,
		CacheReadTokens: 10, CacheCreationTokens: 20, CostMicros: cost,
		OccurredAt: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC),
	}
}

func TestRecordRunEmpty(t *testing.T) {
	t.Parallel()
	pool, run := usageRun(t)
	if err := usagestore.New(pool).RecordRun(t.Context(), run, usage.Report{}); err != nil {
		t.Fatal(err)
	}
	requests, input, models := runUsage(t, pool, run)
	if requests == nil || *requests != 0 || input == nil || *input != 0 || models == nil || len(models) != 0 {
		t.Errorf("empty usage = %v %v %v", requests, input, models)
	}
}

func usageRun(t *testing.T) (*pgxpool.Pool, uuid.UUID) {
	t.Helper()
	e, start, _ := startUsageRun(t)
	return e.pool, start.RunID
}

func TestRecordRunForAnUnknownRunFails(t *testing.T) {
	t.Parallel()
	store := usagestore.New(newEnv(t).pool)
	report := usage.Report{Requests: 1, Events: []usage.Event{event("req_1", "m", 1, 1, nil)}}
	if err := store.RecordRun(t.Context(), uuid.Nil, report); err == nil || errors.Is(err, usagestore.ErrInvalid) {
		t.Errorf("unknown run with a valid event: %v", err)
	}
}

func runUsage(t *testing.T, pool *pgxpool.Pool, run uuid.UUID) (requests *int64, input *int64, models []string) {
	t.Helper()
	err := pool.QueryRow(t.Context(), `SELECT usage_requests, usage_input_tokens, usage_models FROM runs WHERE id = $1`, run).
		Scan(&requests, &input, &models)
	if err != nil {
		t.Fatalf("read the usage of the run: %v", err)
	}
	return requests, input, models
}

func TestRecordRunStoresOnceAndKeepsTheSums(t *testing.T) {
	t.Parallel()
	pool, run := usageRun(t)
	store := usagestore.New(pool)

	report := usage.Report{
		Requests: 2, CostedRequests: 1, InputTokens: 102, OutputTokens: 54, CacheReadTokens: 20, CacheCreationTokens: 40, CostMicros: 871,
		Models: []string{"claude-haiku-5-5", "claude-opus-5"},
		Events: []usage.Event{event("req_1", "claude-haiku-5-5", 2, 4, ptr(int64(871))), event("req_2", "claude-opus-5", 100, 50, nil)},
	}
	if err := store.RecordRun(t.Context(), run, report); err != nil {
		t.Fatalf("RecordRun: %v", err)
	}
	// The same frame again, and a frame with other numbers: the first stays.
	if err := store.RecordRun(t.Context(), run, report); err != nil {
		t.Fatalf("RecordRun again: %v", err)
	}
	other := usage.Report{Requests: 9, InputTokens: 999, Models: []string{"x"}}
	if err := store.RecordRun(t.Context(), run, other); err != nil {
		t.Fatalf("RecordRun other: %v", err)
	}
	requests, input, models := runUsage(t, pool, run)
	if requests == nil || *requests != 2 || input == nil || *input != 102 {
		t.Errorf("sums = %v, %v, want 2 and 102", requests, input)
	}
	if diff := cmp.Diff(report.Models, models); diff != "" {
		t.Errorf("models mismatch (-want +got):\n%s", diff)
	}
	var output, read, created int64
	if err := pool.QueryRow(t.Context(), "SELECT usage_output_tokens, usage_cache_read_tokens, usage_cache_creation_tokens FROM runs WHERE id=$1", run).Scan(&output, &read, &created); err != nil {
		t.Fatal(err)
	}
	if output != 54 || read != 20 || created != 40 {
		t.Errorf("output/read/created = %d/%d/%d", output, read, created)
	}
	var rows int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM usage_events WHERE run_id = $1`, run).Scan(&rows); err != nil || rows != 2 {
		t.Errorf("stored requests = %d, %v, want 2", rows, err)
	}
}

func TestRecordRunRefusesAnInvalidReport(t *testing.T) {
	t.Parallel()
	pool, run := usageRun(t)
	store := usagestore.New(pool)

	tooMany := make([]string, usage.MaxModels+1)
	for i := range tooMany {
		tooMany[i] = "m"
	}
	for name, r := range map[string]usage.Report{
		"negative tokens":  {Requests: 1, InputTokens: -1},
		"more costed":      {Requests: 1, CostedRequests: 2},
		"too many models":  {Requests: 1, Models: tooMany},
		"long model":       {Requests: 1, Models: []string{strings.Repeat("m", usage.MaxModelLength+1)}},
		"empty request id": {Requests: 1, Events: []usage.Event{event("", "m", 1, 1, nil)}},
		"more events":      {Requests: 1, Events: []usage.Event{event("a", "m", 1, 1, nil), event("b", "m", 1, 1, nil)}},
	} {
		if err := store.RecordRun(t.Context(), run, r); !errors.Is(err, usagestore.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	var rows int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM usage_events WHERE run_id=$1", run).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("requests after refused reports = %d, %v", rows, err)
	}
	if requests, _, _ := runUsage(t, pool, run); requests != nil {
		t.Errorf("an invalid report set the usage to %d", *requests)
	}
}

func TestRecordRunKeepsTheTokensOfAnUnknownModel(t *testing.T) {
	t.Parallel()
	pool, run := usageRun(t)
	store := usagestore.New(pool)
	e := event("codex-1", "", 120, 30, nil)
	report := usage.Report{Requests: 1, InputTokens: 120, OutputTokens: 30, Events: []usage.Event{e}}
	if err := store.RecordRun(t.Context(), run, report); err != nil {
		t.Fatalf("RecordRun: %v", err)
	}
	var input, output int64
	var cost *int64
	if err := pool.QueryRow(t.Context(), "SELECT input_tokens,output_tokens,cost_micros FROM usage_events WHERE run_id=$1", run).Scan(&input, &output, &cost); err != nil {
		t.Fatal(err)
	}
	requests, _, models := runUsage(t, pool, run)
	if requests == nil || *requests != 1 || input != 120 || output != 30 || cost != nil || len(models) != 0 {
		t.Errorf("unexpected unknown model usage %v %v %v %v", input, output, cost, models)
	}
}

func TestExpireDeletesOldSamplesAndRequests(t *testing.T) {
	t.Parallel()
	e, start, runner := startUsageRun(t)
	pool, run := e.pool, start.RunID
	store := usagestore.New(pool)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	cut := now.Add(-365 * 24 * time.Hour)

	for _, at := range []time.Time{cut.Add(-48 * time.Hour), cut.Add(-time.Minute), cut.Add(time.Hour), now} {
		if err := store.RecordRunnerSample(t.Context(), runner, at, usagestore.Sample{CPUPercent: ptr(1.0)}); err != nil {
			t.Fatalf("record: %v", err)
		}
	}
	old, fresh := event("old", "m", 1, 1, nil), event("fresh", "m", 1, 1, nil)
	old.OccurredAt, fresh.OccurredAt = cut.Add(-time.Hour), cut.Add(time.Hour)
	report := usage.Report{Events: []usage.Event{old, fresh}}
	report.Add(old)
	report.Add(fresh)
	if err := store.RecordRun(t.Context(), run, report); err != nil {
		t.Fatalf("record events: %v", err)
	}

	n, err := store.Expire(t.Context(), cut)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if n != 3 {
		t.Errorf("Expire deleted %d rows, want 3 (2 samples, 1 request)", n)
	}
	var samples int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM runner_samples WHERE runner_id=$1 AND sampled_at >= $2", runner, cut).Scan(&samples); err != nil || samples != 2 {
		t.Errorf("fresh samples = %d, %v", samples, err)
	}
	var ids []string
	if err := pool.QueryRow(t.Context(), "SELECT array_agg(request_id) FROM usage_events WHERE run_id=$1", run).Scan(&ids); err != nil || len(ids) != 1 || ids[0] != "fresh" {
		t.Errorf("requests = %v, %v", ids, err)
	}
	if requests, input, _ := runUsage(t, pool, run); requests == nil || *requests != 2 || input == nil || *input != 2 {
		t.Errorf("run sums changed after expiry: %v %v", requests, input)
	}
}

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
		OutputTokens: 4, CostMicros: ptr(int64(871)), OccurredAt: when,
	}
	estimated := usage.Event{RequestID: "estimated", Model: "gpt-6.3-astra", InputTokens: 1000, CacheReadTokens: 10000, OutputTokens: 500, OccurredAt: when}
	unpriced := usage.Event{RequestID: "unpriced", Model: "gemini-4-argon", InputTokens: 10, CostMicros: ptr(int64(50)), OccurredAt: when}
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
			pool, run := usageRun(t)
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
