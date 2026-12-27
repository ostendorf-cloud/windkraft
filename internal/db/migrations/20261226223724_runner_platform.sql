-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- What the runner runs on, as its last hello said. NULL: it did not say.
ALTER TABLE runners ADD COLUMN platform text CHECK (platform IN ('wsl', 'kubernetes', 'linux'));

-- A replaced view can only get columns at its end.
CREATE OR REPLACE VIEW runners_public AS
SELECT id, name, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access,
       refused_reason, refused_until, not_ready_cause, not_ready_reason, not_ready_since, priority,
       boundary_state, boundary_reason, hours, outside_hours_until, takes_work, platform
FROM runners
WHERE deleted_at IS NULL;

-- +goose Down
-- A view cannot lose columns, so it is created again.
DROP VIEW runners_public;
CREATE VIEW runners_public AS
SELECT id, name, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access,
       refused_reason, refused_until, not_ready_cause, not_ready_reason, not_ready_since, priority,
       boundary_state, boundary_reason, hours, outside_hours_until, takes_work
FROM runners
WHERE deleted_at IS NULL;

ALTER TABLE runners DROP COLUMN platform;
