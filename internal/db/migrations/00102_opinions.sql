-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The models that give their view when a person asks several models about a
-- task. Empty: none are set.
ALTER TABLE settings ADD COLUMN opinion_runs jsonb NOT NULL DEFAULT '[]'
    CHECK (jsonb_typeof(opinion_runs) = 'array');

-- One round of opinions on a task: every model answers alone, one run sums the
-- answers up and, with disputed points, the models react once and a last run
-- writes the recommendation.
CREATE TABLE opinion_rounds (
    id                   uuid        PRIMARY KEY DEFAULT uuidv7(),
    task_id              uuid        NOT NULL REFERENCES tasks (id),
    requested_by_user_id uuid        NOT NULL REFERENCES users (id),
    state                text        NOT NULL DEFAULT 'running' CHECK (state IN ('running', 'done', 'failed')),
    stage                text        NOT NULL DEFAULT 'opinions'
                                     CHECK (stage IN ('opinions', 'summary', 'reactions', 'recommendation')),
    -- The text every model gets, built once when the round starts.
    subject              text        NOT NULL,
    -- The statements every model that answered said.
    agreed               jsonb       NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(agreed) = 'array'),
    -- The disputed points with the position and the reaction of each model.
    disputed             jsonb       NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(disputed) = 'array'),
    recommendation       text,
    decision             text,
    failure_detail       text        CHECK (char_length(failure_detail) <= 4000),
    finished_at          timestamptz,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX opinion_rounds_task_id_idx ON opinion_rounds (task_id, id DESC);
CREATE INDEX opinion_rounds_requested_by_user_id_idx ON opinion_rounds (requested_by_user_id);
-- One round runs at a time per task.
CREATE UNIQUE INDEX opinion_rounds_running_idx ON opinion_rounds (task_id) WHERE state = 'running';

-- One run a round needs, repeats included.
CREATE TABLE opinion_jobs (
    id             uuid        PRIMARY KEY DEFAULT uuidv7(),
    round_id       uuid        NOT NULL REFERENCES opinion_rounds (id),
    kind           text        NOT NULL CHECK (kind IN ('opinion', 'summary', 'reaction', 'recommendation')),
    -- The number of the model, 1 to 5. 0 for the summary and the recommendation.
    number         integer     NOT NULL CHECK (number BETWEEN 0 AND 5),
    -- The run choice. Null: the default of the installation when the run starts.
    choice         jsonb,
    state          text        NOT NULL DEFAULT 'pending'
                               CHECK (state IN ('pending', 'running', 'succeeded', 'failed', 'left_out')),
    left_out       text        CHECK (left_out IN ('limit', 'no_account', 'no_runner', 'failed', 'stopped')),
    -- The latest run. Null while the job waits for its first run.
    run_id         uuid        REFERENCES runs (id),
    attempts       integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    -- Since when the job waits for a runner.
    waiting_since  timestamptz NOT NULL DEFAULT now(),
    -- The checked result of the agent.
    result         jsonb,
    failure_detail text        CHECK (char_length(failure_detail) <= 4000),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT opinion_jobs_key UNIQUE (round_id, kind, number)
);

CREATE INDEX opinion_jobs_run_id_idx ON opinion_jobs (run_id);
CREATE INDEX opinion_jobs_pending_idx ON opinion_jobs (id) WHERE state = 'pending';

-- A session belongs to a task, an initiative, a message or a job of an opinion
-- round. Exactly one is set. A session of a job has no task_id: so its runs
-- count in no limit of the task and move no task.
ALTER TABLE sessions ADD COLUMN opinion_job_id uuid REFERENCES opinion_jobs (id);
ALTER TABLE sessions DROP CONSTRAINT sessions_owner_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_owner_check CHECK (
    (task_id IS NOT NULL)::int + (initiative_id IS NOT NULL)::int + (message_id IS NOT NULL)::int
        + (opinion_job_id IS NOT NULL)::int = 1
);
CREATE INDEX sessions_opinion_job_id_idx ON sessions (opinion_job_id);
CREATE UNIQUE INDEX sessions_alive_opinion_job_idx ON sessions (opinion_job_id, step_key) WHERE NOT ended;

-- +goose Down
-- The sessions of the rounds go with their runs: without a job they have no owner.
UPDATE opinion_jobs SET run_id = NULL;
DELETE FROM usage_events WHERE run_id IN (
    SELECT r.id FROM runs r JOIN sessions s ON s.id = r.session_id WHERE s.opinion_job_id IS NOT NULL);
DELETE FROM runs WHERE session_id IN (SELECT id FROM sessions WHERE opinion_job_id IS NOT NULL);
DELETE FROM sessions WHERE opinion_job_id IS NOT NULL;
ALTER TABLE sessions DROP CONSTRAINT sessions_owner_check;
ALTER TABLE sessions DROP COLUMN opinion_job_id;
ALTER TABLE sessions ADD CONSTRAINT sessions_owner_check CHECK (
    (task_id IS NOT NULL)::int + (initiative_id IS NOT NULL)::int + (message_id IS NOT NULL)::int = 1
);
DROP TABLE opinion_jobs;
DROP TABLE opinion_rounds;
ALTER TABLE settings DROP COLUMN opinion_runs;
