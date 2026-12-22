-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A step names what runs it as a choice: provider, account and model, with up
-- to three fallbacks. The agent profiles go away. The free arguments of a
-- profile are not carried over: the notices below name each profile that had
-- some, so the release notes can list them.

-- +goose StatementBegin
DO $$
DECLARE
    p record;
    w record;
    step jsonb;
    profile_name text;
    shown integer;
BEGIN
    FOR p IN SELECT a.name, a.arguments FROM agent_profiles a WHERE cardinality(a.arguments) > 0 ORDER BY a.name LOOP
        RAISE NOTICE 'agent profile % had the arguments % that are not carried over', p.name, p.arguments;
    END LOOP;
    -- A name without a profile, and the names beyond three choices, are dropped.
    FOR w IN SELECT id, name AS workflow, document FROM workflows ORDER BY name LOOP
        FOR step IN SELECT s FROM jsonb_array_elements(w.document -> 'steps') s LOOP
            IF jsonb_typeof(step -> 'agent') IS DISTINCT FROM 'object' THEN
                CONTINUE;
            END IF;
            shown := 0;
            FOR profile_name IN SELECT n FROM jsonb_array_elements_text(
                COALESCE(step -> 'agent' -> 'agent_profiles', jsonb_build_array(step -> 'agent' -> 'agent_profile'))) n LOOP
                IF NOT EXISTS (SELECT 1 FROM agent_profiles a WHERE a.name = profile_name) THEN
                    RAISE NOTICE 'workflow %, step %: the agent profile % does not exist and is dropped', w.workflow, step ->> 'key', profile_name;
                ELSE
                    shown := shown + 1;
                    IF shown > 4 THEN
                        RAISE NOTICE 'workflow %, step %: the agent profile % is dropped, a step keeps a run and three fallbacks', w.workflow, step ->> 'key', profile_name;
                    END IF;
                END IF;
            END LOOP;
        END LOOP;
    END LOOP;
END
$$;
-- +goose StatementEnd

-- The choice of a profile: its agent type as the provider and its model. A model
-- that does not fit the pattern of the contract is left out, so the program
-- takes its default.
-- +goose StatementBegin
CREATE FUNCTION pg_temp.run_choice(profile text) RETURNS jsonb
LANGUAGE sql STABLE AS $$
    SELECT jsonb_strip_nulls(jsonb_build_object(
        'provider', a.agent_type,
        'model', CASE WHEN a.model ~ '^[A-Za-z0-9][]A-Za-z0-9._:/[-]{0,79}$' THEN a.model END))
    FROM agent_profiles a
    WHERE a.name = profile
$$;
-- +goose StatementEnd

-- The choices of a step: the profiles in order, those that exist, at most four.
-- The first is the run, the rest are the fallbacks.
-- +goose StatementBegin
CREATE FUNCTION pg_temp.run_choices(agent jsonb) RETURNS jsonb
LANGUAGE sql STABLE AS $$
    SELECT COALESCE(jsonb_agg(c ORDER BY o), '[]'::jsonb)
    FROM (
        SELECT pg_temp.run_choice(n) AS c, o
        FROM jsonb_array_elements_text(COALESCE(agent -> 'agent_profiles', jsonb_build_array(agent -> 'agent_profile')))
             WITH ORDINALITY AS t(n, o)
    ) x
    WHERE c IS NOT NULL
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION pg_temp.map_agent(agent jsonb) RETURNS jsonb
LANGUAGE sql STABLE AS $$
    SELECT (agent - 'agent_profile' - 'agent_profiles') || jsonb_strip_nulls(jsonb_build_object(
        'run', c -> 0,
        'fallbacks', CASE WHEN jsonb_array_length(c) > 1 THEN (
            SELECT jsonb_agg(f ORDER BY o) FROM (
                SELECT f, o FROM jsonb_array_elements(c) WITH ORDINALITY AS t(f, o) WHERE o BETWEEN 2 AND 4
            ) y) END))
    FROM (SELECT pg_temp.run_choices(agent) AS c) z
$$;
-- +goose StatementEnd

UPDATE workflows w
SET document = jsonb_set(w.document, '{steps}', (
        SELECT jsonb_agg(
            CASE WHEN jsonb_typeof(s.step -> 'agent') = 'object'
                 THEN jsonb_set(s.step, '{agent}', pg_temp.map_agent(s.step -> 'agent'))
                 ELSE s.step END
            ORDER BY s.ord)
        FROM jsonb_array_elements(w.document -> 'steps') WITH ORDINALITY AS s(step, ord)
    )),
    updated_at = now()
WHERE EXISTS (SELECT 1 FROM jsonb_array_elements(w.document -> 'steps') s WHERE jsonb_typeof(s -> 'agent') = 'object');

-- The default of the installation, and the choice that runs the turns of an
-- initiative. A null conversation profile turned the turns off: that is its own
-- switch now, because a null run means the default of the installation.
ALTER TABLE settings ADD COLUMN default_run jsonb CHECK (jsonb_typeof(default_run) = 'object');
ALTER TABLE settings ADD COLUMN initiative_turns boolean NOT NULL DEFAULT false;
ALTER TABLE settings ADD COLUMN initiative_run jsonb CHECK (jsonb_typeof(initiative_run) = 'object');

UPDATE settings
SET initiative_turns = initiative_agent_profile IS NOT NULL,
    initiative_run = pg_temp.run_choice(initiative_agent_profile);

DROP INDEX settings_initiative_agent_profile_idx;
ALTER TABLE settings DROP COLUMN initiative_agent_profile;

-- A session shows the account of its latest run. It no longer names a profile or
-- keeps free arguments.
ALTER TABLE sessions ADD COLUMN account text NOT NULL DEFAULT '';
UPDATE sessions s
SET account = COALESCE((SELECT r.account FROM runs r WHERE r.session_id = s.id ORDER BY r.created_at DESC, r.id DESC LIMIT 1), '');
ALTER TABLE sessions DROP COLUMN agent_profile;
ALTER TABLE sessions DROP COLUMN arguments;

DROP TABLE agent_profiles;

-- +goose Down
CREATE TABLE agent_profiles (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    name       text        NOT NULL UNIQUE CHECK (name ~ '^[a-z0-9][a-z0-9._-]*$' AND char_length(name) <= 60),
    agent_type text        NOT NULL CHECK (agent_type IN ('claude', 'codex', 'opencode', 'antigravity')),
    model      text        NOT NULL CHECK (char_length(model) BETWEEN 1 AND 100),
    arguments  text[]      NOT NULL DEFAULT '{}' CHECK (cardinality(arguments) <= 20 AND char_length(array_to_string(arguments, E'\n')) <= 4200),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE sessions ADD COLUMN arguments text[] NOT NULL DEFAULT '{}';
ALTER TABLE sessions ADD COLUMN agent_profile text NOT NULL DEFAULT '';
ALTER TABLE sessions DROP COLUMN account;
ALTER TABLE settings ADD COLUMN initiative_agent_profile text REFERENCES agent_profiles (name) ON UPDATE CASCADE;
CREATE INDEX settings_initiative_agent_profile_idx ON settings (initiative_agent_profile);
ALTER TABLE settings DROP COLUMN initiative_run;
ALTER TABLE settings DROP COLUMN initiative_turns;
ALTER TABLE settings DROP COLUMN default_run;
