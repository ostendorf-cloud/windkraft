-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The personal API tokens of the users. A token has the rights of its owner.

-- The token is random. Only its SHA-256 hash is stored, so a read of the table
-- gives nobody a token. A revoked token is a deleted row.
CREATE TABLE api_tokens (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    expires_at timestamptz,
    last_used_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX api_tokens_user_id_idx ON api_tokens (user_id);
