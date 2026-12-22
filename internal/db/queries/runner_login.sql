-- SPDX-License-Identifier: Elastic-2.0

-- name: GetRunnerLogin :one
SELECT * FROM runner_login WHERE singleton;

-- name: LockRunnerLogin :one
SELECT * FROM runner_login WHERE singleton FOR UPDATE;

-- name: UpdateRunnerLogin :exec
UPDATE runner_login
SET version = @version, git_name = @git_name, git_email = @git_email, gh_token_ciphertext = @gh_token_ciphertext,
    signing_key_ciphertext = @signing_key_ciphertext, signing_public_key = @signing_public_key, key_version = @key_version,
    plugins = @plugins, git_name_version = @git_name_version, git_email_version = @git_email_version,
    gh_token_version = @gh_token_version, signing_key_version = @signing_key_version, plugins_version = @plugins_version,
    updated_at = now()
WHERE singleton;
