-- SPDX-License-Identifier: Elastic-2.0

-- Stores a batch of requests of one run, given as a JSON array. A request that
-- is stored already is skipped. A missing cost or duration stays NULL.
-- name: InsertUsageEvents :execrows
INSERT INTO usage_events (
    run_id, request_id, model, input_tokens, output_tokens, cache_read_tokens,
    cache_creation_tokens, cost_micros, cost_estimated, duration_ms, query_source, speed, occurred_at
)
SELECT
    @run_id::uuid, e.request_id, e.model, e.input_tokens, e.output_tokens, e.cache_read_tokens,
    e.cache_creation_tokens, e.cost_micros, e.cost_estimated, e.duration_ms, e.query_source, e.speed, e.occurred_at
FROM jsonb_to_recordset(@events::jsonb) AS e(
    request_id text, model text, input_tokens bigint, output_tokens bigint, cache_read_tokens bigint,
    cache_creation_tokens bigint, cost_micros bigint, cost_estimated boolean, duration_ms bigint, query_source text,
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
WHERE run_id = @run_id AND model <> ''
ORDER BY model
LIMIT 50;

-- Sets the sums of a run once. A finished frame that arrives again changes
-- nothing. It returns the rows it changed.
-- name: SetRunUsage :execrows
UPDATE runs
SET usage_requests = @requests, usage_costed_requests = @costed_requests,
    usage_input_tokens = @input_tokens, usage_output_tokens = @output_tokens,
    usage_cache_read_tokens = @cache_read_tokens, usage_cache_creation_tokens = @cache_creation_tokens,
    usage_cost_micros = @cost_micros, usage_estimated_requests = @estimated_requests, usage_models = @models::text[],
    usage_split_requests = @split_requests, usage_input_cost_micros = @input_cost_micros,
    usage_output_cost_micros = @output_cost_micros, usage_cache_read_cost_micros = @cache_read_cost_micros,
    usage_cache_write_cost_micros = @cache_write_cost_micros, usage_cache_saved_micros = @cache_saved_micros
WHERE id = @id AND usage_requests IS NULL;

-- Sets the size of the brief, the plugins and the skills of a run once. A
-- finished frame that arrives again changes nothing. It returns the rows it
-- changed.
-- name: SetRunContext :execrows
UPDATE runs
SET brief_bytes = sqlc.narg('brief_bytes'), plugins = sqlc.narg('plugins'), skills = sqlc.narg('skills')::text[],
    reading_stats = sqlc.narg('reading_stats')
WHERE id = @id AND brief_bytes IS NULL AND plugins IS NULL AND skills IS NULL AND reading_stats IS NULL;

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
WHERE id IN (
    SELECT s.id FROM runner_samples s
    WHERE s.sampled_at < @before::timestamptz
    ORDER BY s.sampled_at
    LIMIT @page_size::int
);

-- The usage of the runs that ended in a half open range, by UTC day and one key.
-- group_by is '', 'project', 'account', 'model', 'task', 'step', 'provider' or
-- 'agent_type'. The filters project_id and account narrow the runs. account_family
-- is the family of the account for the groups account and provider, else ''.
-- The account is the one of the run. A run of an opinion round counts for the
-- task and the project of its round. A turn of a chat and the sorting of a
-- message have no project and no task. A missing project, task or account
-- gives the key and label ''.
-- A run that ended without usage counts as a run with its run time and no
-- tokens or cost, a live run has no day. The key of a project
-- is its id, with the current name as label. The key of a task is its id, with
-- '#number title' as label. The key of a step is the step key, with the name of
-- the step of the session as label. A provider is an account and an agent type.
-- run_seconds sums the time of the runs that started and ended.
-- name: UsageReport :many
SELECT
    date_trunc('day', r.ended_at AT TIME ZONE 'UTC')::date AS day,
    COALESCE(CASE @group_by::text
        WHEN 'project' THEN t.project_id::text
        WHEN 'account' THEN r.account
        WHEN 'model' THEN s.model
        WHEN 'task' THEN t.id::text
        WHEN 'step' THEN COALESCE(s.step_key, '')
        WHEN 'provider' THEN r.account || '/' || s.agent_type
        WHEN 'agent_type' THEN s.agent_type
        ELSE ''
    END, '')::text AS key,
    COALESCE(CASE @group_by::text
        WHEN 'project' THEN p.name
        WHEN 'account' THEN r.account
        WHEN 'model' THEN s.model
        WHEN 'task' THEN '#' || t.number || ' ' || t.title
        WHEN 'step' THEN COALESCE(s.step_name, s.step_key, '')
        WHEN 'provider' THEN r.account || '/' || s.agent_type
        WHEN 'agent_type' THEN s.agent_type
        ELSE ''
    END, '')::text AS label,
    CASE WHEN @group_by::text IN ('account', 'provider') THEN COALESCE(pa.family, '') ELSE '' END::text AS account_family,
    count(*)::bigint AS runs,
    COALESCE(sum(r.usage_requests), 0)::bigint AS requests,
    COALESCE(sum(r.usage_costed_requests), 0)::bigint AS costed_requests,
    COALESCE(sum(r.usage_estimated_requests), 0)::bigint AS estimated_requests,
    COALESCE(sum(r.usage_input_tokens), 0)::bigint AS input_tokens,
    COALESCE(sum(r.usage_output_tokens), 0)::bigint AS output_tokens,
    COALESCE(sum(r.usage_cache_read_tokens), 0)::bigint AS cache_read_tokens,
    COALESCE(sum(r.usage_cache_creation_tokens), 0)::bigint AS cache_creation_tokens,
    COALESCE(sum(r.usage_cost_micros), 0)::bigint AS cost_micros,
    COALESCE(sum(r.usage_split_requests), 0)::bigint AS split_requests,
    COALESCE(sum(r.usage_input_cost_micros), 0)::bigint AS input_cost_micros,
    COALESCE(sum(r.usage_output_cost_micros), 0)::bigint AS output_cost_micros,
    COALESCE(sum(r.usage_cache_read_cost_micros), 0)::bigint AS cache_read_cost_micros,
    COALESCE(sum(r.usage_cache_write_cost_micros), 0)::bigint AS cache_write_cost_micros,
    COALESCE(sum(r.usage_cache_saved_micros), 0)::bigint AS cache_saved_micros,
    COALESCE(sum(EXTRACT(EPOCH FROM (r.ended_at - r.started_at))) FILTER (WHERE r.started_at IS NOT NULL), 0)::float8 AS run_seconds
FROM runs r
JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
LEFT JOIN opinion_jobs oj ON oj.id = s.opinion_job_id
LEFT JOIN opinion_rounds o ON o.id = oj.round_id
LEFT JOIN tasks t ON t.id = COALESCE(s.task_id, o.task_id)
LEFT JOIN projects p ON p.id = t.project_id
LEFT JOIN provider_accounts pa ON pa.name = r.account
WHERE r.ended_at >= @range_start::timestamptz AND r.ended_at < @range_end::timestamptz
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('account')::text IS NULL OR r.account = sqlc.narg('account'))
GROUP BY 1, 2, 3, 4
ORDER BY 1, 3, 2;

