-- SPDX-License-Identifier: Elastic-2.0

-- name: CountTasksByState :many
SELECT state, coalesce(step_status, '')::text AS step_status, count(*) AS total
FROM tasks
GROUP BY 1, 2;

-- name: CountTasksNeedingAttention :many
SELECT coalesce(attention_reason, '')::text AS reason, count(*) AS total
FROM tasks
WHERE state = 'needs_attention'
GROUP BY 1;

-- name: CountRunsByState :many
SELECT state, coalesce(failure, '')::text AS failure, count(*) AS total
FROM runs
GROUP BY 1, 2;

-- name: CountRunnersByEnabled :many
SELECT enabled, count(*) AS total,
       count(*) FILTER (WHERE takes_work AND disconnected_since IS NOT NULL) AS disconnected
FROM runners
WHERE deleted_at IS NULL
GROUP BY 1;

-- name: OldestWaitingTasks :many
-- The age of the oldest waiting task for each waiting status, on the clock of
-- the database. A task that waits for a person counts from the open request,
-- so a question inside an agent step counts from when it was asked. A waiting
-- task counts as waiting_tasks says, and one that only paused runners could
-- take does not count.
SELECT w.step_status::text AS step_status,
       extract(epoch FROM now() - min(w.since))::float8 AS age_seconds
FROM (
    SELECT 'waiting' AS step_status, v.waiting_since AS since
    FROM waiting_tasks v
    WHERE NOT v.paused
    UNION ALL
    SELECT 'waiting_for_person', coalesce(r.created_at, t.step_entered_at)
    FROM tasks t
    LEFT JOIN human_requests r ON r.task_id = t.id AND r.closed_at IS NULL
    WHERE t.state = 'active' AND t.step_status = 'waiting_for_person'
) w
GROUP BY w.step_status;

-- name: ListLongWaitingTasks :many
-- The wait counts as for OldestWaitingTasks.
SELECT t.id, t.number, t.project_id, t.runner_id, t.step_key, v.waiting_since::timestamptz AS waiting_since
FROM waiting_tasks v
JOIN tasks t ON t.id = v.task_id
WHERE NOT v.paused AND v.waiting_since < @entered_before::timestamptz
  AND (v.waiting_since, t.id) > (@after_since::timestamptz, @after_id::uuid)
ORDER BY v.waiting_since, t.id
LIMIT @page_size;

-- name: WaitingSince :one
-- When the wait of a waiting task started. No row when the view knows no start.
SELECT waiting_since::timestamptz FROM waiting_tasks WHERE task_id = @task_id AND waiting_since IS NOT NULL;
