// SPDX-License-Identifier: Elastic-2.0

package usagestore

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// Sample is one sample of the host of a runner. A value that is nil was not
// read. It is not the wire type: the store knows nothing of the wire.
type Sample struct {
	CPUPercent       *float64
	MemoryUsedBytes  *int64
	MemoryTotalBytes *int64
	DiskUsedBytes    *int64
	DiskTotalBytes   *int64
	UptimeSeconds    *int64
}

// Point is the aggregate of the samples of one bucket of time. CPU, memory and
// disk used are averages, the totals and the uptime are maxima. A value is nil
// when no sample of the bucket had it.
type Point struct {
	At               time.Time
	CPUPercent       *float64
	MemoryUsedBytes  *float64
	MemoryTotalBytes *int64
	DiskUsedBytes    *float64
	DiskTotalBytes   *int64
	UptimeSeconds    *int64
}

// RecordRunnerSample stores a sample of a runner. A sample at the same time is
// skipped.
func (s *Store) RecordRunnerSample(ctx context.Context, runnerID uuid.UUID, at time.Time, v Sample) error {
	var cpu *float32
	if v.CPUPercent != nil {
		c := float32(*v.CPUPercent)
		cpu = &c
	}
	err := s.q.InsertRunnerSample(ctx, sqlcgen.InsertRunnerSampleParams{
		RunnerID: runnerID, SampledAt: at, CpuPercent: cpu,
		MemoryUsedBytes: v.MemoryUsedBytes, MemoryTotalBytes: v.MemoryTotalBytes,
		DiskUsedBytes: v.DiskUsedBytes, DiskTotalBytes: v.DiskTotalBytes,
		UptimeSeconds: v.UptimeSeconds,
	})
	if err != nil {
		return fmt.Errorf("store the sample of the runner: %w", err)
	}
	return nil
}

// RunnerSeries returns the samples of a runner from from (included) to to
// (excluded) in buckets of the given length, in time order. A bucket starts at
// from plus a multiple of bucket. A bucket without a sample is not returned.
func (s *Store) RunnerSeries(ctx context.Context, runnerID uuid.UUID, from, to time.Time, bucket time.Duration) ([]Point, error) {
	if bucket <= 0 {
		return nil, fmt.Errorf("the bucket %s is not positive", bucket)
	}
	rows, err := s.q.ListRunnerSampleBuckets(ctx, sqlcgen.ListRunnerSampleBucketsParams{
		Bucket:     pgtype.Interval{Microseconds: bucket.Microseconds(), Valid: true},
		RangeStart: from, RangeEnd: to, RunnerID: runnerID,
	})
	if err != nil {
		return nil, fmt.Errorf("list the samples of the runner: %w", err)
	}
	points := make([]Point, 0, len(rows))
	for _, r := range rows {
		p := Point{At: r.BucketStart}
		if r.CpuCount > 0 {
			p.CPUPercent = &r.CpuPercent
		}
		if r.MemoryUsedCount > 0 {
			p.MemoryUsedBytes = &r.MemoryUsedBytes
		}
		if r.MemoryTotalCount > 0 {
			p.MemoryTotalBytes = &r.MemoryTotalBytes
		}
		if r.DiskUsedCount > 0 {
			p.DiskUsedBytes = &r.DiskUsedBytes
		}
		if r.DiskTotalCount > 0 {
			p.DiskTotalBytes = &r.DiskTotalBytes
		}
		if r.UptimeCount > 0 {
			p.UptimeSeconds = &r.UptimeSeconds
		}
		points = append(points, p)
	}
	return points, nil
}

// expireSamples deletes the samples that were taken before a time, in pages.
func (s *Store) expireSamples(ctx context.Context, before time.Time) (int64, error) {
	var total int64
	for {
		n, err := s.q.ExpireRunnerSamples(ctx, sqlcgen.ExpireRunnerSamplesParams{Before: before, PageSize: expirePage})
		if err != nil {
			return total, fmt.Errorf("delete expired samples: %w", err)
		}
		total += n
		if n < expirePage {
			return total, nil
		}
	}
}
