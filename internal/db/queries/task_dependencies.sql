-- SPDX-License-Identifier: Elastic-2.0

-- name: ListDependenciesOfTasks :many
-- The tasks each task of a page depends on.
SELECT d.task_id, b.id, b.number, b.project_id, b.title, b.state, b.pull_request_url, d.created_by,
       (d.waived_at IS NOT NULL)::boolean AS waived
FROM task_dependencies d
JOIN tasks b ON b.id = d.blocked_by_id
WHERE d.task_id = ANY(@task_ids::uuid[])
ORDER BY d.task_id, b.number;

-- name: ListDependentsOfTasks :many
-- The tasks that depend on each task of a page.
SELECT d.blocked_by_id, t.id, t.number, t.project_id, t.title, t.state, t.pull_request_url, d.created_by,
       (d.waived_at IS NOT NULL)::boolean AS waived
FROM task_dependencies d
JOIN tasks t ON t.id = d.task_id
WHERE d.blocked_by_id = ANY(@task_ids::uuid[])
ORDER BY d.blocked_by_id, t.number;

-- name: ListDependencyChain :many
-- The open tasks behind the direct links of a task, nearest first. A waived
-- link and a done task end their branch.
WITH RECURSIVE chain (id, depth, created_by) AS (
    SELECT d.blocked_by_id, 1, d.created_by
    FROM task_dependencies d
    JOIN tasks b ON b.id = d.blocked_by_id
    WHERE d.task_id = @task_id AND d.waived_at IS NULL AND b.state <> 'done'
    UNION
    SELECT d.blocked_by_id, c.depth + 1, d.created_by
    FROM chain c
    JOIN task_dependencies d ON d.task_id = c.id
    JOIN tasks b ON b.id = d.blocked_by_id
    WHERE d.waived_at IS NULL AND b.state <> 'done' AND c.depth < 50
), nearest AS (
    SELECT DISTINCT ON (id) id, depth, created_by FROM chain ORDER BY id, depth, created_by
)
SELECT b.id, b.number, b.project_id, b.title, b.state, b.pull_request_url, n.created_by
FROM nearest n
JOIN tasks b ON b.id = n.id
WHERE n.depth > 1
ORDER BY n.depth, b.number DESC
LIMIT 50;

-- name: ListOpenDependencies :many
-- The links that are not waived to a task that is not done.
SELECT b.id, b.number, b.state
FROM task_dependencies d
JOIN tasks b ON b.id = d.blocked_by_id
WHERE d.task_id = @task_id AND d.waived_at IS NULL AND b.state <> 'done'
ORDER BY b.number;

-- name: ListDependencyIDs :many
SELECT blocked_by_id FROM task_dependencies WHERE task_id = @task_id;

-- name: AddDependency :execrows
INSERT INTO task_dependencies (task_id, blocked_by_id, created_by)
VALUES (@task_id, @blocked_by_id, @created_by)
ON CONFLICT DO NOTHING;

-- name: RemoveDependencies :exec
DELETE FROM task_dependencies WHERE task_id = @task_id AND blocked_by_id = ANY(@blocked_by_ids::uuid[]);

-- name: WaiveDependencies :exec
-- Marks the links that are open now.
UPDATE task_dependencies d
SET waived_at = now(), updated_at = now()
FROM tasks b
WHERE b.id = d.blocked_by_id AND d.task_id = @task_id AND d.waived_at IS NULL AND b.state <> 'done';

-- One change of dependencies at a time, so two changes cannot form a cycle.
-- name: LockDependencies :exec
SELECT pg_advisory_xact_lock(hashtext('task_dependencies'));

-- name: ListDependencyTargets :many
SELECT id, number, state FROM tasks WHERE id = ANY(@task_ids::uuid[]);

-- name: GetTaskByNumber :one
SELECT id, state FROM tasks WHERE number = @number;

-- name: ListDependencyEdges :many
-- Every link reachable from a task, for the cycle check and its path.
WITH RECURSIVE walk (id) AS (
    SELECT @from_id::uuid
    UNION
    SELECT d.blocked_by_id FROM walk w JOIN task_dependencies d ON d.task_id = w.id
)
SELECT d.task_id, d.blocked_by_id, a.number AS task_number, b.number AS blocked_by_number
FROM walk w
JOIN task_dependencies d ON d.task_id = w.id
JOIN tasks a ON a.id = d.task_id
JOIN tasks b ON b.id = d.blocked_by_id;

-- name: ListHeldTaskIDs :many
SELECT task_id::uuid FROM held_tasks;

-- name: IsTaskHeld :one
SELECT EXISTS (SELECT 1 FROM held_tasks WHERE task_id = @task_id::uuid);

-- name: ListHeldWithCanceledDependency :many
SELECT DISTINCT h.task_id::uuid AS task_id
FROM held_tasks h
JOIN task_dependencies d ON d.task_id = h.task_id
JOIN tasks b ON b.id = d.blocked_by_id
WHERE d.waived_at IS NULL AND b.state = 'canceled';

-- name: ListDependentIDs :many
SELECT t.id, t.project_id
FROM task_dependencies d
JOIN tasks t ON t.id = d.task_id
WHERE d.blocked_by_id = @task_id;

-- name: ResetStepEntered :exec
-- A held task that a removed link frees starts its wait for a runner now.
UPDATE tasks SET step_entered_at = @at, updated_at = now() WHERE id = @id;

-- name: WaitingOnTask :one
-- The reverse of the chain: the open tasks that wait for a task, directly or
-- indirectly, and whether the task or one of them has a target release. A waived
-- link and a finished task end their branch. UNION ends a cycle.
WITH RECURSIVE waiting (id) AS (
    SELECT d.task_id
    FROM task_dependencies d
    JOIN tasks w ON w.id = d.task_id
    WHERE d.blocked_by_id = @task_id AND d.waived_at IS NULL AND w.state NOT IN ('done', 'canceled')
    UNION
    SELECT d.task_id
    FROM waiting c
    JOIN task_dependencies d ON d.blocked_by_id = c.id
    JOIN tasks w ON w.id = d.task_id
    WHERE d.waived_at IS NULL AND w.state NOT IN ('done', 'canceled')
)
SELECT (SELECT count(*) FROM waiting AS w WHERE w.id <> @task_id)::bigint AS open_tasks,
       EXISTS (
           SELECT 1 FROM tasks t
           WHERE t.target_release IS NOT NULL AND (t.id = @task_id OR t.id IN (SELECT w.id FROM waiting AS w))
       )::boolean AS has_release;
