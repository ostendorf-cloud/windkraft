-- SPDX-License-Identifier: Elastic-2.0

-- The runs that were live in a half open range: created before its end, and
-- ended after its start or still live. group_by is 'runner', 'account' or
-- 'step'. A run without a task, a turn of a chat or a sorting of a message,
-- counts too and has the step key '@chat' or '@sort'. The order is by creation,
-- so the newest label of a key comes last.
-- name: ListRunsLiveInRange :many
SELECT
    r.created_at,
    r.ended_at,
    CASE @group_by::text
        WHEN 'runner' THEN rn.id::text
        WHEN 'account' THEN COALESCE(r.account, '')
        ELSE CASE
            WHEN s.initiative_id IS NOT NULL THEN '@chat'
            WHEN s.message_id IS NOT NULL THEN '@sort'
            ELSE s.step_key
        END
    END::text AS key,
    CASE @group_by::text
        WHEN 'runner' THEN rn.name
        WHEN 'account' THEN COALESCE(r.account, '')
        ELSE s.step_name
    END::text AS label
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN runners rn ON rn.id = s.runner_id
LEFT JOIN tasks t ON t.id = s.task_id
WHERE r.created_at < @range_end::timestamptz
  AND (r.ended_at > @range_start::timestamptz OR r.state IN ('starting', 'running'))
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('account')::text IS NULL OR r.account = sqlc.narg('account'))
  AND (sqlc.narg('runner_id')::uuid IS NULL OR s.runner_id = sqlc.narg('runner_id'))
ORDER BY r.created_at, r.id;

-- The runs that ended in a half open range, counted in fixed buckets that start
-- at @range_start by what decides their ending. revision_id is the revision of
-- the task, or the newest one of the workflow of its project while it has none.
-- It is null for a run without a task.
-- name: CountRunEndings :many
SELECT
    date_bin(@bucket::interval, r.ended_at, @range_start::timestamptz)::timestamptz AS bucket_start,
    COALESCE(t.workflow_revision_id, w.revision_id) AS revision_id,
    COALESCE(s.step_key, '')::text AS step_key,
    COALESCE(r.outcome, '')::text AS outcome,
    r.state,
    COALESCE(r.failure, '')::text AS failure,
    count(*)::bigint AS runs
FROM runs r
JOIN sessions s ON s.id = r.session_id
LEFT JOIN tasks t ON t.id = s.task_id
LEFT JOIN projects p ON p.id = t.project_id
LEFT JOIN workflows w ON w.id = p.workflow_id
WHERE r.ended_at >= @range_start::timestamptz AND r.ended_at < @range_end::timestamptz
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('account')::text IS NULL OR r.account = sqlc.narg('account'))
  AND (sqlc.narg('runner_id')::uuid IS NULL OR s.runner_id = sqlc.narg('runner_id'))
GROUP BY 1, 2, 3, 4, 5, 6
ORDER BY 1, 3, 4, 5, 6;

-- The newest runs of a range that hit their time limit.
-- name: ListTimedOutRuns :many
SELECT
    r.id AS run_id,
    s.id AS session_id,
    t.number AS task_number,
    t.title AS task_title,
    CASE
        WHEN s.initiative_id IS NOT NULL THEN '@chat'
        WHEN s.message_id IS NOT NULL THEN '@sort'
        ELSE s.step_key
    END::text AS step_key,
    s.step_name,
    rn.id AS runner_id,
    rn.name AS runner_name,
    r.created_at,
    r.ended_at::timestamptz AS ended_at
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN runners rn ON rn.id = s.runner_id
LEFT JOIN tasks t ON t.id = s.task_id
WHERE r.failure = 'timeout'
  AND r.ended_at >= @range_start::timestamptz AND r.ended_at < @range_end::timestamptz
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('account')::text IS NULL OR r.account = sqlc.narg('account'))
  AND (sqlc.narg('runner_id')::uuid IS NULL OR s.runner_id = sqlc.narg('runner_id'))
ORDER BY r.ended_at DESC, r.id DESC
LIMIT @page_size::int;