-- The usage of the runs that ended in a half open range in fixed buckets that
-- start at @range_start, for a chart over time. group_by is as at UsageReport.
-- A bucket without a run has no row.
-- name: UsageSeries :many
SELECT
    date_bin(@bucket::interval, r.ended_at, @range_start::timestamptz)::timestamptz AS bucket_start,
    COALESCE(CASE @group_by::text
        WHEN 'project' THEN t.project_id::text
        WHEN 'account' THEN r.account
        WHEN 'model' THEN s.model
        WHEN 'task' THEN t.id::text
        WHEN 'step' THEN COALESCE(s.step_key, '')
        WHEN 'provider' THEN r.account || '/' || s.agent_type
        WHEN 'agent_type' THEN s.agent_type
        ELSE ''
    END, '')::text AS key,
    COALESCE(CASE @group_by::text
        WHEN 'project' THEN p.name
        WHEN 'account' THEN r.account
        WHEN 'model' THEN s.model
        WHEN 'task' THEN '#' || t.number || ' ' || t.title
        WHEN 'step' THEN COALESCE(s.step_name, s.step_key, '')
        WHEN 'provider' THEN r.account || '/' || s.agent_type
        WHEN 'agent_type' THEN s.agent_type
        ELSE ''
    END, '')::text AS label,
    CASE WHEN @group_by::text IN ('account', 'provider') THEN COALESCE(pa.family, '') ELSE '' END::text AS account_family,
    count(*)::bigint AS runs,
    COALESCE(sum(r.usage_requests), 0)::bigint AS requests,
    COALESCE(sum(r.usage_costed_requests), 0)::bigint AS costed_requests,
    COALESCE(sum(r.usage_estimated_requests), 0)::bigint AS estimated_requests,
    COALESCE(sum(r.usage_input_tokens), 0)::bigint AS input_tokens,
    COALESCE(sum(r.usage_output_tokens), 0)::bigint AS output_tokens,
    COALESCE(sum(r.usage_cache_read_tokens), 0)::bigint AS cache_read_tokens,
    COALESCE(sum(r.usage_cache_creation_tokens), 0)::bigint AS cache_creation_tokens,
    COALESCE(sum(r.usage_cost_micros), 0)::bigint AS cost_micros,
    COALESCE(sum(r.usage_split_requests), 0)::bigint AS split_requests,
    COALESCE(sum(r.usage_input_cost_micros), 0)::bigint AS input_cost_micros,
    COALESCE(sum(r.usage_output_cost_micros), 0)::bigint AS output_cost_micros,
    COALESCE(sum(r.usage_cache_read_cost_micros), 0)::bigint AS cache_read_cost_micros,
    COALESCE(sum(r.usage_cache_write_cost_micros), 0)::bigint AS cache_write_cost_micros,
    COALESCE(sum(r.usage_cache_saved_micros), 0)::bigint AS cache_saved_micros,
    COALESCE(sum(EXTRACT(EPOCH FROM (r.ended_at - r.started_at))) FILTER (WHERE r.started_at IS NOT NULL), 0)::float8 AS run_seconds
