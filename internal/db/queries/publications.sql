-- SPDX-License-Identifier: Elastic-2.0

-- name: ApprovePublication :exec
INSERT INTO task_publications (task_id, evidence) VALUES ($1, $2)
ON CONFLICT (task_id) DO UPDATE SET evidence = excluded.evidence, approved_at = now(), updated_at = now();

-- name: PublicationEvidence :one
SELECT evidence FROM task_publications WHERE task_id = $1;

-- name: SavePublicationEvidence :exec
UPDATE task_publications SET evidence = $2, updated_at = now() WHERE task_id = $1;

-- name: PublicationDirections :many
SELECT c.body FROM comments c JOIN task_publications p ON p.task_id = c.task_id
WHERE c.task_id = $1 AND c.user_id IS NOT NULL AND NOT c.by_orchestrator
AND c.updated_at > p.approved_at ORDER BY c.updated_at, c.write_order;

-- name: Publishing :one
SELECT EXISTS (SELECT 1 FROM sessions s JOIN runs r ON r.session_id = s.id
WHERE s.runner_id = $1 AND s.agent_type = 'runner' AND r.state IN ('starting','running'));

-- name: PublicationCurrent :one
SELECT EXISTS (
    SELECT 1 FROM runs r
    JOIN sessions s ON s.id = r.session_id
    JOIN task_publications p ON p.task_id = s.task_id
    WHERE r.id = @run_id AND s.task_id = @task_id AND s.agent_type = 'runner'
    AND s.step_key = 'open_pr' AND NOT s.ended
    AND NOT EXISTS (
        SELECT 1 FROM comments c WHERE c.task_id = s.task_id
        AND c.user_id IS NOT NULL AND NOT c.by_orchestrator AND c.updated_at > r.created_at
    )
);
