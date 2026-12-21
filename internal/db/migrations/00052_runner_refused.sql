-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A runner that refused a run because its host or the repository failed the
-- preflight gets no run until refused_until, or until it connects again.
ALTER TABLE runners ADD COLUMN refused_reason text, ADD COLUMN refused_until timestamptz;

CREATE OR REPLACE VIEW runners_public AS
SELECT id, name, account, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access,
       refused_reason, refused_until
FROM runners;
