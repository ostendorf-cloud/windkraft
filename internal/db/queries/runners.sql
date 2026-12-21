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
-- Removes the capacities that are not in the list. A capacity that stays keeps its sign-in state.
DELETE FROM runner_capacities WHERE runner_id = @runner_id AND NOT (agent_type = ANY(@keep::text[]));

-- name: InsertRunnerCapacities :exec
INSERT INTO runner_capacities (runner_id, agent_type, slots, account)
SELECT @runner_id::uuid, unnest(@agent_types::text[]), unnest(@slots::int[]), unnest(@accounts::text[])
ON CONFLICT (runner_id, agent_type) DO UPDATE
SET slots = EXCLUDED.slots, account = EXCLUDED.account, updated_at = now();

-- name: ListRunnerCapacities :many
SELECT runner_id, agent_type, slots, account, sign_in_state, sign_in_kind, sign_in_ends_at, sign_in_reason, sign_in_checked_at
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

-- name: SetCapacitySignIn :exec
-- The sign-in state a runner reported for one agent type. Nothing else is stored of it.
UPDATE runner_capacities
SET sign_in_state = @state, sign_in_kind = @kind, sign_in_ends_at = @ends_at, sign_in_reason = @reason, sign_in_checked_at = @checked_at
WHERE runner_id = @runner_id AND agent_type = @agent_type;

-- name: ResetCapacitySignIn :exec
-- A runner that does not report keeps no old state.
UPDATE runner_capacities
SET sign_in_state = 'unknown', sign_in_kind = NULL, sign_in_ends_at = NULL, sign_in_reason = NULL, sign_in_checked_at = NULL
WHERE runner_id = @runner_id AND NOT (agent_type = ANY(@reported::text[]));

-- name: GetRunnerEnabled :one
SELECT enabled FROM runners WHERE id = @id FOR UPDATE;

-- name: SetRunnerEnabled :one
UPDATE runners SET enabled = @enabled, updated_at = now() WHERE id = @id RETURNING id;

-- name: ListTaskNumbers :many
SELECT id, number FROM tasks WHERE id = ANY(@ids::uuid[]);
