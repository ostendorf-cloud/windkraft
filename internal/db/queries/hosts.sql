-- SPDX-License-Identifier: Elastic-2.0

-- name: CreateHost :one
INSERT INTO hosts (id, name, address, port, login_user, public_key, private_key_ciphertext, key_version)
VALUES (@id, @name, @address, @port, @login_user, @public_key, @private_key_ciphertext, @key_version)
RETURNING id;

-- name: GetHost :one
SELECT id, name, address, port, login_user, public_key, host_key, pending_host_key, runner_id, created_at, updated_at
FROM hosts
WHERE id = @id;

-- name: ListHosts :many
SELECT id, name, address, port, login_user, public_key, host_key, pending_host_key, runner_id, created_at, updated_at
FROM hosts
WHERE (name, id) > (@after_name::text, @after_id::uuid)
ORDER BY name, id
LIMIT @page_size::int;

-- name: GetHostSecret :one
SELECT name, address, port, login_user, private_key_ciphertext, key_version, host_key
FROM hosts
WHERE id = @id;

-- name: UpdateHost :one
UPDATE hosts
SET name = @name, address = @address, port = @port, login_user = @login_user,
    host_key = CASE WHEN address = @address AND port = @port THEN host_key ELSE NULL END,
    pending_host_key = CASE WHEN address = @address AND port = @port THEN pending_host_key ELSE NULL END,
    updated_at = now()
WHERE id = @id
RETURNING id;

-- name: ReplaceHostKey :exec
UPDATE hosts
SET public_key = @public_key, private_key_ciphertext = @private_key_ciphertext, key_version = @key_version, updated_at = now()
WHERE id = @id;

-- name: SetPendingHostKey :exec
UPDATE hosts SET pending_host_key = @pending_host_key, updated_at = now() WHERE id = @id;

-- name: PinHostKey :one
UPDATE hosts
SET host_key = pending_host_key, pending_host_key = NULL, updated_at = now()
WHERE id = @id AND pending_host_key = @pending_host_key::text
RETURNING id;

-- name: ForgetHostKey :one
UPDATE hosts SET host_key = NULL, pending_host_key = NULL, updated_at = now()
WHERE id = @id
RETURNING id;

-- name: DeleteHost :execrows
DELETE FROM hosts WHERE id = @id;

-- name: CreateHostOperation :one
INSERT INTO host_operations (host_id, kind, steps, started_by)
VALUES (@host_id, @kind, @steps, @started_by)
RETURNING id;

-- name: GetHostOperation :one
SELECT id, host_id, kind, state, steps, started_by, started_at, ended_at, created_at, updated_at
FROM host_operations
WHERE id = @id AND host_id = @host_id;

-- name: LastHostOperation :one
SELECT id, host_id, kind, state, steps, started_by, started_at, ended_at, created_at, updated_at
FROM host_operations
WHERE host_id = @host_id
ORDER BY started_at DESC, id DESC
LIMIT 1;

-- name: UpdateHostOperation :exec
UPDATE host_operations
SET state = @state, steps = @steps, ended_at = @ended_at, updated_at = now()
WHERE id = @id;

-- name: ListRunningHostOperations :many
SELECT id, host_id, kind, state, steps, started_by, started_at, ended_at, created_at, updated_at
FROM host_operations
WHERE state = 'running'
ORDER BY started_at, id
LIMIT 1000;

-- name: SetHostRunner :exec
UPDATE hosts SET runner_id = @runner_id, updated_at = now() WHERE id = @id;

-- name: GetHostRunnerID :one
SELECT runner_id FROM hosts WHERE id = @id FOR UPDATE;

-- name: HasSucceededHostSetup :one
-- Whether windkraft set this host up: a setup operation that succeeded. A runner_id alone does not say it.
SELECT EXISTS (SELECT 1 FROM host_operations WHERE host_id = @host_id AND kind = 'setup' AND state = 'succeeded');

-- name: GetHostRunnerIDNoLock :one
SELECT runner_id FROM hosts WHERE id = @id;
