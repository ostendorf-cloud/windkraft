-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The wall clock can step back, so started_at and the uuidv7 ids do not say
-- which operation of a host was written last. write_order does. The column is
-- added with the constant 0 first, which keeps PostgreSQL from rewriting the
-- table. 0 means written before the upgrade.
ALTER TABLE host_operations ADD COLUMN write_order bigint NOT NULL DEFAULT 0;
ALTER TABLE host_operations ALTER COLUMN write_order SET DEFAULT nextval('write_order');
DROP INDEX host_operations_host_idx;
CREATE INDEX host_operations_host_idx ON host_operations (host_id, write_order DESC, started_at DESC, id DESC);

-- +goose Down
DROP INDEX host_operations_host_idx;
CREATE INDEX host_operations_host_idx ON host_operations (host_id, started_at DESC, id);
ALTER TABLE host_operations DROP COLUMN write_order;
