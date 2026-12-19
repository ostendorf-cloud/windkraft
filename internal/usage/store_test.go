// SPDX-License-Identifier: Elastic-2.0

package usage_test

import (
	"os"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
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
	runner := insert(`INSERT INTO runners (name, account, enabled, token_hash) VALUES ('r', 'acc', true, sha256('x'::bytea)) RETURNING id`)
	project := insert(`INSERT INTO projects (name, repository_url, workflow_id) VALUES ('p', 'https://github.com/o/r', $1) RETURNING id`, wf)
	task := insert(`INSERT INTO tasks (project_id, title, state, created_by) VALUES ($1, 'A task', 'new', 'agent') RETURNING id`, project)
	session := insert(`INSERT INTO sessions (task_id, step_key, step_name, runner_id, agent_profile, agent_type, model, arguments)
		VALUES ($1, 'implement', 'Implement', $2, 'p', 'claude', 'm', '{}') RETURNING id`, task, runner)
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
	store := usage.NewStore(pool)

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
	want := usage.Totals{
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
	store := usage.NewStore(pool)

	if n, err := store.Record(t.Context(), run, nil); err != nil || n != 0 {
		t.Errorf("Record(nil) = %d, %v", n, err)
	}
	got, err := store.Totals(t.Context(), run)
	if err != nil {
		t.Fatalf("Totals: %v", err)
	}
	if diff := cmp.Diff(usage.Totals{Models: []string{}}, got); diff != "" {
		t.Errorf("totals mismatch (-want +got):\n%s", diff)
	}
}

func TestRecordForAnUnknownRunFails(t *testing.T) {
	t.Parallel()
	store := usage.NewStore(newPool(t))
	if _, err := store.Record(t.Context(), uuid.New(), []usage.Event{event("req_1", "m", 1, 1, nil)}); err == nil {
		t.Error("Record stored a request for a run that does not exist")
	}
}
