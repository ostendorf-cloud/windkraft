-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A deleted runner is marked, not removed: sessions, checks and tasks refer to
-- its row, and they keep its name and account.
ALTER TABLE runners ADD COLUMN deleted_at timestamptz;

CREATE OR REPLACE VIEW runners_public AS
SELECT id, name, account, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access,
       refused_reason, refused_until
FROM runners
WHERE deleted_at IS NULL;

-- +goose Down
CREATE OR REPLACE VIEW runners_public AS
SELECT id, name, account, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access,
       refused_reason, refused_until
FROM runners;

ALTER TABLE runners DROP COLUMN deleted_at;
