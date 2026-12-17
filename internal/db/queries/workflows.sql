-- SPDX-License-Identifier: Elastic-2.0

-- name: CreateWorkflow :one
INSERT INTO workflows (name, steps)
VALUES (@name, @steps)
RETURNING id, name, version, steps, created_at, updated_at;

-- name: GetWorkflow :one
SELECT id, name, version, steps, created_at, updated_at
FROM workflows
WHERE id = @id;

-- name: GetWorkflowForUpdate :one
SELECT id, name, version, steps, created_at, updated_at
FROM workflows
WHERE id = @id
FOR UPDATE;

-- name: ListWorkflows :many
SELECT id, name, version, steps, created_at, updated_at
FROM workflows
WHERE (name, id) > (@after_name::text, @after_id::uuid)
ORDER BY name, id
LIMIT @page_size::int;

-- name: UpdateWorkflow :one
UPDATE workflows
SET name = @name, steps = @steps, version = version + 1, updated_at = now()
WHERE id = @id
RETURNING id, name, version, steps, created_at, updated_at;

-- name: CountWorkflows :one
SELECT count(*) FROM workflows;

-- name: ExistingWorkflowIDs :many
SELECT id
FROM workflows
WHERE id = ANY(@ids::uuid[]);

-- A task of a project that uses the workflow stands on a step the workflow
-- no longer has: it needs attention.
-- name: MarkTasksOfWorkflowStepMissing :exec
UPDATE tasks
SET state = 'needs_attention', attention_reason = 'step_missing', step_status = NULL, updated_at = now()
WHERE state = 'active'
  AND step_key <> ALL (@step_keys::text[])
  AND project_id IN (SELECT id FROM projects WHERE workflow_id = @workflow_id);

-- name: MarkTasksOfProjectStepMissing :exec
UPDATE tasks
SET state = 'needs_attention', attention_reason = 'step_missing', step_status = NULL, updated_at = now()
WHERE state = 'active'
  AND project_id = @project_id
  AND step_key <> ALL (@step_keys::text[]);

-- Serialises the creation of the defaults when several servers start at once.
-- name: LockDefaults :exec
SELECT pg_advisory_xact_lock(7001);
