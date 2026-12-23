-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The wall clock can step back, so created_at does not say which delivery was
-- made last. write_order does. The column is added with the constant 0 first,
-- which keeps PostgreSQL from rewriting the table. 0 means written before the
-- upgrade.
ALTER TABLE notification_deliveries ADD COLUMN write_order bigint NOT NULL DEFAULT 0;
ALTER TABLE notification_deliveries ALTER COLUMN write_order SET DEFAULT nextval('write_order');
DROP INDEX notification_deliveries_user_idx;
CREATE INDEX notification_deliveries_user_idx ON notification_deliveries (user_id, channel, write_order DESC);

-- +goose Down
DROP INDEX notification_deliveries_user_idx;
CREATE INDEX notification_deliveries_user_idx ON notification_deliveries (user_id, channel, created_at DESC);
ALTER TABLE notification_deliveries DROP COLUMN write_order;
