-- SPDX-License-Identifier: Elastic-2.0

-- One report at a time, so two tasks cannot close as duplicates of each other.
-- name: LockReports :exec
SELECT pg_advisory_xact_lock(hashtext('task_reports'));

-- A duplicate stays one when its task reports again.
-- name: UpsertReport :exec
INSERT INTO task_reports (task_id, reporter_id, duplicate)
VALUES (@task_id, @reporter_id, @duplicate)
ON CONFLICT (task_id, reporter_id) DO UPDATE
SET duplicate = task_reports.duplicate OR EXCLUDED.duplicate, updated_at = now();

-- name: GetOriginalOfDuplicate :one
SELECT task_id FROM task_reports WHERE reporter_id = @reporter_id AND duplicate;

-- name: TaskTakesReports :one
SELECT EXISTS (SELECT 1 FROM tasks_taking_reports WHERE task_id = @task_id::uuid);

-- The three queries that follow move the reports of a task to another one, in
-- this order. The new original itself is left out, and a task that reported
-- both keeps one row.
-- name: CopyReports :exec
INSERT INTO task_reports (task_id, reporter_id, duplicate, created_at)
SELECT @to_id::uuid, r.reporter_id, false, r.created_at
FROM task_reports r
WHERE r.task_id = @from_id::uuid AND r.reporter_id <> @to_id::uuid
ON CONFLICT DO NOTHING;

-- name: DeleteReportsOfTask :many
DELETE FROM task_reports WHERE task_id = @task_id RETURNING reporter_id, duplicate;

-- name: MarkDuplicates :exec
UPDATE task_reports SET duplicate = true, updated_at = now()
WHERE task_id = @task_id AND reporter_id = ANY(@reporter_ids::uuid[]);

-- The facts that came from the new original itself stay where they are.
-- name: MoveReportComments :exec
UPDATE comments SET task_id = @to_id::uuid, updated_at = now()
WHERE task_id = @from_id::uuid AND kind = 'system' AND code = 'reported_again'
  AND NOT starts_with(body, '#' || (SELECT number FROM tasks WHERE id = @to_id::uuid)::text || ':');

-- name: DeleteDuplicateLink :one
DELETE FROM task_reports WHERE reporter_id = @reporter_id AND duplicate RETURNING task_id;

-- name: CountReportsOfTasks :many
SELECT task_id, count(*) AS reporters
FROM task_reports
WHERE task_id = ANY(@task_ids::uuid[])
GROUP BY task_id;

-- name: ListReportsOfTask :many
SELECT t.id, t.number, t.project_id, t.title, t.state, r.duplicate, r.created_at
FROM task_reports r
JOIN tasks t ON t.id = r.reporter_id
WHERE r.task_id = @task_id
ORDER BY r.created_at DESC, t.number DESC
LIMIT 50;

-- name: GetDuplicateOf :one
SELECT t.id, t.number, t.project_id, t.title, t.state
FROM task_reports r
JOIN tasks t ON t.id = r.task_id
WHERE r.reporter_id = @reporter_id AND r.duplicate;

-- Whether another open task waits for this one.
-- name: HasWaitingDependents :one
SELECT EXISTS (
    SELECT 1 FROM task_dependencies d
    JOIN tasks t ON t.id = d.task_id
    WHERE d.blocked_by_id = @task_id AND d.waived_at IS NULL AND t.state NOT IN ('done', 'canceled')
);
