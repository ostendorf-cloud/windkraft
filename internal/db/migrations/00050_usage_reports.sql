-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The usage report and the budget check read the runs by the day they ended.
CREATE INDEX runs_ended_at_idx ON runs (ended_at) WHERE ended_at IS NOT NULL;

-- A monthly budget of one account, in millionths of a US dollar at list price.
-- The scheduler starts no new run on a runner of an account that spent more in
-- the current UTC month.
CREATE TABLE account_budgets (
    id                  uuid        PRIMARY KEY DEFAULT uuidv7(),
    account             text        NOT NULL UNIQUE CHECK (account ~ '^[a-z0-9][a-z0-9._-]*$' AND char_length(account) <= 60),
    monthly_cost_micros bigint      NOT NULL CHECK (monthly_cost_micros > 0),
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now()
);
