-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The hash of the read token of a live run. The server stores only the hash.
-- It is cleared when the run ends.
ALTER TABLE runs ADD COLUMN read_token_hash bytea;
CREATE UNIQUE INDEX runs_read_token_hash_idx ON runs (read_token_hash) WHERE read_token_hash IS NOT NULL;

-- Whether the runs of a runner get a read token for the API.
ALTER TABLE runners ADD COLUMN read_access boolean NOT NULL DEFAULT true;

CREATE OR REPLACE VIEW runners_public AS
SELECT id, name, account, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access
FROM runners;
