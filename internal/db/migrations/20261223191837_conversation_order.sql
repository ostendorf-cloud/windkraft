-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The wall clock can step back, so neither a time nor a uuidv7 id says which
-- message or turn of a conversation is newer, or what a turn has read.
-- write_order does, because every writer of input and the start of a turn lock
-- the row of the initiative before they take their number. The columns are
-- added with the constant 0 first, which keeps PostgreSQL from rewriting the
-- tables. 0 means written before the upgrade.
ALTER TABLE initiative_messages ADD COLUMN write_order bigint NOT NULL DEFAULT 0;
ALTER TABLE initiative_messages ALTER COLUMN write_order SET DEFAULT nextval('write_order');
ALTER TABLE initiative_turns ADD COLUMN write_order bigint NOT NULL DEFAULT 0;
ALTER TABLE initiative_turns ALTER COLUMN write_order SET DEFAULT nextval('write_order');
-- The place in the write order up to which a turn has read. 0 means not
-- started, or started before the upgrade.
ALTER TABLE initiative_turns ADD COLUMN input_order bigint NOT NULL DEFAULT 0;
-- When the answer or the change request of a round was written. A round holds
-- questions or a concept, so it never has both.
ALTER TABLE initiative_rounds ADD COLUMN input_order bigint NOT NULL DEFAULT 0;
DROP INDEX initiative_messages_initiative_id_idx;
CREATE INDEX initiative_messages_initiative_id_idx ON initiative_messages (initiative_id, write_order DESC, created_at DESC, id DESC);
DROP INDEX initiative_turns_initiative_id_idx;
CREATE INDEX initiative_turns_initiative_id_idx ON initiative_turns (initiative_id, write_order DESC, id DESC);

-- +goose Down
DROP INDEX initiative_messages_initiative_id_idx;
CREATE INDEX initiative_messages_initiative_id_idx ON initiative_messages (initiative_id, created_at);
DROP INDEX initiative_turns_initiative_id_idx;
CREATE INDEX initiative_turns_initiative_id_idx ON initiative_turns (initiative_id, id DESC);
ALTER TABLE initiative_rounds DROP COLUMN input_order;
ALTER TABLE initiative_turns DROP COLUMN input_order;
ALTER TABLE initiative_turns DROP COLUMN write_order;
ALTER TABLE initiative_messages DROP COLUMN write_order;
