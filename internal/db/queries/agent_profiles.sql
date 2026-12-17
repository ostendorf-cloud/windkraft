-- SPDX-License-Identifier: Elastic-2.0

-- name: CreateAgentProfile :one
INSERT INTO agent_profiles (name, agent_type, model, arguments)
VALUES (@name, @agent_type, @model, @arguments)
RETURNING id, name, agent_type, model, arguments, created_at, updated_at;

-- name: GetAgentProfile :one
SELECT id, name, agent_type, model, arguments, created_at, updated_at
FROM agent_profiles
WHERE id = @id;

-- name: GetAgentProfileForUpdate :one
SELECT id, name, agent_type, model, arguments, created_at, updated_at
FROM agent_profiles
WHERE id = @id
FOR UPDATE;

-- name: ListAgentProfiles :many
SELECT id, name, agent_type, model, arguments, created_at, updated_at
FROM agent_profiles
WHERE (name, id) > (@after_name::text, @after_id::uuid)
ORDER BY name, id
LIMIT @page_size::int;

-- name: CreateAgentProfileIfAbsent :exec
INSERT INTO agent_profiles (name, agent_type, model, arguments)
VALUES (@name, @agent_type, @model, @arguments)
ON CONFLICT (name) DO NOTHING;

-- name: UpdateAgentProfile :one
UPDATE agent_profiles
SET name = @name, agent_type = @agent_type, model = @model, arguments = @arguments, updated_at = now()
WHERE id = @id
RETURNING id, name, agent_type, model, arguments, created_at, updated_at;

-- name: ExistingAgentProfileNames :many
SELECT name
FROM agent_profiles
WHERE name = ANY(@names::text[])
FOR SHARE;

-- name: CountWorkflowsNamingAgentProfile :one
SELECT count(*)
FROM workflows
WHERE EXISTS (
    SELECT 1
    FROM jsonb_array_elements(document -> 'steps') AS step
    WHERE step -> 'agent' ->> 'agent_profile' = @name::text
);
