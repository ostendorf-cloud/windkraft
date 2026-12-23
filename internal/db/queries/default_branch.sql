-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertDefaultBranchCheck :exec
INSERT INTO default_branch_checks (project_id) VALUES (@project_id) ON CONFLICT (project_id) DO NOTHING;

-- name: GetDefaultBranchCheckForUpdate :one
SELECT project_id, state, head_sha, red_checks, error, checked_at, held_since, lifted_at, lifted_by_user_id,
       lifted_checks, repair_task_id, repair_head_sha, created_at, updated_at
FROM default_branch_checks
WHERE project_id = @project_id
FOR UPDATE;

-- name: ListDefaultBranchChecks :many
SELECT d.project_id, d.state, d.head_sha, d.red_checks, d.error, d.checked_at, d.held_since, d.lifted_at,
       d.repair_task_id, t.number AS repair_task_number
FROM default_branch_checks d
LEFT JOIN tasks t ON t.id = d.repair_task_id
WHERE d.project_id = ANY(@project_ids::uuid[]);

-- name: SaveDefaultBranchCheck :exec
UPDATE default_branch_checks
SET state = @state, head_sha = @head_sha, red_checks = @red_checks, error = @error, checked_at = @checked_at,
    held_since = @held_since, lifted_at = @lifted_at, lifted_by_user_id = @lifted_by_user_id,
    lifted_checks = @lifted_checks, repair_task_id = @repair_task_id, repair_head_sha = @repair_head_sha,
    updated_at = now()
WHERE project_id = @project_id;

-- name: DeleteDefaultBranchCheck :execrows
DELETE FROM default_branch_checks WHERE project_id = @project_id;

-- name: DeleteDefaultBranchChecks :exec
DELETE FROM default_branch_checks;

-- name: ListWatchedProjects :many
SELECT id, repository_url, default_branch
FROM projects
WHERE NOT archived
ORDER BY id;

-- name: LockDefaultBranch :exec
-- One look at a time decides about the repair task of a repository and branch.
SELECT pg_advisory_xact_lock(hashtextextended(@branch_key::text, 0));

-- name: ListOpenRepairTasks :many
SELECT p.id AS project_id, p.repository_url, t.id AS task_id
FROM default_branch_checks d
JOIN projects p ON p.id = d.project_id
JOIN tasks t ON t.id = d.repair_task_id
WHERE p.default_branch = @default_branch AND t.state NOT IN ('done', 'canceled')
ORDER BY t.number;

-- name: IsTaskOpen :one
SELECT EXISTS (SELECT 1 FROM tasks WHERE id = @id AND state NOT IN ('done', 'canceled'));

-- name: ListHeldMergeChecks :many
SELECT c.id, c.task_id, c.runner_id
FROM checks c
JOIN merge_held_tasks h ON h.task_id = c.task_id
WHERE c.state = 'pending' AND c.action = 'merge_pull_request'
ORDER BY c.task_id;

-- name: GetMergeHeldSince :one
SELECT held_since FROM merge_held_tasks WHERE task_id = @task_id;
