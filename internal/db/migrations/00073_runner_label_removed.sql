-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Usage, budgets and pauses belong to the account of a run (runs.account). The label of a runner
-- named one account for a host that is signed in to several, so it goes. A capacity can have no
-- account: it starts no run until one is put on it. No account, budget or capacity changes.
--
-- There is no Down, as in 00056: the labels cannot be made up again.
DROP VIEW runners_public;

ALTER TABLE runners DROP COLUMN account;

CREATE VIEW runners_public AS
SELECT id, name, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access,
       refused_reason, refused_until
FROM runners
WHERE deleted_at IS NULL;

ALTER TABLE runner_capacities ALTER COLUMN account DROP NOT NULL;
