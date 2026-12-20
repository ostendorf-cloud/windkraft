-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The agent types codex and opencode join claude. Each CHECK that names the
-- types is dropped and added again with the three types.
ALTER TABLE agent_profiles DROP CONSTRAINT agent_profiles_agent_type_check;
ALTER TABLE agent_profiles ADD CONSTRAINT agent_profiles_agent_type_check
    CHECK (agent_type IN ('claude', 'codex', 'opencode'));

ALTER TABLE runners DROP CONSTRAINT runners_agent_types_check;
ALTER TABLE runners ADD CONSTRAINT runners_agent_types_check
    CHECK (cardinality(agent_types) <= 20 AND agent_types <@ ARRAY['claude', 'codex', 'opencode']::text[]);

ALTER TABLE runner_capacities DROP CONSTRAINT runner_capacities_agent_type_check;
ALTER TABLE runner_capacities ADD CONSTRAINT runner_capacities_agent_type_check
    CHECK (agent_type IN ('claude', 'codex', 'opencode'));

ALTER TABLE limit_pauses DROP CONSTRAINT limit_pauses_agent_type_check;
ALTER TABLE limit_pauses ADD CONSTRAINT limit_pauses_agent_type_check
    CHECK (agent_type IN ('claude', 'codex', 'opencode'));

ALTER TABLE sessions DROP CONSTRAINT sessions_agent_type_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_agent_type_check
    CHECK (agent_type IN ('claude', 'codex', 'opencode'));
