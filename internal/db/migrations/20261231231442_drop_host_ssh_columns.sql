-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
ALTER TABLE hosts
    DROP CONSTRAINT hosts_connection_data,
    DROP CONSTRAINT hosts_connection_check,
    DROP COLUMN connection,
    DROP COLUMN address,
    DROP COLUMN port,
    DROP COLUMN login_user,
    DROP COLUMN public_key,
    DROP COLUMN private_key_ciphertext,
    DROP COLUMN key_version,
    DROP COLUMN host_key,
    DROP COLUMN pending_host_key;

-- +goose Down
ALTER TABLE hosts
    ADD COLUMN connection text NOT NULL DEFAULT 'command' CONSTRAINT hosts_connection_check CHECK (connection = 'command'),
    ADD COLUMN address text CHECK (char_length(address) BETWEEN 1 AND 253),
    ADD COLUMN port integer CHECK (port BETWEEN 1 AND 65535),
    ADD COLUMN login_user text CHECK (login_user ~ '^[a-z_][a-z0-9_-]{0,31}$'),
    ADD COLUMN public_key text CHECK (char_length(public_key) <= 2000),
    ADD COLUMN private_key_ciphertext bytea CHECK (octet_length(private_key_ciphertext) BETWEEN 1 AND 8000),
    ADD COLUMN key_version integer CHECK (key_version >= 1),
    ADD COLUMN host_key text CHECK (host_key IS NULL OR char_length(host_key) <= 2000),
    ADD COLUMN pending_host_key text CHECK (pending_host_key IS NULL OR char_length(pending_host_key) <= 2000),
    ADD CONSTRAINT hosts_connection_data CHECK (CASE connection
        WHEN 'ssh' THEN num_nulls(address, port, login_user, public_key, private_key_ciphertext, key_version) = 0
        ELSE num_nonnulls(address, port, login_user, public_key, private_key_ciphertext, key_version, host_key, pending_host_key) = 0
    END);
