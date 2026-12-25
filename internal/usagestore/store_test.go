// SPDX-License-Identifier: Elastic-2.0

package usagestore_test

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Run(m))
}

// seedRun inserts a project, a task, a runner, a session and a run, and
// returns the id of the run.
func seedRun(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	insert := func(sql string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := pool.QueryRow(t.Context(), sql, args...).Scan(&id); err != nil {
			t.Fatalf("seed %q: %v", sql, err)
		}
		return id
	}
	wf := insert(`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{}]}') RETURNING id`)
	runner := insert(`INSERT INTO runners (name, enabled, token_hash) VALUES ('r', true, sha256('x'::bytea)) RETURNING id`)
	project := insert(`INSERT INTO projects (name, repository_url, workflow_id) VALUES ('p', 'https://github.com/o/r', $1) RETURNING id`, wf)
	task := insert(`INSERT INTO tasks (project_id, title, state, created_by) VALUES ($1, 'A task', 'new', 'agent') RETURNING id`, project)
	session := insert(`INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model)
		VALUES ($1, 'implement', 'Implement', $2, 'p', 'claude', 'm') RETURNING id`, task, runner)
	return insert(`INSERT INTO runs (session_id, attempt, state) VALUES ($1, 1, 'running') RETURNING id`, session)
}

func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func event(id, model string, input, output int64, cost *int64) usage.Event {
	return usage.Event{
		RequestID: id, Model: model, InputTokens: input, OutputTokens: output,
		CacheReadTokens: 10, CacheCreationTokens: 20, CostMicros: cost,
		OccurredAt: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC),
	}
}

func TestRecordIsIdempotentAndSums(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	run := seedRun(t, pool)
	store := usagestore.New(pool)

	first := []usage.Event{event("req_1", "claude-haiku-5-5", 2, 4, ptr(871)), event("req_2", "claude-opus-5", 100, 50, nil)}
	if n, err := store.Record(t.Context(), run, first); err != nil || n != 2 {
		t.Fatalf("Record = %d, %v, want 2 new", n, err)
	}
	// The same export again, and one request twice inside a batch.
	again := append([]usage.Event{event("req_3", "claude-haiku-5-5", 1, 1, ptr(5)), event("req_3", "claude-haiku-5-5", 1, 1, ptr(5))}, first...)
	if n, err := store.Record(t.Context(), run, again); err != nil || n != 1 {
		t.Fatalf("second Record = %d, %v, want 1 new", n, err)
	}

	got, err := store.Totals(t.Context(), run)
	if err != nil {
		t.Fatalf("Totals: %v", err)
	}
	want := usagestore.Totals{
		Requests: 3, CostedRequests: 2, InputTokens: 103, OutputTokens: 55,
		CacheReadTokens: 30, CacheCreationTokens: 60, CostMicros: 876,
		Models: []string{"claude-haiku-5-5", "claude-opus-5"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("totals mismatch (-want +got):\n%s", diff)
	}
}

func TestRecordOfNothingAndTotalsOfAnEmptyRun(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	run := seedRun(t, pool)
	store := usagestore.New(pool)

	if n, err := store.Record(t.Context(), run, nil); err != nil || n != 0 {
		t.Errorf("Record(nil) = %d, %v", n, err)
	}
	got, err := store.Totals(t.Context(), run)
	if err != nil {
		t.Fatalf("Totals: %v", err)
	}
	if diff := cmp.Diff(usagestore.Totals{Models: []string{}}, got); diff != "" {
		t.Errorf("totals mismatch (-want +got):\n%s", diff)
	}
}

func TestRecordForAnUnknownRunFails(t *testing.T) {
	t.Parallel()
	store := usagestore.New(newPool(t))
	if _, err := store.Record(t.Context(), uuid.New(), []usage.Event{event("req_1", "m", 1, 1, nil)}); err == nil {
		t.Error("Record stored a request for a run that does not exist")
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
	pool := newPool(t)
	run := seedRun(t, pool)
	store := usagestore.New(pool)

	report := usage.Report{
		Requests: 2, CostedRequests: 1, InputTokens: 102, OutputTokens: 54, CostMicros: 871,
		Models: []string{"claude-haiku-5-5", "claude-opus-5"},
		Events: []usage.Event{event("req_1", "claude-haiku-5-5", 2, 4, ptr(871)), event("req_2", "claude-opus-5", 100, 50, nil)},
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
	var rows int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM usage_events WHERE run_id = $1`, run).Scan(&rows); err != nil || rows != 2 {
		t.Errorf("stored requests = %d, %v, want 2", rows, err)
	}
}

func TestRecordRunRefusesAnInvalidReport(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	run := seedRun(t, pool)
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
	if requests, _, _ := runUsage(t, pool, run); requests != nil {
		t.Errorf("an invalid report set the usage to %d", *requests)
	}
}

func TestExpireDeletesOldRequestsAndKeepsTheSums(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	run := seedRun(t, pool)
	store := usagestore.New(pool)

	old := event("old", "m", 5, 5, ptr(1))
	old.OccurredAt = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	fresh := event("fresh", "m", 7, 7, ptr(2))
	report := usage.Report{
		Requests: 2, CostedRequests: 2, InputTokens: 12, OutputTokens: 12, CostMicros: 3,
		Models: []string{"m"}, Events: []usage.Event{old, fresh},
	}
	if err := store.RecordRun(t.Context(), run, report); err != nil {
		t.Fatalf("RecordRun: %v", err)
	}
	n, err := store.Expire(t.Context(), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || n != 1 {
		t.Fatalf("Expire = %d, %v, want 1", n, err)
	}
	got, err := store.Totals(t.Context(), run)
	if err != nil || got.Requests != 1 {
		t.Errorf("stored requests = %d, %v, want 1", got.Requests, err)
	}
	if requests, input, _ := runUsage(t, pool, run); requests == nil || *requests != 2 || *input != 12 {
		t.Errorf("the sums at the run changed: %v, %v", requests, input)
	}
}
func ptr(n int64) *int64 { return &n }

func TestRecordRunKeepsTheTokensOfAnUnknownModel(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	run := seedRun(t, pool)
	store := usagestore.New(pool)
	e := event("codex-1", "", 120, 30, nil)
	report := usage.Report{Requests: 1, InputTokens: 120, OutputTokens: 30, Events: []usage.Event{e}}
	if err := store.RecordRun(t.Context(), run, report); err != nil {
		t.Fatalf("RecordRun: %v", err)
	}
	got, err := store.Totals(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	if got.Requests != 1 || got.CostedRequests != 0 || got.InputTokens != 120 || len(got.Models) != 0 {
		t.Errorf("totals %+v", got)
	}
}
