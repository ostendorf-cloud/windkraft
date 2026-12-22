-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The GitHub login of the installation, stored once for the hosts windkraft sets up. One row.
-- version grows with every change. Each field keeps the version of its last change, 0 while it was
-- never set. A field without a value and a version over 0 was cleared.
CREATE TABLE runner_login (
    singleton              boolean     PRIMARY KEY DEFAULT true CHECK (singleton),
    version                bigint      NOT NULL DEFAULT 0 CHECK (version >= 0),
    git_name               text        CHECK (git_name IS NULL OR char_length(git_name) BETWEEN 1 AND 200),
    git_email              text        CHECK (git_email IS NULL OR char_length(git_email) BETWEEN 1 AND 200),
    -- Sealed with the master key of the hosts. The associated data is the table and the field.
    gh_token_ciphertext    bytea       CHECK (gh_token_ciphertext IS NULL OR octet_length(gh_token_ciphertext) <= 2000),
    signing_key_ciphertext bytea       CHECK (signing_key_ciphertext IS NULL OR octet_length(signing_key_ciphertext) <= 20000),
    signing_public_key     text        CHECK (signing_public_key IS NULL OR char_length(signing_public_key) <= 4000),
    key_version            integer     NOT NULL DEFAULT 1 CHECK (key_version >= 1),
    -- Claude Code plugins the hosts get. They are no secret.
    plugins                jsonb       NOT NULL DEFAULT '[]',
    git_name_version       bigint      NOT NULL DEFAULT 0,
    git_email_version      bigint      NOT NULL DEFAULT 0,
    gh_token_version       bigint      NOT NULL DEFAULT 0,
    signing_key_version    bigint      NOT NULL DEFAULT 0,
    plugins_version        bigint      NOT NULL DEFAULT 0,
    created_at             timestamptz NOT NULL DEFAULT now(),
    updated_at             timestamptz NOT NULL DEFAULT now()
);
INSERT INTO runner_login DEFAULT VALUES;

-- login_version: the version of the login the host was last brought to, NULL while windkraft has
-- written no login there. login_plugins: the plugins windkraft installed there from the list.
-- has_login: what the last check or setup saw, NULL while nobody looked.
ALTER TABLE hosts
    ADD COLUMN login_version bigint,
    ADD COLUMN login_plugins jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN has_login     boolean;

-- A setup whose step logins succeeded wrote the logins of the host, unless a remove took them since.
UPDATE hosts h SET login_version = 0
WHERE EXISTS (
    SELECT 1 FROM host_operations s
    WHERE s.host_id = h.id AND s.kind = 'setup' AND s.steps @> '[{"key": "logins", "state": "succeeded"}]'
      AND NOT EXISTS (
          SELECT 1 FROM host_operations r
          WHERE r.host_id = h.id AND r.kind = 'remove' AND r.state = 'succeeded' AND r.started_at > s.started_at));

ALTER TABLE host_operations DROP CONSTRAINT host_operations_kind_check;
ALTER TABLE host_operations ADD CONSTRAINT host_operations_kind_check CHECK (kind IN ('check', 'setup', 'update', 'remove', 'logins'));

-- +goose Down
DELETE FROM host_operations WHERE kind = 'logins';
ALTER TABLE host_operations DROP CONSTRAINT host_operations_kind_check;
ALTER TABLE host_operations ADD CONSTRAINT host_operations_kind_check CHECK (kind IN ('check', 'setup', 'update', 'remove'));
ALTER TABLE hosts DROP COLUMN login_version, DROP COLUMN login_plugins, DROP COLUMN has_login;
DROP TABLE runner_login;
