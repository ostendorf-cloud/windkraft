-- SPDX-License-Identifier: Elastic-2.0

-- The connection of a runner. The lookup by token is the one place besides
-- GetRunnerByTokenHash that reads the hash: the caller compares it again in
-- constant time.
-- name: GetRunnerAuth :one
SELECT id, name, enabled, token_hash,
    EXISTS (SELECT 1 FROM hosts h JOIN host_operations o ON o.host_id = h.id
            WHERE h.runner_id = runners.id AND o.kind = 'setup' AND o.state = 'running') AS setting_up
FROM runners
WHERE token_hash = @token_hash AND deleted_at IS NULL;

-- A new connection ends every hold-off of the runner.
-- name: UpdateRunnerHello :exec
WITH projects_cleared AS (
    DELETE FROM runner_project_refusals WHERE runner_id = @id
)
UPDATE runners
SET version = @version, agent_types = @agent_types::text[], problems = @problems::text[],
    last_seen_at = @seen_at::timestamptz, updated_at = @seen_at::timestamptz,
    refused_reason = NULL, refused_until = NULL, outdated_since = NULL,
    boundary_state = sqlc.narg('boundary_state'), boundary_reason = sqlc.narg('boundary_reason'),
    platform = sqlc.narg('platform'),
    -- Only a runner that checks its host itself can end the state "not ready".
    not_ready_cause = CASE WHEN @ready_check::boolean THEN not_ready_cause END,
    not_ready_reason = CASE WHEN @ready_check::boolean THEN not_ready_reason END,
    not_ready_since = CASE WHEN @ready_check::boolean THEN not_ready_since END,
    not_ready_audience = CASE WHEN @ready_check::boolean THEN not_ready_audience END,
    not_ready_repository_url = CASE WHEN @ready_check::boolean THEN not_ready_repository_url END,
    not_ready_push = CASE WHEN @ready_check::boolean THEN not_ready_push END
WHERE id = @id;

-- The server refused the hello of an older runner. It returns whether that changed the state: the
-- runner was not marked, or it names another version. The row lock orders two refusals.
-- name: MarkRunnerOutdated :one
WITH old AS (
    SELECT o.id AS runner_id, o.outdated_since, o.version FROM runners o WHERE o.id = @id FOR NO KEY UPDATE
)
UPDATE runners r
SET outdated_since = COALESCE(old.outdated_since, @seen_at::timestamptz), version = @version::text,
    updated_at = @seen_at::timestamptz
FROM old
WHERE r.id = old.runner_id
RETURNING (old.outdated_since IS NULL OR old.version IS DISTINCT FROM @version::text)::boolean AS changed;

-- A runner refused a run: it gets no run until the given time.
-- name: SetRunnerRefused :exec
UPDATE runners
SET refused_reason = @reason, refused_until = @until::timestamptz
WHERE id = @id;

-- The check of the repository failed on a runner: it gets no run of the project
-- until the given time.
-- name: SetRunnerProjectRefused :exec
INSERT INTO runner_project_refusals (runner_id, project_id, reason, refused_until, created_at, updated_at)
VALUES (@runner_id, @project_id, @reason, @until::timestamptz, @now::timestamptz, @now::timestamptz)
ON CONFLICT (runner_id, project_id) DO UPDATE
SET reason = excluded.reason, refused_until = excluded.refused_until, updated_at = excluded.updated_at;

-- The row lock makes one of two refusals at the same time the one that enters
-- the state "not ready".
-- name: LockRunnerNotReady :one
SELECT name, not_ready_since FROM runners WHERE id = @id FOR NO KEY UPDATE;

-- name: SetRunnerNotReady :exec
UPDATE runners
SET not_ready_cause = @cause::text, not_ready_reason = @reason::text, not_ready_since = @since::timestamptz,
    not_ready_repository_url = sqlc.narg('repository_url'), not_ready_push = @push::boolean,
    not_ready_audience = @audience::text
WHERE id = @id;

-- No row when the runner was ready already.
-- name: ClearRunnerNotReady :one
UPDATE runners
SET not_ready_cause = NULL, not_ready_reason = NULL, not_ready_since = NULL,
    not_ready_repository_url = NULL, not_ready_push = NULL, not_ready_audience = NULL
WHERE id = @id AND not_ready_since IS NOT NULL
RETURNING name;

-- What the runner is told to check after it connected. No row while it is ready.
-- name: GetRunnerNotReadyCheck :one
SELECT not_ready_repository_url, not_ready_push FROM runners WHERE id = @id AND not_ready_since IS NOT NULL;

-- A heartbeat updates the time of the last sign of life and returns what the
-- connection must still match: the runner may have been disabled, got a new
-- token or been deleted since the connection began (no row then).
-- name: TouchRunner :one
UPDATE runners
SET last_seen_at = @seen_at::timestamptz
WHERE id = @id AND deleted_at IS NULL
RETURNING enabled, token_hash;

-- The runners that take work and were connected once and were last seen or resumed
-- before the given time, without the reported ones. The caller leaves out the
-- connected ones.
-- name: ListDisconnectedCandidates :many
SELECT id, name
FROM runners
WHERE takes_work AND deleted_at IS NULL AND disconnected_since IS NULL AND last_seen_at IS NOT NULL
  AND greatest(last_seen_at, resumed_at) <= @before::timestamptz
ORDER BY name;

-- Stores that a runner is reported as not connected, since its last sight. No
-- row when it changed since it was listed.
-- name: SetRunnerDisconnected :one
UPDATE runners
SET disconnected_since = last_seen_at, disconnected_reported_at = @reported_at::timestamptz,
    disconnected_audience = @audience::text
WHERE id = @id AND takes_work AND deleted_at IS NULL AND disconnected_since IS NULL AND last_seen_at IS NOT NULL
  AND greatest(last_seen_at, resumed_at) <= @before::timestamptz
RETURNING name, disconnected_since;

-- Ends the state of the runners that were seen again, are paused, are outside
-- their hours or are deleted. back says that the runner was seen again and still takes work.
-- name: ClearRunnersDisconnected :many
UPDATE runners
SET disconnected_since = NULL, disconnected_reported_at = NULL, disconnected_audience = NULL
WHERE disconnected_since IS NOT NULL
  AND (last_seen_at > disconnected_since OR NOT takes_work OR deleted_at IS NOT NULL)
RETURNING id, name, (takes_work AND deleted_at IS NULL)::boolean AS back;