FROM runs r
JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
LEFT JOIN opinion_jobs oj ON oj.id = s.opinion_job_id
LEFT JOIN opinion_rounds o ON o.id = oj.round_id
LEFT JOIN tasks t ON t.id = COALESCE(s.task_id, o.task_id)
LEFT JOIN projects p ON p.id = t.project_id
LEFT JOIN provider_accounts pa ON pa.name = r.account
WHERE r.ended_at >= @range_start::timestamptz AND r.ended_at < @range_end::timestamptz
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('account')::text IS NULL OR r.account = sqlc.narg('account'))
GROUP BY 1, 2, 3, 4
ORDER BY 1, 3, 2;

-- The runs that ended in a half open range and failed or are a later run of the
-- same step of a task, each once, with their cost. The joins and filters are
-- those of UsageReport. The rule is that of the statistics in
-- internal/activity/statistics.go: change one only with the other. A run
-- without a task can only count as failed.
-- name: FailedOrRepeatedRuns :one
SELECT count(*)::bigint AS runs, COALESCE(sum(r.usage_cost_micros), 0)::bigint AS cost_micros
FROM runs r
JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
LEFT JOIN opinion_jobs oj ON oj.id = s.opinion_job_id
LEFT JOIN opinion_rounds o ON o.id = oj.round_id
LEFT JOIN tasks t ON t.id = COALESCE(s.task_id, o.task_id)
WHERE r.ended_at >= @range_start::timestamptz AND r.ended_at < @range_end::timestamptz
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('account')::text IS NULL OR r.account = sqlc.narg('account'))
  AND (r.state <> 'succeeded' OR (s.task_id IS NOT NULL AND EXISTS (
        SELECT 1 FROM runs pr JOIN sessions ps ON ps.id = pr.session_id
        WHERE ps.task_id = s.task_id AND ps.step_key IS NOT DISTINCT FROM s.step_key
          AND (pr.created_at, pr.id) < (r.created_at, r.id))));

-- The tasks whose pull request was merged in a half open range, by UTC day. A
-- merge is a finished check with outcome ok and action merge_pull_request or
-- wait_for_merge, at its finished_at. A task counts once a day. group_by is
-- 'project' or anything else, which gives the key ''. With account set, the
-- task needs an ended run on that account.
-- name: MergedByDay :many
SELECT
    date_trunc('day', c.finished_at AT TIME ZONE 'UTC')::date AS day,
    CASE WHEN @group_by::text = 'project' THEN t.project_id::text ELSE '' END::text AS key,
    CASE WHEN @group_by::text = 'project' THEN p.name ELSE '' END::text AS label,
    count(DISTINCT c.task_id)::bigint AS merged
FROM checks c
JOIN tasks t ON t.id = c.task_id
JOIN projects p ON p.id = t.project_id
WHERE c.state = 'finished' AND c.outcome = 'ok' AND c.action IN ('merge_pull_request', 'wait_for_merge')
  AND c.finished_at >= @range_start::timestamptz AND c.finished_at < @range_end::timestamptz
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('account')::text IS NULL OR EXISTS (
        SELECT 1 FROM runs r
        JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
        WHERE s.task_id = c.task_id AND r.ended_at IS NOT NULL AND r.account = sqlc.narg('account')))
GROUP BY 1, 2, 3
ORDER BY 1, 3, 2;

-- As MergedByDay, in fixed buckets that start at @range_start.
-- name: MergedByBucket :many
SELECT
    date_bin(@bucket::interval, c.finished_at, @range_start::timestamptz)::timestamptz AS bucket_start,
    CASE WHEN @group_by::text = 'project' THEN t.project_id::text ELSE '' END::text AS key,
    CASE WHEN @group_by::text = 'project' THEN p.name ELSE '' END::text AS label,
    count(DISTINCT c.task_id)::bigint AS merged
FROM checks c
JOIN tasks t ON t.id = c.task_id
JOIN projects p ON p.id = t.project_id
WHERE c.state = 'finished' AND c.outcome = 'ok' AND c.action IN ('merge_pull_request', 'wait_for_merge')
  AND c.finished_at >= @range_start::timestamptz AND c.finished_at < @range_end::timestamptz
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('account')::text IS NULL OR EXISTS (
        SELECT 1 FROM runs r
        JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
        WHERE s.task_id = c.task_id AND r.ended_at IS NOT NULL AND r.account = sqlc.narg('account')))
GROUP BY 1, 2, 3
ORDER BY 1, 3, 2;

-- The tasks whose pull request was merged in a half open range, each once.
-- name: MergedTotal :one
SELECT count(DISTINCT c.task_id)::bigint AS merged
FROM checks c
JOIN tasks t ON t.id = c.task_id
WHERE c.state = 'finished' AND c.outcome = 'ok' AND c.action IN ('merge_pull_request', 'wait_for_merge')
  AND c.finished_at >= @range_start::timestamptz AND c.finished_at < @range_end::timestamptz
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('account')::text IS NULL OR EXISTS (
        SELECT 1 FROM runs r
        JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
        WHERE s.task_id = c.task_id AND r.ended_at IS NOT NULL AND r.account = sqlc.narg('account')));

