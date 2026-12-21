-- SPDX-License-Identifier: Elastic-2.0

-- name: CreateWorkflow :one
INSERT INTO workflows (name, document)
VALUES (@name, @document)
RETURNING id, name, version, document, created_at, updated_at;

-- name: GetWorkflow :one
SELECT id, name, version, document, created_at, updated_at
FROM workflows
WHERE id = @id;

-- name: GetWorkflowForShare :one
SELECT id, name, version, document, created_at, updated_at
FROM workflows
WHERE id = @id
FOR SHARE;

-- name: GetWorkflowForUpdate :one
SELECT id, name, version, document, created_at, updated_at
FROM workflows
WHERE id = @id
FOR UPDATE;

-- name: ListWorkflows :many
SELECT id, name, version, document, created_at, updated_at
FROM workflows
WHERE (name, id) > (@after_name::text, @after_id::uuid)
ORDER BY name, id
LIMIT @page_size::int;

-- name: UpdateWorkflow :one
UPDATE workflows
SET name = @name, document = @document, version = version + 1, updated_at = now()
WHERE id = @id
RETURNING id, name, version, document, created_at, updated_at;

-- name: CountWorkflows :one
SELECT count(*) FROM workflows;

-- name: ExistingWorkflowIDs :many
SELECT id
FROM workflows
WHERE id = ANY(@ids::uuid[]);

-- Serializes the creation of the defaults when several servers start at once.
-- name: LockDefaults :exec
SELECT pg_advisory_xact_lock(7001);

-- name: ListWorkflowsForUpdate :many
SELECT id, name, version, document, created_at, updated_at
FROM workflows
ORDER BY id
FOR UPDATE;
