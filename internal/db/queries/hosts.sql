-- SPDX-License-Identifier: Elastic-2.0

-- name: CreateHost :one
INSERT INTO hosts (id, name, address, port, login_user, public_key, private_key_ciphertext, key_version)
VALUES (@id, @name, @address, @port, @login_user, @public_key, @private_key_ciphertext, @key_version)
RETURNING id;

-- name: GetHost :one
SELECT h.id, h.name, h.address, h.port, h.login_user, h.public_key, h.host_key, h.pending_host_key, h.runner_id, h.created_at, h.updated_at,
    h.connection, h.service_version, h.last_seen_at,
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
SELECT name, connection, address, port, login_user, public_key, private_key_ciphertext, key_version, host_key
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
SELECT id, host_id, kind, state, steps, started_by, started_at, ended_at, created_at, updated_at, write_order
FROM host_operations
WHERE id = @id AND host_id = @host_id;

-- name: LastHostOperation :one
-- The clock can step back, so the write order decides. Rows from before it are all
-- 0, and the times decide between them.
SELECT id, host_id, kind, state, steps, started_by, started_at, ended_at, created_at, updated_at, write_order
FROM host_operations
WHERE host_id = @host_id
ORDER BY write_order DESC, started_at DESC, id DESC
LIMIT 1;

-- name: UpdateHostOperation :exec
UPDATE host_operations
SET state = @state, steps = @steps, ended_at = @ended_at, updated_at = now()
WHERE id = @id;

-- name: ListRunningHostOperations :many
SELECT id, host_id, kind, state, steps, started_by, started_at, ended_at, created_at, updated_at, write_order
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

-- name: CreateCommandHost :exec
-- The port and the key version have a default for a host reached over SSH, so they are cleared here.
INSERT INTO hosts (id, name, connection, port, key_version) VALUES (@id, @name, 'command', NULL, NULL);

-- name: RenameHost :exec
UPDATE hosts SET name = @name, updated_at = now() WHERE id = @id;

-- name: DeleteHostEnrollments :exec
DELETE FROM host_enrollments WHERE host_id = @host_id;

-- name: CreateHostEnrollment :exec
INSERT INTO host_enrollments (host_id, token_hash, expires_at, created_by)
VALUES (@host_id, @token_hash, @expires_at, @created_by);

-- name: ClaimHostEnrollment :one
-- One statement, so two requests with one token cannot both get the host.
UPDATE host_enrollments SET used_at = @now::timestamptz, updated_at = now()
WHERE token_hash = @token_hash AND used_at IS NULL AND expires_at > @now::timestamptz
RETURNING host_id;

-- name: SetHostServiceToken :exec
UPDATE hosts SET service_token_hash = @service_token_hash, service_version = NULL, last_seen_at = NULL, updated_at = now() WHERE id = @id;

-- name: WithdrawHostServiceToken :exec
UPDATE hosts SET service_token_hash = NULL, service_version = NULL, last_seen_at = NULL, updated_at = now() WHERE id = @id;

-- name: GetHostByServiceToken :one
SELECT id, service_token_hash FROM hosts WHERE service_token_hash = @service_token_hash;

-- name: GetHostService :one
SELECT connection, service_token_hash, last_seen_at FROM hosts WHERE id = @id;

-- name: TouchHostService :exec
UPDATE hosts SET service_version = @service_version, last_seen_at = @seen_at::timestamptz, updated_at = now() WHERE id = @id;

-- name: SeenHostService :exec
UPDATE hosts SET last_seen_at = @seen_at::timestamptz WHERE id = @id;

-- name: MoveHostToCommand :execrows
UPDATE hosts
SET connection = 'command', address = NULL, port = NULL, login_user = NULL, public_key = NULL, private_key_ciphertext = NULL,
    key_version = NULL, host_key = NULL, pending_host_key = NULL, updated_at = now()
WHERE id = @id AND connection = 'ssh';

-- name: ClearConnectMessages :exec
-- The message of the step connect holds the address, the login user and the fingerprint of an SSH host.
UPDATE host_operations o
SET steps = (
    SELECT COALESCE(jsonb_agg(CASE WHEN t.step ->> 'key' = 'connect' THEN t.step || '{"message": ""}'::jsonb ELSE t.step END ORDER BY t.n), '[]'::jsonb)
    FROM jsonb_array_elements(o.steps) WITH ORDINALITY AS t (step, n)
)
WHERE o.host_id = @host_id;