-- The changed lines and the tokens of the merged tasks of a half open range that
-- have line counts, by the bucket that starts at @origin. group_by is 'project'
-- or anything else, which gives the key ''. A pull request counts once, with the
-- counts of its newest check. A task counts once, in the bucket of its last merge
-- with counts, with the tokens of all its ended runs and those of its opinion
-- rounds, whenever they ended. A task without reported tokens is left out. The
-- account chooses the tasks, as in MergedByDay, and does not narrow their tokens.
-- name: MergedChanges :many
WITH pulls AS (
    SELECT c.task_id,
        max(c.finished_at) AS merged_at,
        (array_agg(c.lines_added ORDER BY c.finished_at DESC, c.id DESC))[1] AS added,
        (array_agg(c.lines_removed ORDER BY c.finished_at DESC, c.id DESC))[1] AS removed
    FROM checks c
    JOIN tasks t ON t.id = c.task_id
    WHERE c.state = 'finished' AND c.outcome = 'ok' AND c.action IN ('merge_pull_request', 'wait_for_merge')
      AND c.finished_at >= @range_start::timestamptz AND c.finished_at < @range_end::timestamptz
      AND c.merged_pull_request_url IS NOT NULL
      AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
      AND (sqlc.narg('account')::text IS NULL OR EXISTS (
            SELECT 1 FROM runs r
            JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
            WHERE s.task_id = c.task_id AND r.ended_at IS NOT NULL AND r.account = sqlc.narg('account')))
    GROUP BY c.task_id, c.merged_pull_request_url
), merged AS (
    SELECT task_id, max(merged_at) AS merged_at, sum(added) AS added, sum(removed) AS removed
    FROM pulls
    GROUP BY task_id
)
SELECT
    date_bin(@bucket::interval, m.merged_at, @origin::timestamptz)::timestamptz AS bucket_start,
    CASE WHEN @group_by::text = 'project' THEN t.project_id::text ELSE '' END::text AS key,
    count(*)::bigint AS tasks,
    sum(m.added)::bigint AS lines_added,
    sum(m.removed)::bigint AS lines_removed,
    sum(u.tokens)::bigint AS tokens
FROM merged m
JOIN tasks t ON t.id = m.task_id
CROSS JOIN LATERAL (
    SELECT COALESCE(sum(r.usage_input_tokens), 0) + COALESCE(sum(r.usage_output_tokens), 0)
         + COALESCE(sum(r.usage_cache_read_tokens), 0) + COALESCE(sum(r.usage_cache_creation_tokens), 0) AS tokens
    FROM runs r
    JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
    -- An array, not a join: both sides of the OR then use an index.
    WHERE r.ended_at IS NOT NULL AND (s.task_id = m.task_id OR s.opinion_job_id = ANY(ARRAY(
            SELECT j.id FROM opinion_jobs j JOIN opinion_rounds rd ON rd.id = j.round_id WHERE rd.task_id = m.task_id)))
) u
WHERE u.tokens > 0
GROUP BY 1, 2
ORDER BY 1, 2;

-- The sums of all ended runs of one task by the step of the session, with the
-- runs that are live now. A run without usage counts as a run and adds no
-- tokens. brief_runs counts the ended runs with a known size of the brief.
-- name: TaskUsageByStep :many
SELECT
    COALESCE(s.step_key, '')::text AS step_key,
    COALESCE(s.step_name, s.step_key, '')::text AS step_name,
    count(*) FILTER (WHERE r.ended_at IS NOT NULL)::bigint AS runs,
    count(*) FILTER (WHERE r.ended_at IS NULL AND r.state IN ('starting', 'running'))::bigint AS live_runs,
    COALESCE(sum(r.usage_requests), 0)::bigint AS requests,
    COALESCE(sum(r.usage_costed_requests), 0)::bigint AS costed_requests,
    COALESCE(sum(r.usage_estimated_requests), 0)::bigint AS estimated_requests,
    COALESCE(sum(r.usage_input_tokens), 0)::bigint AS input_tokens,
    COALESCE(sum(r.usage_output_tokens), 0)::bigint AS output_tokens,
    COALESCE(sum(r.usage_cache_read_tokens), 0)::bigint AS cache_read_tokens,
    COALESCE(sum(r.usage_cache_creation_tokens), 0)::bigint AS cache_creation_tokens,
    COALESCE(sum(r.usage_cost_micros), 0)::bigint AS cost_micros,
    COALESCE(sum(r.usage_split_requests), 0)::bigint AS split_requests,
    COALESCE(sum(r.usage_input_cost_micros), 0)::bigint AS input_cost_micros,
    COALESCE(sum(r.usage_output_cost_micros), 0)::bigint AS output_cost_micros,
    COALESCE(sum(r.usage_cache_read_cost_micros), 0)::bigint AS cache_read_cost_micros,
    COALESCE(sum(r.usage_cache_write_cost_micros), 0)::bigint AS cache_write_cost_micros,
    COALESCE(sum(r.usage_cache_saved_micros), 0)::bigint AS cache_saved_micros,
    COALESCE(sum(EXTRACT(EPOCH FROM (r.ended_at - r.started_at))) FILTER (WHERE r.started_at IS NOT NULL AND r.ended_at IS NOT NULL), 0)::float8 AS run_seconds,
    count(r.brief_bytes) FILTER (WHERE r.ended_at IS NOT NULL)::bigint AS brief_runs,
    COALESCE(sum(r.brief_bytes) FILTER (WHERE r.ended_at IS NOT NULL), 0)::bigint AS brief_bytes,
    COALESCE(max(r.brief_bytes) FILTER (WHERE r.ended_at IS NOT NULL), 0)::bigint AS largest_brief_bytes
