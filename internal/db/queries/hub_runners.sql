-- SPDX-License-Identifier: Elastic-2.0

-- The connection of a runner. The lookup by token is the one place besides
-- GetRunnerByTokenHash that reads the hash: the caller compares it again in
-- constant time.
-- name: GetRunnerAuth :one
SELECT id, name, enabled, token_hash
FROM runners
WHERE token_hash = @token_hash AND deleted_at IS NULL;

-- name: UpdateRunnerHello :exec
UPDATE runners
SET version = @version, agent_types = @agent_types::text[], problems = @problems::text[],
    last_seen_at = @seen_at::timestamptz, updated_at = @seen_at::timestamptz,
    refused_reason = NULL, refused_until = NULL
WHERE id = @id;

-- A runner refused a run: it gets no run until the given time.
-- name: SetRunnerRefused :exec
UPDATE runners
SET refused_reason = @reason, refused_until = @until::timestamptz
WHERE id = @id;

-- A heartbeat updates the time of the last sign of life and returns what the
-- connection must still match: the runner may have been disabled, got a new
-- token or been deleted since the connection began (no row then).
-- name: TouchRunner :one
UPDATE runners
SET last_seen_at = @seen_at::timestamptz
WHERE id = @id AND deleted_at IS NULL
RETURNING enabled, token_hash;
