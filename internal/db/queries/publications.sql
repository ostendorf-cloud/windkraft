-- SPDX-License-Identifier: Elastic-2.0

-- name: ApprovePublication :exec
INSERT INTO task_publications (task_id, evidence, approved_at) VALUES ($1, $2, COALESCE(sqlc.narg(cutoff)::timestamptz, now()))
ON CONFLICT (task_id) DO UPDATE SET evidence = excluded.evidence, approved_at = excluded.approved_at, updated_at = now();

-- name: PublicationEvidence :one
SELECT evidence FROM task_publications WHERE task_id = $1;

-- name: SavePublicationEvidence :exec
INSERT INTO task_publications (task_id, evidence, approved_at)
SELECT t.id, @evidence::jsonb, t.created_at FROM tasks t WHERE t.id = @task_id
ON CONFLICT (task_id) DO UPDATE SET evidence = excluded.evidence, updated_at = now();

-- name: PublicationDirections :many
SELECT c.body FROM comments c JOIN task_publications p ON p.task_id = c.task_id
WHERE c.task_id = $1 AND c.user_id IS NOT NULL AND NOT c.by_orchestrator
  AND c.updated_at > p.approved_at
  AND (c.kind = 'comment' OR (
      c.kind = 'response' AND c.outcome IN ('approve', 'reject') AND c.created_at > p.approved_at
  ))
ORDER BY c.updated_at, c.write_order;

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
    AND p.evidence->>'Secure' = 'true' AND p.evidence->>'Reviewed' = 'true'
    AND (SELECT count(*) FROM task_step_counters c WHERE c.task_id = s.task_id
         AND c.step_key IN ('review', 'security') AND c.approval_outcome = 'approved'
         AND c.approval_identity = p.evidence->'Input'->>'Diff') = 2
);

-- name: PersonalPublicationApproval :one
SELECT EXISTS (
    SELECT 1 FROM comments c JOIN task_publications p ON p.task_id = c.task_id
    WHERE c.task_id = $1 AND c.kind = 'response' AND c.step_key = 'plan_approval'
      AND c.outcome = 'approve' AND c.created_at = p.approved_at
      AND c.user_id IS NOT NULL AND NOT c.by_orchestrator
);

-- name: PreviousPublicationApproval :one
SELECT c.body, c.created_at, c.step_key FROM comments c
WHERE c.task_id = @task_id AND (NOT @named::boolean OR c.step_key = 'plan_approval') AND c.kind = 'response' AND c.outcome = 'approve'
  AND c.user_id IS NOT NULL AND NOT c.by_orchestrator
ORDER BY (c.step_key = 'plan_approval') DESC,
         CASE WHEN c.step_key = 'plan_approval' THEN c.write_order END DESC,
         c.write_order
LIMIT 1;
