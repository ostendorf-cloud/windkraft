-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
CREATE TABLE runners (
    id           uuid        PRIMARY KEY DEFAULT uuidv7(),
    name         text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 60),
    account      text        NOT NULL CHECK (account ~ '^[a-z0-9][a-z0-9._-]*$' AND char_length(account) <= 60),
    enabled      boolean     NOT NULL DEFAULT true,
    -- SHA-256 of the token. The token itself is never stored.
    token_hash   bytea       NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    last_seen_at timestamptz,
    version      text,
    -- The connection handler must filter the hello of a runner to the known
    -- agent types first: this check refuses any other value.
    agent_types  text[]      NOT NULL DEFAULT '{}' CHECK (cardinality(agent_types) <= 20 AND agent_types <@ ARRAY['claude']::text[]),
    problems     text[]      NOT NULL DEFAULT '{}' CHECK (cardinality(problems) <= 20),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX runners_name_id_idx ON runners (name, id);

-- Everything of a runner but the hash of its token. Reads go through it, so
-- the hash leaves the table only in the lookup by token. A column added to
-- runners later needs CREATE OR REPLACE VIEW runners_public in the same
-- migration, or the reads do not see it.
CREATE VIEW runners_public AS
SELECT id, name, account, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at
FROM runners;

CREATE TABLE runner_capacities (
    runner_id  uuid        NOT NULL REFERENCES runners (id) ON DELETE CASCADE,
    agent_type text        NOT NULL CHECK (agent_type IN ('claude')),
    slots      integer     NOT NULL CHECK (slots BETWEEN 0 AND 50),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (runner_id, agent_type)
);

-- An agent type is paused for every runner of an account until the reset time.
CREATE TABLE limit_pauses (
    id           uuid        PRIMARY KEY DEFAULT uuidv7(),
    account      text        NOT NULL CHECK (account ~ '^[a-z0-9][a-z0-9._-]*$' AND char_length(account) <= 60),
    agent_type   text        NOT NULL CHECK (agent_type IN ('claude')),
    paused_until timestamptz NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (account, agent_type)
);
