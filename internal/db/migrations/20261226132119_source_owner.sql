-- SPDX-License-Identifier: Elastic-2.0

-- A source belongs to the person who adds it, and so do its items. Two people
-- may each have a source for the same repository or team.
--
-- A server of the version before this one still reads both tables, but it can
-- add no source and store no item: one item per issue and one item per issue
-- and person exclude each other.

-- +goose Up
-- Who added a source was never stored: existing ones go to the person who signed in first.
ALTER TABLE sources ADD COLUMN owner_user_id uuid REFERENCES users (id);
UPDATE sources SET owner_user_id = (SELECT id FROM users ORDER BY created_at, id LIMIT 1);
ALTER TABLE sources ALTER COLUMN owner_user_id SET NOT NULL;
ALTER TABLE sources DROP CONSTRAINT sources_kind_external_key_key;
ALTER TABLE sources ADD CONSTRAINT sources_owner_user_id_kind_external_key_key UNIQUE (owner_user_id, kind, external_key);
CREATE INDEX sources_kind_external_key_idx ON sources (kind, external_key);

-- The owner of the source. It is here so that one issue has one item for each person.
ALTER TABLE incoming_items ADD COLUMN owner_user_id uuid REFERENCES users (id);
UPDATE incoming_items i SET owner_user_id = s.owner_user_id FROM sources s WHERE s.id = i.source_id;
ALTER TABLE incoming_items ALTER COLUMN owner_user_id SET NOT NULL;
ALTER TABLE incoming_items DROP CONSTRAINT incoming_items_kind_external_id_key;
ALTER TABLE incoming_items ADD CONSTRAINT incoming_items_owner_user_id_kind_external_id_key UNIQUE (owner_user_id, kind, external_id);
CREATE INDEX incoming_items_kind_external_id_idx ON incoming_items (kind, external_id);
DROP INDEX incoming_items_state_idx;
CREATE INDEX incoming_items_owner_user_id_state_idx ON incoming_items (owner_user_id, state, id DESC);

-- +goose Down
-- This fails when two people have a source for the same repository or team, or
-- an item for the same issue. Delete all but one of each first.
DROP INDEX incoming_items_owner_user_id_state_idx;
CREATE INDEX incoming_items_state_idx ON incoming_items (state, id DESC);
DROP INDEX incoming_items_kind_external_id_idx;
ALTER TABLE incoming_items ADD CONSTRAINT incoming_items_kind_external_id_key UNIQUE (kind, external_id);
ALTER TABLE incoming_items DROP COLUMN owner_user_id;
DROP INDEX sources_kind_external_key_idx;
ALTER TABLE sources ADD CONSTRAINT sources_kind_external_key_key UNIQUE (kind, external_key);
ALTER TABLE sources DROP COLUMN owner_user_id;
