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
SELECT enabled, count(*) AS total
FROM runners
WHERE deleted_at IS NULL
GROUP BY 1;

-- name: OldestWaitingTasks :many
-- The age of the oldest waiting task for each waiting status, on the clock of
-- the database. A task that waits for a person counts from the open request,
-- so a question inside an agent step counts from when it was asked.
SELECT t.step_status::text AS step_status,
       extract(epoch FROM now() - min(CASE WHEN t.step_status = 'waiting_for_person'
                                           THEN coalesce(r.created_at, t.step_entered_at)
                                           ELSE t.step_entered_at END))::float8 AS age_seconds
FROM tasks t
LEFT JOIN human_requests r ON r.task_id = t.id AND r.closed_at IS NULL
WHERE t.state = 'active' AND t.step_status IN ('waiting', 'waiting_for_person')
GROUP BY t.step_status;

-- name: ListLongWaitingTasks :many
SELECT id, number, project_id, runner_id, step_key, step_entered_at
FROM tasks
WHERE state = 'active' AND step_status = 'waiting'
  AND step_entered_at < @entered_before::timestamptz
ORDER BY step_entered_at
LIMIT @page_size;
