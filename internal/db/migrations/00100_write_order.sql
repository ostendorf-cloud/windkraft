-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- write_order is the order in which runs and comments were written. The wall
-- clock of the database host can step back, so created_at and the uuidv7 ids do
-- not say which row came first. A run is compared with a comment, so both tables
-- share one sequence.
CREATE SEQUENCE write_order AS bigint;
-- The column is added with the constant 0 first, which keeps PostgreSQL from
-- rewriting the tables. 0 means written before the upgrade.
ALTER TABLE runs ADD COLUMN write_order bigint NOT NULL DEFAULT 0;
ALTER TABLE runs ALTER COLUMN write_order SET DEFAULT nextval('write_order');
ALTER TABLE comments ADD COLUMN write_order bigint NOT NULL DEFAULT 0;
ALTER TABLE comments ALTER COLUMN write_order SET DEFAULT nextval('write_order');

-- +goose Down
ALTER TABLE comments DROP COLUMN write_order;
ALTER TABLE runs DROP COLUMN write_order;
DROP SEQUENCE write_order;
