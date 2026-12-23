-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- When several runners could take a run, the one with the higher priority gets
-- it. With 0 everywhere the priority decides nothing.
ALTER TABLE runners
    ADD COLUMN priority integer NOT NULL DEFAULT 0 CHECK (priority BETWEEN -100 AND 100);

CREATE OR REPLACE VIEW runners_public AS
SELECT id, name, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access,
       refused_reason, refused_until, not_ready_cause, not_ready_reason, not_ready_since, priority
FROM runners
WHERE deleted_at IS NULL;

-- +goose Down
-- A view cannot lose columns, so it is created again.
DROP VIEW runners_public;
CREATE VIEW runners_public AS
SELECT id, name, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access,
       refused_reason, refused_until, not_ready_cause, not_ready_reason, not_ready_since
FROM runners
WHERE deleted_at IS NULL;

ALTER TABLE runners
    DROP COLUMN priority;
