-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertHold :one
INSERT INTO task_holds (task_id, reason, until_task_id, user_id, by_orchestrator, created_at)
VALUES (@task_id, @reason, sqlc.narg('until_task_id'), sqlc.narg('user_id'), @by_orchestrator, @created_at)
RETURNING id;

-- name: GetOpenHoldID :one
SELECT id FROM task_holds WHERE task_id = @task_id AND ended_at IS NULL;

-- name: GetHold :one
SELECT task_id, until_task_id, ended_at FROM task_holds WHERE id = @id;

-- Whether an open hold that a person set stands on the task.
-- name: HeldByPerson :one
SELECT EXISTS (SELECT 1 FROM task_holds WHERE task_id = @task_id AND ended_at IS NULL AND NOT by_orchestrator);

-- No row when the task has no open hold.
-- name: EndOpenHold :one
UPDATE task_holds SET ended_at = @ended_at::timestamptz, end_reason = @end_reason::text, updated_at = now()
WHERE task_id = @task_id AND ended_at IS NULL
RETURNING id;

-- The open holds whose awaited task has ended.
-- name: ListFinishedHolds :many
SELECT h.id, h.task_id
FROM task_holds h
JOIN tasks u ON u.id = h.until_task_id
WHERE h.ended_at IS NULL AND u.state IN ('done', 'canceled')
ORDER BY h.id;

-- The open holds of tasks, as the API shows them.
-- name: ListOpenHolds :many
SELECT h.task_id, h.reason, h.created_at, h.by_orchestrator, h.user_id,
       usr.github_login, usr.name AS user_name, usr.avatar_url,
       u.id AS until_id, u.number AS until_number, u.project_id AS until_project_id, u.title AS until_title, u.state AS until_state
FROM task_holds h
LEFT JOIN users usr ON usr.id = h.user_id
LEFT JOIN tasks u ON u.id = h.until_task_id
WHERE h.task_id = ANY(@task_ids::uuid[]) AND h.ended_at IS NULL;

-- What decides whether an item of the orchestrator is overdue. waiting_since is
-- when it began to wait with the orchestrator, hold_ended_at the end of its last
-- hold, or the epoch.
-- name: ListOrchestratorClocks :many
SELECT t.id, t.number, t.title,
       COALESCE(s.started_at, t.attention_at, t.step_entered_at, t.updated_at)::timestamptz AS waiting_since,
       COALESCE((SELECT max(h.ended_at) FROM task_holds h WHERE h.task_id = t.id), 'epoch')::timestamptz AS hold_ended_at,
       EXISTS (SELECT 1 FROM task_holds h WHERE h.task_id = t.id AND h.ended_at IS NULL) AS held
FROM tasks t
LEFT JOIN task_stays s ON s.task_id = t.id AND s.ended_at IS NULL
WHERE t.attention_audience = 'orchestrator'
  AND (t.state = 'needs_attention' OR (t.state = 'active' AND t.step_status = 'waiting_for_person'))
  AND (sqlc.narg('task_id')::uuid IS NULL OR t.id = sqlc.narg('task_id')::uuid)
ORDER BY t.number;

-- Whether the log holds a reaction to the task since a time. An entry that ended
-- a hold is none: ending a hold would else keep the item for ever.
-- name: HasReaction :one
SELECT EXISTS (
    SELECT 1 FROM orchestrator_log
    WHERE task_id = @task_id::uuid AND created_at > @since::timestamptz
      AND state IN ('proposed', 'done', 'declined', 'taken_back')
      AND NOT (operation = 'endTaskHold' AND state = 'done')
      AND NOT (operation = 'holdTask' AND state = 'taken_back')
);

-- The runners that are not ready or not connected and wait with the
-- orchestrator, a runner once for each of the two. since is when its clock
-- started: when it stopped being ready, or when it was reported as not
-- connected.
-- name: ListOrchestratorRunners :many
SELECT r.id, r.name, k.kind::text AS kind, k.cause::text AS cause, k.since::timestamptz AS since
FROM runners r
CROSS JOIN LATERAL (
    VALUES
        ('runner_not_ready', COALESCE(r.not_ready_cause, ''), COALESCE(r.not_ready_since, 'epoch'), r.not_ready_audience),
        ('runner_disconnected', '', COALESCE(r.disconnected_reported_at, 'epoch'), r.disconnected_audience)
) AS k (kind, cause, since, audience)
WHERE k.audience = 'orchestrator' AND r.deleted_at IS NULL
ORDER BY r.name, r.id, k.kind;

-- No row when the runner does not wait with the orchestrator any more.
-- name: HandOverRunner :one
UPDATE runners SET not_ready_audience = 'person'
WHERE id = @id AND not_ready_audience = 'orchestrator' AND deleted_at IS NULL
RETURNING name;

-- The same for a runner that is not connected.
-- name: HandOverDisconnectedRunner :one
UPDATE runners SET disconnected_audience = 'person'
WHERE id = @id AND disconnected_audience = 'orchestrator' AND deleted_at IS NULL
RETURNING name, disconnected_since;

-- name: HandOverRunners :exec
UPDATE runners
SET not_ready_audience = CASE WHEN not_ready_audience IS NOT NULL THEN 'person' END,
    disconnected_audience = CASE WHEN disconnected_audience IS NOT NULL THEN 'person' END
WHERE not_ready_audience = 'orchestrator' OR disconnected_audience = 'orchestrator';
