-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertUsageReporter :one
INSERT INTO usage_reporters (user_id, name, account, token_hash, created_at, updated_at)
VALUES (@user_id, @name, @account, @token_hash, @created_at, @created_at)
RETURNING id, name, account, agent_type, last_report_at, created_at;

-- The computers of a person that are not revoked, newest first.
-- name: ListUsageReporters :many
SELECT id, name, account, agent_type, last_report_at, created_at
FROM usage_reporters
WHERE user_id = @user_id AND revoked_at IS NULL
ORDER BY created_at DESC, id DESC
LIMIT 200;

-- name: CountUsageReporters :one
SELECT count(*)::bigint FROM usage_reporters WHERE user_id = @user_id AND revoked_at IS NULL;

-- name: RevokeUsageReporter :execrows
UPDATE usage_reporters
SET token_hash = NULL, revoked_at = @now::timestamptz, updated_at = @now::timestamptz
WHERE id = @id AND user_id = @user_id AND revoked_at IS NULL;

-- name: GetUsageReporterByHash :one
SELECT r.id, r.name, r.account, r.agent_type, r.token_hash, u.github_id, u.github_login
FROM usage_reporters r
JOIN users u ON u.id = r.user_id
WHERE r.token_hash = @token_hash AND r.revoked_at IS NULL;

-- name: TouchUsageReporter :exec
UPDATE usage_reporters SET last_report_at = @now::timestamptz, updated_at = @now::timestamptz WHERE id = @id;

-- Holds the computer until the transaction ends, so that its reports are stored
-- one after the other and none of them passes the limit of models.
-- name: LockUsageReporter :exec
SELECT id FROM usage_reporters WHERE id = @id FOR NO KEY UPDATE;

-- The models a computer has requests of, each once. It jumps from one model to
-- the next in the index, so it does not read every request.
-- name: ListExternalModels :many
WITH RECURSIVE models AS (
    (SELECT f.model FROM external_requests f WHERE f.reporter_id = @reporter_id ORDER BY f.model LIMIT 1)
    UNION ALL
    SELECT n.model FROM models m CROSS JOIN LATERAL (
        SELECT e.model FROM external_requests e
        WHERE e.reporter_id = @reporter_id AND e.model > m.model ORDER BY e.model LIMIT 1
    ) n
)
SELECT model FROM models;

-- Stores a batch of requests of one computer, given as a JSON array with the
-- hashes in hex. A request that is stored already is skipped, and so is one that
-- a run of windkraft reported: a person who resumes the session of a run by hand
-- would count it twice. Runs are compared between range_start and range_end.
-- name: InsertExternalRequests :execrows
WITH of_runs AS MATERIALIZED (
    SELECT sha256(convert_to(u.request_id, 'UTF8')) AS hash
    FROM usage_events u
    WHERE u.occurred_at >= @range_start::timestamptz AND u.occurred_at <= @range_end::timestamptz
)
INSERT INTO external_requests (
    reporter_id, request_hash, session_hash, model, input_tokens, output_tokens, cache_read_tokens,
    cache_creation_tokens, cost_micros, input_cost_micros, output_cost_micros, cache_read_cost_micros,
    cache_write_cost_micros, cache_saved_micros, occurred_at
)
SELECT
    @reporter_id::uuid, decode(e.request_hash, 'hex'), decode(e.session_hash, 'hex'), e.model, e.input_tokens,
    e.output_tokens, e.cache_read_tokens, e.cache_creation_tokens, e.cost_micros, e.input_cost_micros,
    e.output_cost_micros, e.cache_read_cost_micros, e.cache_write_cost_micros, e.cache_saved_micros, e.occurred_at
FROM jsonb_to_recordset(@requests::jsonb) AS e(
    request_hash text, session_hash text, model text, input_tokens bigint, output_tokens bigint,
    cache_read_tokens bigint, cache_creation_tokens bigint, cost_micros bigint, input_cost_micros bigint,
    output_cost_micros bigint, cache_read_cost_micros bigint, cache_write_cost_micros bigint,
    cache_saved_micros bigint, occurred_at timestamptz
)
WHERE NOT EXISTS (SELECT 1 FROM of_runs o WHERE o.hash = decode(e.request_hash, 'hex'))
ON CONFLICT (request_hash) DO NOTHING;

