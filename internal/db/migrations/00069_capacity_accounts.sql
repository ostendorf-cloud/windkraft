-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- An account belongs to one agent program, and every capacity names an account with a row.
-- Capacities from before could name the account of another program, so that the account listed
-- a runner several times. A capacity is working when it has slots or its host is signed in: none
-- of those is removed, and no slots or sign-in state change.
--
-- There is no Down, as in 00056 and 00059: the deleted rows cannot be told apart afterwards.

-- +goose StatementBegin
CREATE FUNCTION pg_temp.program_family(agent_type text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE agent_type WHEN 'claude' THEN 'anthropic' WHEN 'codex' THEN 'openai' WHEN 'antigravity' THEN 'google' ELSE 'other' END
$$;
-- +goose StatementEnd

-- A choice of a provider with an account, with the account renamed.
-- +goose StatementBegin
CREATE FUNCTION pg_temp.move_choice(choice jsonb, program text, old_name text, new_name text) RETURNS jsonb
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN choice ->> 'provider' = program AND choice ->> 'account' = old_name
                THEN jsonb_set(choice, '{account}', to_jsonb(new_name))
                ELSE choice END
$$;
-- +goose StatementEnd

-- A step with the choices of its run and its fallbacks renamed.
-- +goose StatementBegin
CREATE FUNCTION pg_temp.move_step(step jsonb, program text, old_name text, new_name text) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE AS $$
BEGIN
    IF jsonb_typeof(step -> 'agent' -> 'run') = 'object' THEN
        step := jsonb_set(step, '{agent,run}', pg_temp.move_choice(step -> 'agent' -> 'run', program, old_name, new_name));
    END IF;
    IF jsonb_typeof(step -> 'agent' -> 'fallbacks') = 'array' THEN
        step := jsonb_set(step, '{agent,fallbacks}', (
            SELECT COALESCE(jsonb_agg(pg_temp.move_choice(f, program, old_name, new_name) ORDER BY o), '[]'::jsonb)
            FROM jsonb_array_elements(step -> 'agent' -> 'fallbacks') WITH ORDINALITY AS t(f, o)));
    END IF;
    RETURN step;
END
$$;
-- +goose StatementEnd

-- A working capacity whose account has no row gets one.
INSERT INTO provider_accounts (name, family)
SELECT DISTINCT c.account, 'other'
FROM runner_capacities c
WHERE (c.slots > 0 OR c.sign_in_state = 'signed_in')
  AND NOT EXISTS (SELECT 1 FROM provider_accounts a WHERE a.name = c.account);

-- 00056 gave an account of several programs the family other, also when only one of them had
-- slots. The first program with a working capacity gives the family. This runs before the delete,
-- which would otherwise take the working capacities as wrong.
UPDATE provider_accounts a
SET family = pg_temp.program_family(f.agent_type), updated_at = now()
FROM (
    SELECT DISTINCT ON (account) account, agent_type
    FROM runner_capacities
    WHERE slots > 0 OR sign_in_state = 'signed_in'
    ORDER BY account, array_position(ARRAY['claude', 'codex', 'antigravity', 'opencode'], agent_type)
) f
WHERE a.name = f.account AND a.family = 'other' AND f.agent_type <> 'opencode';

DELETE FROM runner_capacities c
WHERE c.slots = 0 AND c.sign_in_state <> 'signed_in'
  AND NOT EXISTS (
      SELECT 1 FROM provider_accounts a WHERE a.name = c.account AND a.family = pg_temp.program_family(c.agent_type));

-- What is left under the account of another program is working: it moves to an account of its own.
-- +goose StatementBegin
DO $$
DECLARE
    pair record;
    new_name text;
    suffix text;
    n integer;
BEGIN
    FOR pair IN
        SELECT DISTINCT c.account, c.agent_type
        FROM runner_capacities c
        JOIN provider_accounts a ON a.name = c.account
        WHERE a.family <> pg_temp.program_family(c.agent_type)
        ORDER BY c.account, c.agent_type
    LOOP
        -- A name that anything holds already is never joined: it may be another login.
        n := 1;
        LOOP
            suffix := CASE WHEN n = 1 THEN '' ELSE '-' || n END;
            new_name := rtrim(left(pair.account, 60 - length(pair.agent_type) - 1 - length(suffix)), '-._')
                        || '-' || pair.agent_type || suffix;
            EXIT WHEN NOT EXISTS (
                SELECT 1 FROM provider_accounts WHERE name = new_name
                UNION ALL SELECT 1 FROM runner_capacities WHERE account = new_name
                UNION ALL SELECT 1 FROM account_budgets WHERE account = new_name
                UNION ALL SELECT 1 FROM limit_pauses WHERE account = new_name);
            n := n + 1;
        END LOOP;

        INSERT INTO provider_accounts (name, family, billing, extra_usage, reserve_percent, public_projects)
        SELECT new_name, pg_temp.program_family(pair.agent_type), billing, extra_usage, reserve_percent, public_projects
        FROM provider_accounts WHERE name = pair.account;

        -- An API account without a budget gets no run.
        INSERT INTO account_budgets (account, monthly_cost_micros, daily_cost_micros)
        SELECT new_name, monthly_cost_micros, daily_cost_micros FROM account_budgets WHERE account = pair.account;

        UPDATE limit_pauses SET account = new_name, updated_at = now()
        WHERE account = pair.account AND agent_type = pair.agent_type;

        UPDATE runner_capacities SET account = new_name, updated_at = now()
        WHERE account = pair.account AND agent_type = pair.agent_type;

        -- A choice that keeps the old name could not run any more.
        UPDATE workflows w
        SET document = jsonb_set(w.document, '{steps}', (
                SELECT jsonb_agg(pg_temp.move_step(s, pair.agent_type, pair.account, new_name) ORDER BY o)
                FROM jsonb_array_elements(w.document -> 'steps') WITH ORDINALITY AS t(s, o))),
            updated_at = now()
        WHERE EXISTS (
            SELECT 1 FROM jsonb_array_elements(w.document -> 'steps') s
            WHERE pg_temp.move_step(s, pair.agent_type, pair.account, new_name) <> s);

        UPDATE settings SET default_run = pg_temp.move_choice(default_run, pair.agent_type, pair.account, new_name)
        WHERE default_run ->> 'provider' = pair.agent_type AND default_run ->> 'account' = pair.account;
        UPDATE settings SET initiative_run = pg_temp.move_choice(initiative_run, pair.agent_type, pair.account, new_name)
        WHERE initiative_run ->> 'provider' = pair.agent_type AND initiative_run ->> 'account' = pair.account;

        RAISE NOTICE 'account %: the capacities of % move to the new account %', pair.account, pair.agent_type, new_name;
    END LOOP;
END
$$;
-- +goose StatementEnd
