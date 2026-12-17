-- SPDX-License-Identifier: Elastic-2.0

-- The connection of a runner. The lookup by token is the one place besides
-- GetRunnerByTokenHash that reads the hash: the caller compares it again in
-- constant time.
-- name: GetRunnerAuth :one
SELECT id, enabled, token_hash
FROM runners
WHERE token_hash = @token_hash;

-- name: UpdateRunnerHello :exec
UPDATE runners
SET version = @version, agent_types = @agent_types::text[], problems = @problems::text[],
    last_seen_at = @seen_at::timestamptz, updated_at = @seen_at::timestamptz
WHERE id = @id;

-- name: TouchRunner :exec
UPDATE runners
SET last_seen_at = @seen_at::timestamptz
WHERE id = @id AND (last_seen_at IS NULL OR last_seen_at < @seen_at::timestamptz);
