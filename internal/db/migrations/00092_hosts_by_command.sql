-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A host is reached over SSH, or a service on the machine connects out and was installed with a
-- command. A host of the second kind has no SSH data. An SSH host that moves has the service for
-- a short time beside its SSH data.
ALTER TABLE hosts
    ADD COLUMN connection         text        NOT NULL DEFAULT 'ssh' CHECK (connection IN ('ssh', 'command')),
    ADD COLUMN service_token_hash bytea       UNIQUE CHECK (service_token_hash IS NULL OR octet_length(service_token_hash) = 32),
    ADD COLUMN service_version    text        CHECK (service_version IS NULL OR char_length(service_version) <= 60),
    -- Empty until the service connected for the first time with its token.
    ADD COLUMN last_seen_at       timestamptz,
    ALTER COLUMN address DROP NOT NULL,
    ALTER COLUMN port DROP NOT NULL,
    ALTER COLUMN login_user DROP NOT NULL,
    ALTER COLUMN public_key DROP NOT NULL,
    ALTER COLUMN private_key_ciphertext DROP NOT NULL,
    ALTER COLUMN key_version DROP NOT NULL,
    ADD CONSTRAINT hosts_connection_data CHECK (CASE connection
        WHEN 'ssh' THEN num_nulls(address, port, login_user, public_key, private_key_ciphertext, key_version) = 0
        ELSE num_nonnulls(address, port, login_user, public_key, private_key_ciphertext, key_version, host_key, pending_host_key) = 0
    END);

-- The token of the command of a host. It is used once and only its hash is stored.
CREATE TABLE host_enrollments (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    host_id    uuid        NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    token_hash bytea       NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    expires_at timestamptz NOT NULL,
    used_at    timestamptz,
    created_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX host_enrollments_host_idx ON host_enrollments (host_id);
CREATE INDEX host_enrollments_created_by_idx ON host_enrollments (created_by);

ALTER TABLE host_operations
    DROP CONSTRAINT host_operations_kind_check;
ALTER TABLE host_operations
    ADD CONSTRAINT host_operations_kind_check CHECK (kind IN ('check', 'setup', 'update', 'remove', 'logins', 'move'));
