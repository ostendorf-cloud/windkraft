-- SPDX-License-Identifier: Elastic-2.0

-- name: DeleteExpiredWebSessions :exec
DELETE FROM web_sessions WHERE expires_at <= @now OR last_seen_at <= @idle_cutoff;

-- name: DeleteExpiredLoginAttempts :exec
DELETE FROM login_attempts WHERE expires_at <= @now;

-- name: WebSessionByHash :one
SELECT s.id, s.token_hash, s.last_seen_at, s.expires_at,
       u.id AS user_id, u.github_id, u.github_login, u.name, u.avatar_url
FROM web_sessions s
JOIN users u ON u.id = s.user_id
WHERE s.token_hash = @token_hash;

-- name: DeleteWebSession :exec
DELETE FROM web_sessions WHERE id = @id;

-- name: TouchWebSession :exec
UPDATE web_sessions SET last_seen_at = @now, updated_at = @now
WHERE id = @id AND last_seen_at < @now;

-- name: InsertLoginAttempt :exec
INSERT INTO login_attempts (id, state_hash, code_verifier, return_to, expires_at, created_at, updated_at)
VALUES (@id, @state_hash, @code_verifier, @return_to, @expires_at, @created_at, @created_at);

-- name: ConsumeLoginAttempt :one
DELETE FROM login_attempts WHERE state_hash = @state_hash
RETURNING code_verifier, return_to, expires_at;

-- name: GitHubLoginOwner :one
SELECT github_id FROM users WHERE lower(github_login) = lower(@login::text);

-- name: ClearStaleLogin :exec
UPDATE users SET github_login = '!' || github_id::text, updated_at = @now
WHERE github_id = @github_id;

-- name: UpsertSignInUser :one
INSERT INTO users (id, github_id, github_login, name, avatar_url, created_at, updated_at)
VALUES (@id, @github_id, @github_login, @name, @avatar_url, @created_at, @created_at)
ON CONFLICT (github_id) DO UPDATE
SET github_login = EXCLUDED.github_login, name = EXCLUDED.name,
    avatar_url = EXCLUDED.avatar_url, updated_at = EXCLUDED.updated_at
RETURNING id, github_login, name, avatar_url;

-- name: DeleteWebSessionByHash :exec
DELETE FROM web_sessions WHERE token_hash = @token_hash;

-- name: InsertWebSession :exec
INSERT INTO web_sessions (id, token_hash, user_id, last_seen_at, expires_at, created_at, updated_at)
VALUES (@id, @token_hash, @user_id, @now, @expires_at, @now, @now);

-- name: LockUserForAPIToken :exec
SELECT 1 FROM users WHERE id = @id FOR UPDATE;
