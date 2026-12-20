// SPDX-License-Identifier: Elastic-2.0

package usagestore_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/usage"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

func seedRunner(t *testing.T, pool *pgxpool.Pool, name string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := pool.QueryRow(t.Context(),
		`INSERT INTO runners (name, account, enabled, token_hash) VALUES ($1, 'acc', true, sha256(convert_to($1::text, 'UTF8'))) RETURNING id`, name).Scan(&id)
	if err != nil {
		t.Fatalf("seed runner: %v", err)
	}
	return id
}

func f64(v float64) *float64 { return &v }

func sampleCount(t *testing.T, pool *pgxpool.Pool, runner uuid.UUID) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM runner_samples WHERE runner_id = $1`, runner).Scan(&n); err != nil {
		t.Fatalf("count samples: %v", err)
	}
	return n
}

func TestRunnerSeriesBucketsForEachRange(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	runner := seedRunner(t, pool, "r1")
	other := seedRunner(t, pool, "r2")
	store := usagestore.New(pool)
	to := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name   string
		window time.Duration
		bucket time.Duration
	}{
		{"1h", time.Hour, time.Minute},
		{"24h", 24 * time.Hour, 10 * time.Minute},
		{"7d", 7 * 24 * time.Hour, time.Hour},
		{"30d", 30 * 24 * time.Hour, 4 * time.Hour},
		{"365d", 365 * 24 * time.Hour, 48 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from := to.Add(-tc.window)
			// Two samples in the first bucket, one in the second, and one of another runner.
			at := from.Add(tc.bucket / 4)
			for i, s := range []usagestore.Sample{
				{CPUPercent: f64(10), MemoryUsedBytes: i64(100), MemoryTotalBytes: i64(1000), UptimeSeconds: i64(5)},
				{CPUPercent: f64(30), MemoryUsedBytes: i64(300), MemoryTotalBytes: i64(1000), UptimeSeconds: i64(65)},
			} {
				if err := store.RecordRunnerSample(t.Context(), runner, at.Add(time.Duration(i)*time.Second), s); err != nil {
					t.Fatalf("record: %v", err)
				}
			}
			if err := store.RecordRunnerSample(t.Context(), runner, from.Add(tc.bucket+time.Second), usagestore.Sample{DiskUsedBytes: i64(7), DiskTotalBytes: i64(9)}); err != nil {
				t.Fatalf("record: %v", err)
			}
			if err := store.RecordRunnerSample(t.Context(), other, at, usagestore.Sample{CPUPercent: f64(99)}); err != nil {
				t.Fatalf("record: %v", err)
			}

			got, err := store.RunnerSeries(t.Context(), runner, from, to, tc.bucket)
			if err != nil {
				t.Fatalf("RunnerSeries: %v", err)
			}
			if len(got) != 2 {
				t.Fatalf("points = %d, want 2: %+v", len(got), got)
			}
			if !got[0].At.Equal(from) || !got[1].At.Equal(from.Add(tc.bucket)) {
				t.Errorf("buckets start at %s and %s, want %s and %s", got[0].At, got[1].At, from, from.Add(tc.bucket))
			}
			if p := got[0]; p.CPUPercent == nil || *p.CPUPercent != 20 || p.MemoryUsedBytes == nil || *p.MemoryUsedBytes != 200 ||
				p.MemoryTotalBytes == nil || *p.MemoryTotalBytes != 1000 || p.UptimeSeconds == nil || *p.UptimeSeconds != 65 || p.DiskUsedBytes != nil {
				t.Errorf("first point = %+v", p)
			}
			// A value no sample of the bucket had is nil, never 0.
			if p := got[1]; p.CPUPercent != nil || p.MemoryUsedBytes != nil || p.UptimeSeconds != nil ||
				p.DiskUsedBytes == nil || *p.DiskUsedBytes != 7 || p.DiskTotalBytes == nil || *p.DiskTotalBytes != 9 {
				t.Errorf("second point = %+v", p)
			}
			if _, err := pool.Exec(t.Context(), `DELETE FROM runner_samples`); err != nil {
				t.Fatalf("clean: %v", err)
			}
		})
	}
}

func i64(v int64) *int64 { return &v }

func TestRecordRunnerSampleSkipsTheSameTimeAndChecksLimits(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	runner := seedRunner(t, pool, "r1")
	store := usagestore.New(pool)
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	for range 2 {
		if err := store.RecordRunnerSample(t.Context(), runner, at, usagestore.Sample{CPUPercent: f64(1)}); err != nil {
			t.Fatalf("record: %v", err)
		}
	}
	if n := sampleCount(t, pool, runner); n != 1 {
		t.Errorf("samples = %d, want 1", n)
	}
	if err := store.RecordRunnerSample(t.Context(), runner, at.Add(time.Minute), usagestore.Sample{CPUPercent: f64(101)}); err == nil {
		t.Error("a CPU value of 101 was stored")
	}
}

func TestExpireDeletesOldSamplesAndRequests(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	run := seedRun(t, pool)
	var runner uuid.UUID
	if err := pool.QueryRow(t.Context(), `SELECT r.runner_id FROM runs u JOIN sessions r ON r.id = u.session_id WHERE u.id = $1`, run).Scan(&runner); err != nil {
		t.Fatalf("runner of the run: %v", err)
	}
	store := usagestore.New(pool)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	cut := now.Add(-365 * 24 * time.Hour)

	for _, at := range []time.Time{cut.Add(-48 * time.Hour), cut.Add(-time.Minute), cut.Add(time.Hour), now} {
		if err := store.RecordRunnerSample(t.Context(), runner, at, usagestore.Sample{CPUPercent: f64(1)}); err != nil {
			t.Fatalf("record: %v", err)
		}
	}
	old, fresh := event("old", "m", 1, 1, nil), event("fresh", "m", 1, 1, nil)
	old.OccurredAt, fresh.OccurredAt = cut.Add(-time.Hour), cut.Add(time.Hour)
	if _, err := store.Record(t.Context(), run, []usage.Event{old, fresh}); err != nil {
		t.Fatalf("record events: %v", err)
	}

	n, err := store.Expire(t.Context(), cut)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if n != 3 {
		t.Errorf("Expire deleted %d rows, want 3 (2 samples, 1 request)", n)
	}
	if got := sampleCount(t, pool, runner); got != 2 {
		t.Errorf("samples left = %d, want 2", got)
	}
	if got, _ := store.Totals(t.Context(), run); got.Requests != 1 {
		t.Errorf("requests left = %d, want 1", got.Requests)
	}
}

func TestDeletingARunnerDeletesItsSamples(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	runner := seedRunner(t, pool, "r1")
	store := usagestore.New(pool)
	if err := store.RecordRunnerSample(t.Context(), runner, time.Now(), usagestore.Sample{CPUPercent: f64(1)}); err != nil {
		t.Fatalf("record: %v", err)
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM runners WHERE id = $1`, runner); err != nil {
		t.Fatalf("delete runner: %v", err)
	}
	if n := sampleCount(t, pool, runner); n != 0 {
		t.Errorf("samples left = %d, want 0", n)
	}
}
