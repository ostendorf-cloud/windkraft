-- SPDX-License-Identifier: Elastic-2.0

-- name: CreateHost :one
INSERT INTO hosts (id, name, address, port, login_user, public_key, private_key_ciphertext, key_version)
VALUES (@id, @name, @address, @port, @login_user, @public_key, @private_key_ciphertext, @key_version)
RETURNING id;

-- name: GetHost :one
SELECT h.id, h.name, h.address, h.port, h.login_user, h.public_key, h.host_key, h.pending_host_key, h.runner_id, h.created_at, h.updated_at,
    h.has_login, h.login_version, h.login_plugins,
    (CASE
        WHEN h.login_version IS NULL THEN 'none'
        WHEN h.login_version < GREATEST(l.git_name_version, l.git_email_version, l.gh_token_version, l.signing_key_version, l.plugins_version) THEN 'outdated'
        ELSE 'current'
    END)::text AS login_state
FROM hosts h
CROSS JOIN runner_login l
WHERE h.id = @id;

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

-- name: ListOutdatedHosts :many
-- The hosts that hold a login older than the last change of a field of the store.
SELECT h.id
FROM hosts h
CROSS JOIN runner_login l
WHERE h.login_version < GREATEST(l.git_name_version, l.git_email_version, l.gh_token_version, l.signing_key_version, l.plugins_version)
ORDER BY h.name, h.id;

-- name: StartHostLogin :exec
UPDATE hosts SET login_version = COALESCE(login_version, 0), updated_at = now() WHERE id = @id;

-- name: SetHostLoginVersion :exec
UPDATE hosts SET login_version = GREATEST(COALESCE(login_version, 0), @version::bigint), updated_at = now() WHERE id = @id;

-- name: SetHostLoginPlugins :exec
UPDATE hosts SET login_plugins = @login_plugins, updated_at = now() WHERE id = @id;

-- name: SetHostHasLogin :exec
UPDATE hosts SET has_login = @has_login::boolean, updated_at = now() WHERE id = @id;

-- name: ForgetHostLogin :exec
UPDATE hosts SET login_version = NULL, login_plugins = '[]', has_login = false, updated_at = now() WHERE id = @id;
