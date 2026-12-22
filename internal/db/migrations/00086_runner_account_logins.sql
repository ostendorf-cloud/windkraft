-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A runner may hold several accounts of one agent program. Each has its own
-- login: the empty text is the default login of the program, every other one is
-- a login directory on the host named like the account. Every capacity that
-- exists keeps the default login. A capacity without an account has the default
-- login, so a runner holds at most one of those for a program.
ALTER TABLE runner_capacities ADD COLUMN login text NOT NULL DEFAULT ''
    CHECK (login = '' OR login IS NOT DISTINCT FROM account);
ALTER TABLE runner_capacities DROP CONSTRAINT runner_capacities_pkey;
ALTER TABLE runner_capacities ADD CONSTRAINT runner_capacities_key UNIQUE NULLS NOT DISTINCT (runner_id, agent_type, account);
CREATE UNIQUE INDEX runner_capacities_default_login_idx ON runner_capacities (runner_id, agent_type) WHERE login = '';

-- A session can only be resumed in the login directory it started in.
ALTER TABLE sessions ADD COLUMN login text NOT NULL DEFAULT '';
