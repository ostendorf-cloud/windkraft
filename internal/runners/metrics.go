// SPDX-License-Identifier: Elastic-2.0

package runners

import (
	"context"
	"fmt"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// metricsRange is the window of a series and the length of its buckets. A
// window has at most about 200 buckets.
type metricsRange struct {
	window time.Duration
	bucket time.Duration
}

var metricsRanges = map[gen.GetRunnerMetricsParamsRange]metricsRange{
	gen.GetRunnerMetricsParamsRangeN1h:   {time.Hour, time.Minute},
	gen.GetRunnerMetricsParamsRangeN24h:  {24 * time.Hour, 10 * time.Minute},
	gen.GetRunnerMetricsParamsRangeN7d:   {7 * 24 * time.Hour, time.Hour},
	gen.GetRunnerMetricsParamsRangeN30d:  {30 * 24 * time.Hour, 4 * time.Hour},
	gen.GetRunnerMetricsParamsRangeN365d: {365 * 24 * time.Hour, 48 * time.Hour},
}

// GetRunnerMetrics returns the samples of a runner in buckets.
func (h *Handlers) GetRunnerMetrics(ctx context.Context, req gen.GetRunnerMetricsRequestObject) (gen.GetRunnerMetricsResponseObject, error) {
	rng := gen.GetRunnerMetricsParamsRangeN24h
	if req.Params.Range != nil {
		rng = *req.Params.Range
	}
	spec, ok := metricsRanges[rng]
	if !ok {
		return nil, problem.Invalid(problem.Field("range", gen.InvalidFormat))
	}
	if _, err := sqlcgen.New(h.pool).GetRunner(ctx, req.RunnerId); db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("get runner: %w", err)
	}
	// The buckets start at a multiple of their length, so a series does not
	// shift its buckets with every request.
	to := time.Now().UTC().Truncate(spec.bucket).Add(spec.bucket)
	from := to.Add(-spec.window - spec.bucket)
	points, err := h.usage.RunnerSeries(ctx, req.RunnerId, from, to, spec.bucket)
	if err != nil {
		return nil, fmt.Errorf("read the metrics of the runner: %w", err)
	}
	out := make([]gen.RunnerMetricsPoint, 0, len(points))
	for _, p := range points {
		out = append(out, gen.RunnerMetricsPoint{
			At: p.At, CpuPercent: p.CPUPercent, MemoryUsedBytes: p.MemoryUsedBytes, MemoryTotalBytes: p.MemoryTotalBytes,
			DiskUsedBytes: p.DiskUsedBytes, DiskTotalBytes: p.DiskTotalBytes, UptimeSeconds: p.UptimeSeconds,
		})
	}
	return gen.GetRunnerMetrics200JSONResponse{
		Range: gen.RunnerMetricsRange(rng), BucketSeconds: int(spec.bucket / time.Second), Points: out,
	}, nil
}
