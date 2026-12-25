-- SPDX-License-Identifier: Elastic-2.0

-- A host is reached only through its service. The SSH columns of hosts stay empty for one release,
-- because the server of the version before still reads them.
-- Down cannot bring the deleted operations of the kind move back.

-- +goose Up
-- +goose StatementBegin
DO $$
DECLARE names text;
BEGIN
    SELECT string_agg(name, ', ' ORDER BY name) INTO names FROM hosts WHERE connection = 'ssh';
    IF names IS NOT NULL THEN
        RAISE EXCEPTION 'these hosts still use SSH, which this version no longer supports: %. They were not changed. Run 0.10.x again, choose Move to the command for each of them on the page Hosts or remove the host there, then upgrade again', names;
    END IF;
END $$;
-- +goose StatementEnd
DELETE FROM host_operations WHERE kind = 'move';
ALTER TABLE host_operations
    DROP CONSTRAINT host_operations_kind_check,
    ADD CONSTRAINT host_operations_kind_check CHECK (kind IN ('check', 'setup', 'update', 'remove', 'logins'));
ALTER TABLE hosts
    ALTER COLUMN connection SET DEFAULT 'command',
    ALTER COLUMN port DROP DEFAULT,
    ALTER COLUMN key_version DROP DEFAULT,
    DROP CONSTRAINT hosts_connection_check,
    ADD CONSTRAINT hosts_connection_check CHECK (connection = 'command');

-- +goose Down
ALTER TABLE hosts
    DROP CONSTRAINT hosts_connection_check,
    ADD CONSTRAINT hosts_connection_check CHECK (connection IN ('ssh', 'command')),
    ALTER COLUMN key_version SET DEFAULT 1,
    ALTER COLUMN port SET DEFAULT 22,
    ALTER COLUMN connection SET DEFAULT 'ssh';
ALTER TABLE host_operations
    DROP CONSTRAINT host_operations_kind_check,
    ADD CONSTRAINT host_operations_kind_check CHECK (kind IN ('check', 'setup', 'update', 'remove', 'logins', 'move'));
