-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A provider account is a login of one model family that runners use. The
-- scheduler picks among them by billing, reserve, quota and family.
CREATE TABLE provider_accounts (
    id                 uuid        PRIMARY KEY DEFAULT uuidv7(),
    name               text        NOT NULL UNIQUE CHECK (name ~ '^[a-z0-9][a-z0-9._-]*$' AND char_length(name) <= 60),
    family             text        NOT NULL CHECK (family IN ('anthropic', 'openai', 'google', 'other')),
    billing            text        NOT NULL DEFAULT 'unknown' CHECK (billing IN ('subscription', 'api', 'unknown')),
    -- Whether the account may continue into paid overage. No adapter does it.
    extra_usage        boolean     NOT NULL DEFAULT false,
    -- The share of the quota that stays unused, in percent.
    reserve_percent    integer     NOT NULL DEFAULT 20 CHECK (reserve_percent BETWEEN 0 AND 90),
    public_projects    boolean     NOT NULL DEFAULT false,
    -- The last reading of the quota a runner reported. Null when unknown.
    quota_left_percent integer     CHECK (quota_left_percent BETWEEN 0 AND 100),
    quota_observed_at  timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);

-- Every account that exists today becomes a row with unknown billing, so the
-- scheduler parks it until an admin sets the billing. The family comes from
-- the agent types of the capacities that use the account.
INSERT INTO provider_accounts (name, family)
SELECT r.account,
       CASE
           WHEN bool_or(c.agent_type = 'claude') AND NOT bool_or(c.agent_type <> 'claude') THEN 'anthropic'
           WHEN bool_or(c.agent_type = 'codex') AND NOT bool_or(c.agent_type <> 'codex') THEN 'openai'
           ELSE 'other'
       END
FROM runners r
LEFT JOIN runner_capacities c ON c.runner_id = r.id
GROUP BY r.account;

-- Each agent type of a host can carry its own login. runners.account stays as
-- the default of a new capacity.
ALTER TABLE runner_capacities ADD COLUMN account text;
UPDATE runner_capacities c SET account = r.account FROM runners r WHERE r.id = c.runner_id;
ALTER TABLE runner_capacities ALTER COLUMN account SET NOT NULL;
ALTER TABLE runner_capacities ADD CONSTRAINT runner_capacities_account_check
    CHECK (account ~ '^[a-z0-9][a-z0-9._-]*$' AND char_length(account) <= 60);

-- Whether the repository is private. Unknown counts as public.
ALTER TABLE projects ADD COLUMN private boolean NOT NULL DEFAULT false;

-- The account and the model family that wrote a run, set at start.
ALTER TABLE runs ADD COLUMN account text;
ALTER TABLE runs ADD COLUMN family text;

-- The session ID that an agent chooses itself.
ALTER TABLE sessions ADD COLUMN agent_session_id text;

-- With this setting on, a step marked independent never goes to a family that wrote on the task.
ALTER TABLE settings ADD COLUMN independent_family boolean NOT NULL DEFAULT false;

-- The agent type antigravity joins claude, codex and opencode.
ALTER TABLE agent_profiles DROP CONSTRAINT agent_profiles_agent_type_check;
ALTER TABLE agent_profiles ADD CONSTRAINT agent_profiles_agent_type_check
    CHECK (agent_type IN ('claude', 'codex', 'opencode', 'antigravity'));

ALTER TABLE runners DROP CONSTRAINT runners_agent_types_check;
ALTER TABLE runners ADD CONSTRAINT runners_agent_types_check
    CHECK (cardinality(agent_types) <= 20 AND agent_types <@ ARRAY['claude', 'codex', 'opencode', 'antigravity']::text[]);

ALTER TABLE runner_capacities DROP CONSTRAINT runner_capacities_agent_type_check;
ALTER TABLE runner_capacities ADD CONSTRAINT runner_capacities_agent_type_check
    CHECK (agent_type IN ('claude', 'codex', 'opencode', 'antigravity'));

ALTER TABLE limit_pauses DROP CONSTRAINT limit_pauses_agent_type_check;
ALTER TABLE limit_pauses ADD CONSTRAINT limit_pauses_agent_type_check
    CHECK (agent_type IN ('claude', 'codex', 'opencode', 'antigravity'));

ALTER TABLE sessions DROP CONSTRAINT sessions_agent_type_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_agent_type_check
    CHECK (agent_type IN ('claude', 'codex', 'opencode', 'antigravity'));