FROM runs r
JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
-- An array, not a join: both sides of the OR then use an index.
WHERE s.task_id = @task_id::uuid OR s.opinion_job_id = ANY(ARRAY(
        SELECT j.id FROM opinion_jobs j JOIN opinion_rounds rd ON rd.id = j.round_id WHERE rd.task_id = @task_id::uuid))
GROUP BY s.step_key, s.step_name
ORDER BY min(r.created_at), 1;

-- The names of the plugins, without versions, and of the skills of the ended
-- runs of one task, each once, with the number of runs where the value is known.
-- name: TaskRunNames :one
WITH ended AS (
    SELECT r.plugins, r.skills
    FROM runs r
    JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
    WHERE (s.task_id = @task_id::uuid OR s.opinion_job_id = ANY(ARRAY(
            SELECT j.id FROM opinion_jobs j JOIN opinion_rounds rd ON rd.id = j.round_id WHERE rd.task_id = @task_id::uuid)))
      AND r.ended_at IS NOT NULL
)
SELECT
    (SELECT count(plugins) FROM ended)::bigint AS plugin_runs,
    ARRAY(SELECT DISTINCT p.plugin ->> 'id' FROM ended CROSS JOIN LATERAL jsonb_array_elements(ended.plugins) AS p(plugin) ORDER BY 1)::text[] AS plugin_names,
    (SELECT count(skills) FROM ended)::bigint AS skill_runs,
    ARRAY(SELECT DISTINCT k.skill FROM ended CROSS JOIN LATERAL unnest(ended.skills) AS k(skill) ORDER BY 1)::text[] AS skill_names;

-- The runs that ended in a half open range by the set of their plugins, without
-- versions, names cut to 80 characters. kind is 'set', 'none' or 'unknown'.
-- Of the sets only the ones with the most tokens come back.
-- name: PluginSetUsage :many
WITH ended AS (
    SELECT
        CASE WHEN r.plugins IS NULL THEN NULL ELSE ARRAY(
            SELECT DISTINCT left(p.plugin ->> 'id', 80) COLLATE "C"
            FROM jsonb_array_elements(r.plugins) AS p(plugin) ORDER BY 1
        ) END AS ids,
        COALESCE(r.usage_input_tokens, 0) + COALESCE(r.usage_output_tokens, 0)
            + COALESCE(r.usage_cache_read_tokens, 0) + COALESCE(r.usage_cache_creation_tokens, 0) AS tokens
    FROM runs r
    WHERE r.ended_at >= @range_start::timestamptz AND r.ended_at < @range_end::timestamptz
), sets AS (
    SELECT
        CASE WHEN ids IS NULL THEN 'unknown' WHEN cardinality(ids) = 0 THEN 'none' ELSE 'set' END AS kind,
        COALESCE(ids, '{}')::text[] AS ids,
        count(*) AS runs,
        sum(tokens) AS tokens
    FROM ended
    GROUP BY 1, 2
), ranked AS (
    SELECT kind, ids, runs, tokens, row_number() OVER (PARTITION BY kind ORDER BY tokens DESC, ids) AS place
    FROM sets
)
SELECT kind::text AS kind, ids, runs::bigint AS runs, tokens::bigint AS tokens
FROM ranked
WHERE place <= @max_sets::int
ORDER BY kind, place;

