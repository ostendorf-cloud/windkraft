-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- What the last hello of a runner said about the box its agents run in. Both are
-- NULL for a runner that never said it, which is one of an earlier release.
ALTER TABLE runners
    ADD COLUMN boundary_state text CHECK (boundary_state IN ('active', 'off', 'unavailable')),
    ADD COLUMN boundary_reason text;

CREATE OR REPLACE VIEW runners_public AS
SELECT id, name, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access,
       refused_reason, refused_until, not_ready_cause, not_ready_reason, not_ready_since, priority,
       boundary_state, boundary_reason
FROM runners
WHERE deleted_at IS NULL;

-- +goose Down
-- A view cannot lose columns, so it is created again.
DROP VIEW runners_public;
CREATE VIEW runners_public AS
SELECT id, name, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access,
       refused_reason, refused_until, not_ready_cause, not_ready_reason, not_ready_since, priority
FROM runners
WHERE deleted_at IS NULL;

ALTER TABLE runners
    DROP COLUMN boundary_state,
    DROP COLUMN boundary_reason;
