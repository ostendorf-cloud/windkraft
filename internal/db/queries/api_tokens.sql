-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertAPIToken :one
INSERT INTO api_tokens (id, user_id, name, access, token_hash, expires_at, created_at, updated_at)
VALUES (@id, @user_id, @name, @access, @token_hash, @expires_at, @created_at, @created_at)
RETURNING id, user_id, name, access, expires_at, last_used_at, created_at;

-- name: ListAPITokens :many
SELECT id, user_id, name, access, expires_at, last_used_at, created_at
FROM api_tokens
WHERE user_id = @user_id
ORDER BY created_at DESC, id DESC;

-- name: CountAPITokens :one
SELECT count(*) FROM api_tokens WHERE user_id = @user_id;

-- The one query that reads the owner of a token: the lookup by the hash of the
-- token a request presents.
-- name: GetAPITokenByHash :one
SELECT t.id, t.name, t.access, t.token_hash, t.expires_at, t.last_used_at, t.created_at,
       u.id AS user_id, u.github_id, u.github_login, u.name AS user_name, u.avatar_url
FROM api_tokens t
JOIN users u ON u.id = t.user_id
WHERE t.token_hash = @token_hash;

-- name: TouchAPIToken :exec
UPDATE api_tokens SET last_used_at = @now, updated_at = @now
WHERE id = @id AND (last_used_at IS NULL OR last_used_at < @now);

-- name: DeleteAPIToken :execrows
DELETE FROM api_tokens WHERE id = @id AND user_id = @user_id;
