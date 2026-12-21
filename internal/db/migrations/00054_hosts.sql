-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A Linux host windkraft reaches over SSH to set up a runner on it.
CREATE TABLE hosts (
    id                     uuid        PRIMARY KEY DEFAULT uuidv7(),
    name                   text        NOT NULL UNIQUE CHECK (char_length(name) BETWEEN 1 AND 60),
    address                text        NOT NULL CHECK (char_length(address) BETWEEN 1 AND 253),
    port                   integer     NOT NULL DEFAULT 22 CHECK (port BETWEEN 1 AND 65535),
    login_user             text        NOT NULL CHECK (login_user ~ '^[a-z_][a-z0-9_-]{0,31}$'),
    -- The public key in authorized_keys form.
    public_key             text        NOT NULL CHECK (char_length(public_key) <= 2000),
    -- The private key, sealed with the master key. Only the SSH code reads it.
    private_key_ciphertext bytea       NOT NULL CHECK (octet_length(private_key_ciphertext) BETWEEN 1 AND 8000),
    key_version            integer     NOT NULL DEFAULT 1 CHECK (key_version >= 1),
    -- The pinned host key in authorized_keys form. Empty until a person confirms it.
    host_key               text        CHECK (host_key IS NULL OR char_length(host_key) <= 2000),
    -- The key the host showed last while none was pinned. A person confirms its fingerprint.
    pending_host_key       text        CHECK (pending_host_key IS NULL OR char_length(pending_host_key) <= 2000),
    runner_id              uuid        REFERENCES runners (id) ON DELETE SET NULL,
    created_at             timestamptz NOT NULL DEFAULT now(),
    updated_at             timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX hosts_name_id_idx ON hosts (name, id);
CREATE INDEX hosts_runner_id_idx ON hosts (runner_id);

-- A check, setup, update or remove on a host, with the result of each step.
CREATE TABLE host_operations (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    host_id    uuid        NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    kind       text        NOT NULL CHECK (kind IN ('check', 'setup', 'update', 'remove')),
    state      text        NOT NULL DEFAULT 'running' CHECK (state IN ('running', 'succeeded', 'failed')),
    steps      jsonb       NOT NULL DEFAULT '[]',
    started_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    started_at timestamptz NOT NULL DEFAULT now(),
    ended_at   timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX host_operations_host_idx ON host_operations (host_id, started_at DESC, id);
CREATE INDEX host_operations_started_by_idx ON host_operations (started_by);
-- One running operation per host.
CREATE UNIQUE INDEX host_operations_one_running_idx ON host_operations (host_id) WHERE state = 'running';