-- The requests of external sessions in a half open range by UTC day and one key,
-- with the columns of UsageReport. They have no run, so no run time. The groups
-- project, task and step give one key for all of them: they have none.
-- name: ExternalUsageReportRows :many
SELECT
    date_trunc('day', e.occurred_at AT TIME ZONE 'UTC')::date AS day,
    (CASE @group_by::text
        WHEN 'account' THEN r.account
        WHEN 'model' THEN e.model
        WHEN 'provider' THEN r.account || '/' || r.agent_type
        WHEN 'agent_type' THEN r.agent_type
        WHEN '' THEN ''
        ELSE '@external'
    END)::text AS key,
    (CASE @group_by::text
        WHEN 'account' THEN r.account
        WHEN 'model' THEN e.model
        WHEN 'provider' THEN r.account || '/' || r.agent_type
        WHEN 'agent_type' THEN r.agent_type
        ELSE ''
    END)::text AS label,
    CASE WHEN @group_by::text IN ('account', 'provider') THEN COALESCE(pa.family, '') ELSE '' END::text AS account_family,
    count(*)::bigint AS requests,
    count(e.cost_micros)::bigint AS costed_requests,
    COALESCE(sum(e.input_tokens), 0)::bigint AS input_tokens,
    COALESCE(sum(e.output_tokens), 0)::bigint AS output_tokens,
    COALESCE(sum(e.cache_read_tokens), 0)::bigint AS cache_read_tokens,
    COALESCE(sum(e.cache_creation_tokens), 0)::bigint AS cache_creation_tokens,
    COALESCE(sum(e.cost_micros), 0)::bigint AS cost_micros,
    count(e.input_cost_micros)::bigint AS split_requests,
    COALESCE(sum(e.input_cost_micros), 0)::bigint AS input_cost_micros,
    COALESCE(sum(e.output_cost_micros), 0)::bigint AS output_cost_micros,
    COALESCE(sum(e.cache_read_cost_micros), 0)::bigint AS cache_read_cost_micros,
    COALESCE(sum(e.cache_write_cost_micros), 0)::bigint AS cache_write_cost_micros,
    COALESCE(sum(e.cache_saved_micros), 0)::bigint AS cache_saved_micros
FROM external_requests e
JOIN usage_reporters r ON r.id = e.reporter_id
LEFT JOIN provider_accounts pa ON pa.name = r.account
WHERE e.occurred_at >= @range_start::timestamptz AND e.occurred_at < @range_end::timestamptz
  AND (sqlc.narg('account')::text IS NULL OR r.account = sqlc.narg('account'))
GROUP BY 1, 2, 3, 4
ORDER BY 1, 3, 2;

