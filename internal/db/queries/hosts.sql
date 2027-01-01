-- SPDX-License-Identifier: Elastic-2.0

-- name: GetHost :one
SELECT h.id, h.name, h.runner_id, h.created_at, h.updated_at, h.service_version, h.last_seen_at,
    h.has_login, h.login_version, h.login_plugins,
    (CASE
        WHEN h.login_version IS NULL THEN 'none'
        WHEN h.login_version < GREATEST(l.git_name_version, l.git_email_version, l.gh_token_version, l.signing_key_version, l.plugins_version) THEN 'outdated'
        ELSE 'current'
    END)::text AS login_state,
    EXISTS (SELECT 1 FROM host_operations o WHERE o.host_id = h.id AND o.kind = 'setup' AND o.state = 'succeeded') AS setup_succeeded,
    r.platform AS runner_platform
FROM hosts h
CROSS JOIN runner_login l
LEFT JOIN runners r ON r.id = h.runner_id AND r.deleted_at IS NULL
WHERE h.id = @id;

-- name: ListHosts :many
SELECT id, name
FROM hosts
WHERE (name, id) > (@after_name::text, @after_id::uuid)
ORDER BY name, id
LIMIT @page_size::int;

-- name: DeleteHost :execrows
DELETE FROM hosts WHERE id = @id;

-- name: CreateHostOperation :one
INSERT INTO host_operations (host_id, kind, steps, started_by)
VALUES (@host_id, @kind, @steps, @started_by)
RETURNING id, host_id, kind, state, steps, started_by, started_at, ended_at, created_at, updated_at, write_order;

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

-- name: CreateHost :exec
INSERT INTO hosts (id, name) VALUES (@id, @name);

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

-- name: GetHostByServiceToken :one
SELECT id, service_token_hash FROM hosts WHERE service_token_hash = @service_token_hash;

-- name: GetHostService :one
SELECT service_token_hash FROM hosts WHERE id = @id;

-- name: TouchHostService :exec
UPDATE hosts SET service_version = @service_version, last_seen_at = @seen_at::timestamptz, updated_at = now() WHERE id = @id;

-- name: SeenHostService :exec
UPDATE hosts SET last_seen_at = @seen_at::timestamptz WHERE id = @id;
