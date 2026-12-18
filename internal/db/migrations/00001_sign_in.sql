-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The users who signed in with GitHub, their web sessions and the sign-ins in progress.

CREATE TABLE users (
    id uuid PRIMARY KEY,
    github_id bigint NOT NULL UNIQUE,
    github_login text NOT NULL,
    name text,
    avatar_url text NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

-- A login belongs to one GitHub account: once a user holds it, no other account
-- may sign in under it.
CREATE UNIQUE INDEX users_github_login_lower_idx ON users (lower(github_login));

-- The token of a session is random. Only its SHA-256 hash is stored.
CREATE TABLE web_sessions (
    id uuid PRIMARY KEY,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    user_id uuid NOT NULL REFERENCES users (id),
    last_seen_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX web_sessions_user_id_idx ON web_sessions (user_id);
CREATE INDEX web_sessions_expires_at_idx ON web_sessions (expires_at);

-- One row per sign-in that was started and not finished. The row is deleted
-- when the callback uses it, so a state works once.
CREATE TABLE login_attempts (
    id uuid PRIMARY KEY,
    state_hash bytea NOT NULL UNIQUE CHECK (octet_length(state_hash) = 32),
    code_verifier text NOT NULL,
    return_to text NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX login_attempts_expires_at_idx ON login_attempts (expires_at);
