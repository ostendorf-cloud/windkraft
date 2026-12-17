-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- One agent session per task and step. A session ends when the task is done,
-- canceled or rebound, so only one session per task and step is alive.
CREATE TABLE sessions (
    id            uuid        PRIMARY KEY DEFAULT uuidv7(),
    task_id       uuid        NOT NULL REFERENCES tasks (id),
    step_key      text        NOT NULL,
    step_name     text        NOT NULL,
    runner_id     uuid        NOT NULL REFERENCES runners (id),
    agent_profile text        NOT NULL,
    agent_type    text        NOT NULL CHECK (agent_type IN ('claude')),
    model         text        NOT NULL,
    -- A session keeps the model and the arguments it started with.
    arguments     text[]      NOT NULL,
    ended         boolean     NOT NULL DEFAULT false,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX sessions_task_id_idx ON sessions (task_id);
-- The list of sessions shows the most recently active first.
CREATE INDEX sessions_recent_idx ON sessions (updated_at DESC, id DESC);
CREATE INDEX sessions_runner_id_idx ON sessions (runner_id);
CREATE UNIQUE INDEX sessions_alive_idx ON sessions (task_id, step_key) WHERE NOT ended;

CREATE TABLE runs (
    id             uuid        PRIMARY KEY DEFAULT uuidv7(),
    session_id     uuid        NOT NULL REFERENCES sessions (id),
    attempt        integer     NOT NULL CHECK (attempt >= 1),
    state          text        NOT NULL CHECK (state IN ('starting', 'running', 'succeeded', 'failed', 'stopped', 'lost')),
    outcome        text,
    failure        text        CHECK (failure IN ('exit_code', 'no_result', 'invalid_result', 'timeout', 'usage_limit', 'runner_error')),
    failure_detail text,
    exit_code      integer,
    cols           integer     NOT NULL DEFAULT 200 CHECK (cols > 0),
    rows           integer     NOT NULL DEFAULT 50 CHECK (rows > 0),
    -- The number of bytes counted, also those beyond the limit that were dropped.
    recording_size bigint      NOT NULL DEFAULT 0 CHECK (recording_size >= 0),
    started_at     timestamptz,
    ended_at       timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (session_id, attempt),
    CHECK (failure IS NULL OR state = 'failed'),
    CHECK ((state IN ('starting', 'running')) = (ended_at IS NULL))
);

-- Only the live runs are looked up by state.
CREATE INDEX runs_live_idx ON runs (state) WHERE state IN ('starting', 'running');

-- The terminal bytes of a run are a file in the data directory. The row says
-- which file, how big it is and when it expires.
CREATE TABLE run_recordings (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    run_id     uuid        NOT NULL UNIQUE REFERENCES runs (id) ON DELETE CASCADE,
    file_name  text        NOT NULL CHECK (file_name !~ '[/\\]'),
    size_bytes bigint      NOT NULL DEFAULT 0 CHECK (size_bytes >= 0),
    expires_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX run_recordings_expires_at_idx ON run_recordings (expires_at);

ALTER TABLE tasks ADD COLUMN current_run_id uuid REFERENCES runs (id);
CREATE INDEX tasks_current_run_id_idx ON tasks (current_run_id);

ALTER TABLE comments ADD CONSTRAINT comments_run_id_fkey FOREIGN KEY (run_id) REFERENCES runs (id);
