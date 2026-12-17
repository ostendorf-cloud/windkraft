-- SPDX-License-Identifier: Elastic-2.0

-- name: CreateRunner :one
INSERT INTO runners (name, account, enabled, token_hash)
VALUES (@name, @account, @enabled, @token_hash)
RETURNING id, name, account, enabled, token_hash, last_seen_at, version, agent_types, problems, created_at, updated_at;

-- name: GetRunner :one
SELECT id, name, account, enabled, token_hash, last_seen_at, version, agent_types, problems, created_at, updated_at
FROM runners
WHERE id = @id;

-- name: ListRunners :many
SELECT id, name, account, enabled, token_hash, last_seen_at, version, agent_types, problems, created_at, updated_at
FROM runners
WHERE (name, id) > (@after_name::text, @after_id::uuid)
ORDER BY name, id
LIMIT @page_size::int;

-- name: UpdateRunner :one
UPDATE runners
SET name = @name, account = @account, enabled = @enabled, updated_at = now()
WHERE id = @id
RETURNING id, name, account, enabled, token_hash, last_seen_at, version, agent_types, problems, created_at, updated_at;

-- name: SetRunnerTokenHash :one
UPDATE runners
SET token_hash = @token_hash, updated_at = now()
WHERE id = @id
RETURNING id, name, account, enabled, token_hash, last_seen_at, version, agent_types, problems, created_at, updated_at;

-- name: DeleteRunnerCapacities :exec
DELETE FROM runner_capacities WHERE runner_id = @runner_id;

-- name: InsertRunnerCapacity :exec
INSERT INTO runner_capacities (runner_id, agent_type, slots)
VALUES (@runner_id, @agent_type, @slots);

-- name: ListRunnerCapacities :many
SELECT runner_id, agent_type, slots
FROM runner_capacities
WHERE runner_id = ANY(@runner_ids::uuid[])
ORDER BY runner_id, agent_type;

-- name: ExistingRunnerIDs :many
SELECT id
FROM runners
WHERE id = ANY(@ids::uuid[]);
