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
-- so a question inside an agent step counts from when it was asked. A task held
-- by a dependency does not count, and a released one counts from the moment its
-- last dependency was done or waived.
SELECT t.step_status::text AS step_status,
       extract(epoch FROM now() - min(CASE WHEN t.step_status = 'waiting_for_person'
                                           THEN coalesce(r.created_at, t.step_entered_at)
                                           ELSE greatest(t.step_entered_at,
                                                (SELECT max(coalesce(d.waived_at, b.state_changed_at))
                                                 FROM task_dependencies d JOIN tasks b ON b.id = d.blocked_by_id
                                                 WHERE d.task_id = t.id AND (d.waived_at IS NOT NULL OR b.state = 'done'))) END))::float8 AS age_seconds
FROM tasks t
LEFT JOIN human_requests r ON r.task_id = t.id AND r.closed_at IS NULL
WHERE t.state = 'active' AND t.step_status IN ('waiting', 'waiting_for_person')
  AND NOT EXISTS (SELECT 1 FROM held_tasks h WHERE h.task_id = t.id)
GROUP BY t.step_status;

-- name: ListLongWaitingTasks :many
-- The wait counts as for OldestWaitingTasks.
SELECT id, number, project_id, runner_id, step_key, waiting_since::timestamptz AS waiting_since
FROM (
    SELECT t.id, t.number, t.project_id, t.runner_id, t.step_key,
           greatest(t.step_entered_at,
                    (SELECT max(coalesce(d.waived_at, b.state_changed_at))
                     FROM task_dependencies d JOIN tasks b ON b.id = d.blocked_by_id
                     WHERE d.task_id = t.id AND (d.waived_at IS NOT NULL OR b.state = 'done'))) AS waiting_since
    FROM tasks t
    WHERE t.state = 'active' AND t.step_status = 'waiting'
      AND NOT EXISTS (SELECT 1 FROM held_tasks h WHERE h.task_id = t.id)
) w
WHERE waiting_since < @entered_before::timestamptz
ORDER BY waiting_since
LIMIT @page_size;
