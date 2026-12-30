-- SPDX-License-Identifier: Elastic-2.0

-- name: ApprovePublication :exec
INSERT INTO task_publications (task_id, evidence) VALUES ($1, $2)
ON CONFLICT (task_id) DO UPDATE SET evidence = excluded.evidence, approved_at = now();

-- name: PublicationEvidence :one
SELECT evidence FROM task_publications WHERE task_id = $1;

-- name: SavePublicationEvidence :exec
UPDATE task_publications SET evidence = $2 WHERE task_id = $1;

-- name: PublicationDirections :many
SELECT c.body FROM comments c JOIN task_publications p ON p.task_id = c.task_id
WHERE c.task_id = $1 AND c.user_id IS NOT NULL AND NOT c.by_orchestrator
AND c.updated_at > p.approved_at ORDER BY c.updated_at, c.write_order;

-- name: Publishing :one
SELECT EXISTS (SELECT 1 FROM sessions s JOIN runs r ON r.session_id = s.id
WHERE s.runner_id = $1 AND s.agent_type = 'runner' AND r.state IN ('starting','running'));