-- As ExternalUsageReportRows, in fixed buckets that start at @range_start.
-- name: ExternalUsageSeriesRows :many
SELECT
    date_bin(@bucket::interval, e.occurred_at, @range_start::timestamptz)::timestamptz AS bucket_start,
    (CASE @group_by::text
        WHEN 'account' THEN r.account
        WHEN 'model' THEN e.model
        WHEN 'provider' THEN r.account || '/' || r.agent_type
        WHEN 'agent_type' THEN r.agent_type
        WHEN '' THEN ''
        ELSE '@external'
    END)::text AS key,
    (CASE @group_by::text
        WHEN 'account' THEN r.account
        WHEN 'model' THEN e.model
        WHEN 'provider' THEN r.account || '/' || r.agent_type
        WHEN 'agent_type' THEN r.agent_type
        ELSE ''
    END)::text AS label,
    CASE WHEN @group_by::text IN ('account', 'provider') THEN COALESCE(pa.family, '') ELSE '' END::text AS account_family,
    count(*)::bigint AS requests,
    count(e.cost_micros)::bigint AS costed_requests,
    COALESCE(sum(e.input_tokens), 0)::bigint AS input_tokens,
    COALESCE(sum(e.output_tokens), 0)::bigint AS output_tokens,
    COALESCE(sum(e.cache_read_tokens), 0)::bigint AS cache_read_tokens,
    COALESCE(sum(e.cache_creation_tokens), 0)::bigint AS cache_creation_tokens,
    COALESCE(sum(e.cost_micros), 0)::bigint AS cost_micros,
    count(e.input_cost_micros)::bigint AS split_requests,
    COALESCE(sum(e.input_cost_micros), 0)::bigint AS input_cost_micros,
    COALESCE(sum(e.output_cost_micros), 0)::bigint AS output_cost_micros,
    COALESCE(sum(e.cache_read_cost_micros), 0)::bigint AS cache_read_cost_micros,
    COALESCE(sum(e.cache_write_cost_micros), 0)::bigint AS cache_write_cost_micros,
    COALESCE(sum(e.cache_saved_micros), 0)::bigint AS cache_saved_micros
FROM external_requests e
JOIN usage_reporters r ON r.id = e.reporter_id
LEFT JOIN provider_accounts pa ON pa.name = r.account
WHERE e.occurred_at >= @range_start::timestamptz AND e.occurred_at < @range_end::timestamptz
  AND (sqlc.narg('account')::text IS NULL OR r.account = sqlc.narg('account'))
GROUP BY 1, 2, 3, 4
ORDER BY 1, 3, 2;

-- The external sessions of a half open range by name, account and model, most
-- tokens first.
-- name: ExternalSessionUsage :many
SELECT
    r.name, r.account, e.model,
    count(DISTINCT e.session_hash)::bigint AS sessions,
    max(e.occurred_at)::timestamptz AS last_request_at,
    count(*)::bigint AS requests,
    count(e.cost_micros)::bigint AS costed_requests,
    COALESCE(sum(e.input_tokens), 0)::bigint AS input_tokens,
    COALESCE(sum(e.output_tokens), 0)::bigint AS output_tokens,
    COALESCE(sum(e.cache_read_tokens), 0)::bigint AS cache_read_tokens,
    COALESCE(sum(e.cache_creation_tokens), 0)::bigint AS cache_creation_tokens,
    COALESCE(sum(e.cost_micros), 0)::bigint AS cost_micros,
    count(e.input_cost_micros)::bigint AS split_requests,
    COALESCE(sum(e.input_cost_micros), 0)::bigint AS input_cost_micros,
    COALESCE(sum(e.output_cost_micros), 0)::bigint AS output_cost_micros,
    COALESCE(sum(e.cache_read_cost_micros), 0)::bigint AS cache_read_cost_micros,
    COALESCE(sum(e.cache_write_cost_micros), 0)::bigint AS cache_write_cost_micros,
    COALESCE(sum(e.cache_saved_micros), 0)::bigint AS cache_saved_micros
FROM external_requests e
JOIN usage_reporters r ON r.id = e.reporter_id
WHERE e.occurred_at >= @range_start::timestamptz AND e.occurred_at < @range_end::timestamptz
  AND (sqlc.narg('account')::text IS NULL OR r.account = sqlc.narg('account'))
GROUP BY r.name, r.account, e.model
ORDER BY sum(e.input_tokens) + sum(e.output_tokens) + sum(e.cache_read_tokens) + sum(e.cache_creation_tokens) DESC,
    r.name, r.account, e.model;

-- The sessions of a half open range, each once, whatever its models.
-- name: CountExternalSessions :one
SELECT count(DISTINCT e.session_hash)::bigint
FROM external_requests e
JOIN usage_reporters r ON r.id = e.reporter_id
WHERE e.occurred_at >= @range_start::timestamptz AND e.occurred_at < @range_end::timestamptz
  AND (sqlc.narg('account')::text IS NULL OR r.account = sqlc.narg('account'));
