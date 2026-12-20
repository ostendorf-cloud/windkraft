-- SPDX-License-Identifier: Elastic-2.0

-- Stores a batch of requests of one run, given as a JSON array. A request that
-- is stored already is skipped. A missing cost or duration stays NULL.
-- name: InsertUsageEvents :execrows
INSERT INTO usage_events (
    run_id, request_id, model, input_tokens, output_tokens, cache_read_tokens,
    cache_creation_tokens, cost_micros, duration_ms, query_source, speed, occurred_at
)
SELECT
    @run_id::uuid, e.request_id, e.model, e.input_tokens, e.output_tokens, e.cache_read_tokens,
    e.cache_creation_tokens, e.cost_micros, e.duration_ms, e.query_source, e.speed, e.occurred_at
FROM jsonb_to_recordset(@events::jsonb) AS e(
    request_id text, model text, input_tokens bigint, output_tokens bigint, cache_read_tokens bigint,
    cache_creation_tokens bigint, cost_micros bigint, duration_ms bigint, query_source text,
    speed text, occurred_at timestamptz
)
ON CONFLICT (run_id, request_id) DO NOTHING;

-- The sums of a run. costed_requests tells how many requests carry a cost, so
-- a reader can tell a complete sum from a partial one.
-- name: SumUsageByRun :one
SELECT
    count(*)::bigint AS requests,
    count(cost_micros)::bigint AS costed_requests,
    COALESCE(sum(input_tokens), 0)::bigint AS input_tokens,
    COALESCE(sum(output_tokens), 0)::bigint AS output_tokens,
    COALESCE(sum(cache_read_tokens), 0)::bigint AS cache_read_tokens,
    COALESCE(sum(cache_creation_tokens), 0)::bigint AS cache_creation_tokens,
    COALESCE(sum(cost_micros), 0)::bigint AS cost_micros
FROM usage_events
WHERE run_id = @run_id;

-- name: ListUsageModelsByRun :many
SELECT DISTINCT model
FROM usage_events
WHERE run_id = @run_id
ORDER BY model
LIMIT 50;

-- Sets the sums of a run once. A finished frame that arrives again changes
-- nothing. It returns the rows it changed.
-- name: SetRunUsage :execrows
UPDATE runs
SET usage_requests = @requests, usage_costed_requests = @costed_requests,
    usage_input_tokens = @input_tokens, usage_output_tokens = @output_tokens,
    usage_cache_read_tokens = @cache_read_tokens, usage_cache_creation_tokens = @cache_creation_tokens,
    usage_cost_micros = @cost_micros, usage_models = @models::text[]
WHERE id = @id AND usage_requests IS NULL;

-- Deletes a page of requests that happened before a time. The sums at the run stay.
-- name: ExpireUsageEvents :execrows
DELETE FROM usage_events
WHERE id IN (
    SELECT e.id FROM usage_events e
    WHERE e.occurred_at < @before::timestamptz
    ORDER BY e.occurred_at
    LIMIT @page_size::int
);

-- Stores one sample of the host of a runner. A sample at the same time is skipped.
-- name: InsertRunnerSample :exec
INSERT INTO runner_samples (
    runner_id, sampled_at, cpu_percent, memory_used_bytes, memory_total_bytes,
    disk_used_bytes, disk_total_bytes, uptime_seconds
) VALUES (
    @runner_id, @sampled_at, @cpu_percent, @memory_used_bytes, @memory_total_bytes,
    @disk_used_bytes, @disk_total_bytes, @uptime_seconds
)
ON CONFLICT (runner_id, sampled_at) DO NOTHING;

-- The samples of a runner in fixed buckets that start at @range_start: the
-- average of CPU and of used memory and disk, and the maximum of the totals and
-- of the uptime. A kind without a value in a bucket has a count of 0 and the
-- value 0, which a reader must not show: it leaves the value out.
-- name: ListRunnerSampleBuckets :many
SELECT
    date_bin(@bucket::interval, sampled_at, @range_start::timestamptz)::timestamptz AS bucket_start,
    count(cpu_percent)::bigint AS cpu_count,
    COALESCE(avg(cpu_percent), 0)::float8 AS cpu_percent,
    count(memory_used_bytes)::bigint AS memory_used_count,
    COALESCE(avg(memory_used_bytes), 0)::float8 AS memory_used_bytes,
    count(memory_total_bytes)::bigint AS memory_total_count,
    COALESCE(max(memory_total_bytes), 0)::bigint AS memory_total_bytes,
    count(disk_used_bytes)::bigint AS disk_used_count,
    COALESCE(avg(disk_used_bytes), 0)::float8 AS disk_used_bytes,
    count(disk_total_bytes)::bigint AS disk_total_count,
    COALESCE(max(disk_total_bytes), 0)::bigint AS disk_total_bytes,
    count(uptime_seconds)::bigint AS uptime_count,
    COALESCE(max(uptime_seconds), 0)::bigint AS uptime_seconds
FROM runner_samples
WHERE runner_id = @runner_id AND sampled_at >= @range_start::timestamptz AND sampled_at < @range_end::timestamptz
GROUP BY 1
ORDER BY 1;

-- Deletes a page of samples that were taken before a time.
-- name: ExpireRunnerSamples :execrows
DELETE FROM runner_samples
WHERE (runner_id, sampled_at) IN (
    SELECT s.runner_id, s.sampled_at FROM runner_samples s
    WHERE s.sampled_at < @before::timestamptz
    ORDER BY s.sampled_at
    LIMIT @page_size::int
);