-- The runs that ended in a half open range by used skill, names cut to 80
-- characters. A run is in the row of each skill it used. kind is 'skill',
-- 'none' or 'unknown'. Of the skills only the ones with the most tokens come
-- back.
-- name: SkillUsage :many
WITH ended AS (
    SELECT
        r.skills,
        COALESCE(r.usage_input_tokens, 0) + COALESCE(r.usage_output_tokens, 0)
            + COALESCE(r.usage_cache_read_tokens, 0) + COALESCE(r.usage_cache_creation_tokens, 0) AS tokens
    FROM runs r
    WHERE r.ended_at >= @range_start::timestamptz AND r.ended_at < @range_end::timestamptz
), used AS (
    SELECT 'skill'::text AS kind, k.name, ended.tokens
    FROM ended
    CROSS JOIN LATERAL (SELECT DISTINCT left(u.skill, 80) AS name FROM unnest(ended.skills) AS u(skill)) AS k
    UNION ALL
    SELECT CASE WHEN ended.skills IS NULL THEN 'unknown' ELSE 'none' END, '', ended.tokens
    FROM ended
    WHERE ended.skills IS NULL OR cardinality(ended.skills) = 0
), grouped AS (
    SELECT kind, name, count(*) AS runs, sum(tokens) AS tokens
    FROM used
    GROUP BY kind, name
), ranked AS (
    SELECT kind, name, runs, tokens, row_number() OVER (PARTITION BY kind ORDER BY tokens DESC, name COLLATE "C") AS place
    FROM grouped
)
SELECT kind::text AS kind, name::text AS name, runs::bigint AS runs, tokens::bigint AS tokens
FROM ranked
WHERE place <= @max_skills::int
ORDER BY kind, place;

-- The size of the briefs of the runs that ended in a half open range, by step.
-- name: BriefSizeByStep :many
SELECT
    s.step_key::text AS step_key,
    count(r.brief_bytes)::bigint AS runs,
    COALESCE(sum(r.brief_bytes), 0)::bigint AS bytes,
    COALESCE(max(r.brief_bytes), 0)::bigint AS largest
FROM runs r
JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
WHERE r.ended_at >= @range_start::timestamptz AND r.ended_at < @range_end::timestamptz
  AND s.step_key IS NOT NULL AND r.brief_bytes IS NOT NULL
GROUP BY s.step_key
ORDER BY s.step_key;

-- What a task used against its limits: the runs of any state, without those that
-- were never sent to a runner, and the cost and the run time of the runs that ended. The runs of opinion rounds
-- are left out on purpose: their sessions have no task_id, so a round never
-- moves a task to needs attention.
-- name: TaskLimitSums :one
SELECT
    LEAST(9223372036854775807, COALESCE(sum(round(r.usage_input_tokens::numeric +
        1.25 * r.usage_cache_creation_tokens + 0.05 * r.usage_cache_read_tokens + 5.0 * r.usage_output_tokens)), 0))::bigint AS tokens,
    count(*)::bigint AS runs,
    COALESCE(sum(r.usage_cost_micros), 0)::bigint AS cost_micros,
    COALESCE(sum(EXTRACT(EPOCH FROM (r.ended_at - r.started_at))) FILTER (WHERE r.started_at IS NOT NULL AND r.ended_at IS NOT NULL), 0)::float8 AS run_seconds
FROM runs r
JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
WHERE s.task_id = @task_id AND NOT r.not_sent;

-- The sums of all ended runs with usage, for the metrics. The labels are
-- bounded: the current project name, the account, the agent type and the model
-- of the session.
-- name: UsageMetrics :many
SELECT
    COALESCE(p.name, '')::text AS project,
    COALESCE(r.account, '')::text AS account,
    s.agent_type AS agent_type,
    s.model AS model,
    COALESCE(sum(r.usage_input_tokens), 0)::bigint AS input_tokens,
    COALESCE(sum(r.usage_output_tokens), 0)::bigint AS output_tokens,
    COALESCE(sum(r.usage_cache_read_tokens), 0)::bigint AS cache_read_tokens,
    COALESCE(sum(r.usage_cache_creation_tokens), 0)::bigint AS cache_creation_tokens,
    COALESCE(sum(r.usage_cost_micros), 0)::bigint AS cost_micros,
    COALESCE(sum(EXTRACT(EPOCH FROM (r.ended_at - r.started_at))) FILTER (WHERE r.started_at IS NOT NULL), 0)::float8 AS run_seconds
FROM runs r
JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
LEFT JOIN opinion_jobs oj ON oj.id = s.opinion_job_id
LEFT JOIN opinion_rounds o ON o.id = oj.round_id
LEFT JOIN tasks t ON t.id = COALESCE(s.task_id, o.task_id)
LEFT JOIN projects p ON p.id = t.project_id
WHERE r.ended_at IS NOT NULL
GROUP BY 1, 2, 3, 4
ORDER BY 1, 2, 3, 4;

-- The runs by state, for the metrics.
-- name: RunCountsForMetrics :many
SELECT
    COALESCE(p.name, '')::text AS project,
    COALESCE(r.account, '')::text AS account,
    s.agent_type AS agent_type,
    s.model AS model,
    r.state AS state,
    count(*)::bigint AS runs
FROM runs r
JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
LEFT JOIN opinion_jobs oj ON oj.id = s.opinion_job_id
LEFT JOIN opinion_rounds o ON o.id = oj.round_id
LEFT JOIN tasks t ON t.id = COALESCE(s.task_id, o.task_id)
LEFT JOIN projects p ON p.id = t.project_id
GROUP BY 1, 2, 3, 4, 5
ORDER BY 1, 2, 3, 4, 5;

-- name: ListAccountBudgets :many
SELECT account, monthly_cost_micros, daily_cost_micros, created_at, updated_at
FROM account_budgets
ORDER BY account;

