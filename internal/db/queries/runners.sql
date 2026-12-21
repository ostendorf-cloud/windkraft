-- SPDX-License-Identifier: Elastic-2.0

-- name: CreateRunner :one
INSERT INTO runners (name, account, enabled, read_access, token_hash)
VALUES (@name, @account, @enabled, @read_access, @token_hash)
RETURNING id;

-- name: GetRunner :one
SELECT id, name, account, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access, refused_reason, refused_until
FROM runners_public
WHERE id = @id;

-- name: ListRunners :many
SELECT id, name, account, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access, refused_reason, refused_until
FROM runners_public
WHERE (name, id) > (@after_name::text, @after_id::uuid)
ORDER BY name, id
LIMIT @page_size::int;

-- name: UpdateRunner :one
UPDATE runners
SET name = @name, account = @account, enabled = @enabled, read_access = @read_access, updated_at = now()
WHERE id = @id
RETURNING id;

-- name: SetRunnerTokenHash :one
UPDATE runners
SET token_hash = @token_hash, updated_at = now()
WHERE id = @id
RETURNING id;

-- name: DeleteRunnerCapacities :exec
DELETE FROM runner_capacities WHERE runner_id = @runner_id;

-- name: InsertRunnerCapacities :exec
INSERT INTO runner_capacities (runner_id, agent_type, slots, account)
SELECT @runner_id::uuid, unnest(@agent_types::text[]), unnest(@slots::int[]), unnest(@accounts::text[]);

-- name: ListRunnerCapacities :many
SELECT runner_id, agent_type, slots, account
FROM runner_capacities
WHERE runner_id = ANY(@runner_ids::uuid[])
ORDER BY runner_id, agent_type;

-- name: ExistingRunnerIDs :many
SELECT id
FROM runners
WHERE id = ANY(@ids::uuid[]);

-- The one query that reads the hash: the lookup by the token a runner presents.
-- name: GetRunnerByTokenHash :one
SELECT id, name, account, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access
FROM runners
WHERE token_hash = @token_hash;