-- Replaces the budgets by a JSON array of {account, monthly_cost_micros,
-- daily_cost_micros}. Run both statements in one transaction.
-- name: DeleteAccountBudgets :exec
DELETE FROM account_budgets;

-- name: InsertAccountBudgets :execrows
INSERT INTO account_budgets (account, monthly_cost_micros, daily_cost_micros)
SELECT b.account, b.monthly_cost_micros, b.daily_cost_micros
FROM jsonb_to_recordset(@budgets::jsonb) AS b(account text, monthly_cost_micros bigint, daily_cost_micros bigint);

-- The estimated cost per account of the runs that ended since a time.
-- name: AccountCostSince :many
SELECT r.account::text AS account, COALESCE(sum(r.usage_cost_micros), 0)::bigint AS cost_micros
FROM runs r
WHERE r.ended_at >= @since::timestamptz AND r.usage_cost_micros IS NOT NULL AND r.account IS NOT NULL
GROUP BY r.account
ORDER BY r.account;

-- The number of tasks that stopped at a limit, by project, for the metrics.
-- name: LimitReachedTasksByProject :many
SELECT p.name AS project, count(*)::bigint AS tasks
FROM tasks t
JOIN projects p ON p.id = t.project_id
WHERE t.state = 'needs_attention' AND t.attention_reason = 'limit_reached'
GROUP BY p.name
ORDER BY p.name;

-- Holds the budgets until the transaction ends, so a comparison with the stored
-- list stays true until it is replaced. Reading stays possible.
-- name: LockAccountBudgets :exec
LOCK TABLE account_budgets IN EXCLUSIVE MODE;

-- name: UsageOutcomes :many
WITH attempts AS (
    SELECT r.id, r.session_id, r.ended_at, COALESCE(s.task_id, rd.task_id) AS owner_id,
        COALESCE(s.step_key, '')::text AS step, COALESCE(r.account || '/' || s.agent_type, '')::text AS provider,
        r.usage_requests, r.usage_input_tokens, r.usage_output_tokens, r.usage_cache_read_tokens, r.usage_cache_creation_tokens,
        r.brief_bytes, r.reading_stats, r.plugins, r.skills
    FROM runs r JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
    LEFT JOIN opinion_jobs j ON j.id = s.opinion_job_id
    LEFT JOIN opinion_rounds rd ON rd.id = j.round_id
    WHERE r.ended_at IS NOT NULL
      AND (sqlc.narg('account')::text IS NULL OR r.account = sqlc.narg('account'))
      AND (sqlc.narg('step')::text IS NULL OR s.step_key = sqlc.narg('step'))
      AND (sqlc.narg('provider')::text IS NULL OR r.account || '/' || s.agent_type = sqlc.narg('provider'))
), pulls AS (
    SELECT c.task_id, min(c.finished_at) AS cutoff,
        COALESCE(c.merged_pull_request_url, c.merge_url_without_lines) AS identity_url
    FROM checks c
    WHERE c.state = 'finished' AND c.outcome = 'ok' AND c.action IN ('merge_pull_request', 'wait_for_merge')
      AND c.finished_at IS NOT NULL
    GROUP BY c.task_id, COALESCE(c.merged_pull_request_url, c.merge_url_without_lines),
        CASE WHEN c.merged_pull_request_url IS NULL AND c.merge_url_without_lines IS NULL THEN c.id END
), outcomes AS (
    SELECT task_id, cutoff, CASE WHEN identity_url IS NULL THEN 'unknown' ELSE 'merge' END AS kind,
        lag(cutoff) OVER history AS prior_merge,
        lag(identity_url IS NULL, 1, false) OVER history OR count(*) OVER (PARTITION BY task_id, cutoff) > 1 AS ambiguous,
        row_number() OVER history AS ordinal
    FROM pulls WINDOW history AS (PARTITION BY task_id ORDER BY cutoff, identity_url NULLS LAST)
    UNION ALL
    SELECT d.id, d.state_changed_at, 'task', NULL, false, 0 FROM tasks d WHERE d.state = 'done'
)
SELECT o.kind::text AS kind, o.cutoff::timestamptz AS cutoff, COALESCE(w.workflow_id::text, '')::text AS workflow_key,
    COALESCE(min(a.provider),'')::text AS provider_key, CASE WHEN min(a.step) = max(a.step) THEN min(a.step) ELSE '' END::text AS step_key,
    (NOT o.ambiguous AND count(a.id) > 0 AND count(a.usage_input_tokens) = count(a.id) AND count(a.usage_output_tokens) = count(a.id)
        AND count(a.usage_cache_read_tokens) = count(a.id) AND count(a.usage_cache_creation_tokens) = count(a.id)
        AND count(DISTINCT a.provider) = 1)::boolean AS measured,
    COALESCE(sum(a.usage_input_tokens),0)::bigint AS fresh,
    COALESCE(sum(a.usage_output_tokens),0)::bigint AS generated_tokens,
    COALESCE(sum(a.usage_cache_read_tokens),0)::bigint AS cached,
    COALESCE(sum(a.usage_cache_creation_tokens),0)::bigint AS written
FROM outcomes o JOIN tasks t ON t.id = o.task_id
LEFT JOIN workflow_revisions w ON w.id = t.workflow_revision_id
LEFT JOIN attempts a ON a.owner_id = t.id AND a.ended_at <= o.cutoff AND (o.prior_merge IS NULL OR a.ended_at > o.prior_merge)
WHERE ((o.cutoff >= @range_start::timestamptz AND o.cutoff < @range_end::timestamptz)
    OR (o.cutoff >= @week_start::timestamptz AND o.cutoff < @week_end::timestamptz))
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
      AND (sqlc.narg('workflow')::uuid IS NULL OR w.workflow_id = sqlc.narg('workflow'))
  AND (a.id IS NOT NULL OR (sqlc.narg('account')::text IS NULL AND sqlc.narg('step')::text IS NULL AND sqlc.narg('provider')::text IS NULL))
GROUP BY t.id, o.kind, o.ordinal, o.cutoff, o.ambiguous, w.workflow_id;

-- name: SummaryRuns :many
WITH attempts AS (
    SELECT r.id, r.session_id, r.ended_at, COALESCE(s.task_id, rd.task_id) AS owner_id,
        COALESCE(s.step_key, '')::text AS step, COALESCE(r.account || '/' || s.agent_type, '')::text AS provider,
        r.usage_requests, r.usage_input_tokens, r.usage_output_tokens, r.usage_cache_read_tokens, r.usage_cache_creation_tokens,
        r.brief_bytes, r.reading_stats, r.plugins, r.skills
    FROM runs r JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
    LEFT JOIN opinion_jobs j ON j.id = s.opinion_job_id
    LEFT JOIN opinion_rounds rd ON rd.id = j.round_id
    WHERE r.ended_at IS NOT NULL
      AND (sqlc.narg('account')::text IS NULL OR r.account = sqlc.narg('account'))
      AND (sqlc.narg('step')::text IS NULL OR s.step_key = sqlc.narg('step'))
      AND (sqlc.narg('provider')::text IS NULL OR r.account || '/' || s.agent_type = sqlc.narg('provider'))
)
SELECT a.id, a.ended_at, a.step, a.provider, a.usage_input_tokens, a.usage_output_tokens, a.usage_cache_read_tokens, a.usage_cache_creation_tokens, a.brief_bytes, a.reading_stats, a.plugins, a.skills, COALESCE(w.workflow_id::text, '')::text AS workflow_key
FROM attempts a LEFT JOIN tasks t ON t.id = a.owner_id
LEFT JOIN workflow_revisions w ON w.id = t.workflow_revision_id
WHERE ((a.ended_at >= @range_start::timestamptz AND a.ended_at < @range_end::timestamptz)
    OR (a.ended_at >= @week_start::timestamptz AND a.ended_at < @week_end::timestamptz))
    AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
      AND (sqlc.narg('workflow')::uuid IS NULL OR w.workflow_id = sqlc.narg('workflow'));

-- name: LargestOutputs :many
WITH attempts AS (
    SELECT r.id, r.session_id, r.ended_at, COALESCE(s.task_id, rd.task_id) AS owner_id,
        COALESCE(s.step_key, '')::text AS step, COALESCE(r.account || '/' || s.agent_type, '')::text AS provider,
        r.usage_requests, r.usage_input_tokens, r.usage_output_tokens, r.usage_cache_read_tokens, r.usage_cache_creation_tokens,
        r.brief_bytes, r.reading_stats, r.plugins, r.skills
    FROM runs r JOIN sessions s ON s.id = r.session_id AND s.agent_type <> 'runner'
    LEFT JOIN opinion_jobs j ON j.id = s.opinion_job_id
    LEFT JOIN opinion_rounds rd ON rd.id = j.round_id
    WHERE r.ended_at IS NOT NULL
      AND (sqlc.narg('account')::text IS NULL OR r.account = sqlc.narg('account'))
      AND (sqlc.narg('step')::text IS NULL OR s.step_key = sqlc.narg('step'))
      AND (sqlc.narg('provider')::text IS NULL OR r.account || '/' || s.agent_type = sqlc.narg('provider'))
)
SELECT a.id AS run_id, g.key::text AS group_name, (g.value->>'largest')::bigint AS amount, a.session_id
FROM attempts a LEFT JOIN tasks t ON t.id = a.owner_id
LEFT JOIN workflow_revisions w ON w.id = t.workflow_revision_id
CROSS JOIN LATERAL jsonb_each(NULLIF(a.reading_stats->'commands', 'null'::jsonb)) AS g
WHERE a.ended_at >= @range_start::timestamptz AND a.ended_at < @range_end::timestamptz
    AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
      AND (sqlc.narg('workflow')::uuid IS NULL OR w.workflow_id = sqlc.narg('workflow'))
    AND (g.value->>'measured')::bigint > 0
ORDER BY 3 DESC, 1, 2 LIMIT 10;
