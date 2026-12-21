-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A session belongs to a task or to an initiative: the short conversation turn
-- of an initiative has no task. Exactly one of the two is set.
ALTER TABLE sessions ALTER COLUMN task_id DROP NOT NULL;
ALTER TABLE sessions ADD COLUMN initiative_id uuid REFERENCES initiatives (id);
ALTER TABLE sessions ADD CONSTRAINT sessions_owner_check CHECK ((task_id IS NULL) <> (initiative_id IS NULL));
CREATE INDEX sessions_initiative_id_idx ON sessions (initiative_id);
-- The existing sessions_alive_idx stays: rows with a null task_id never collide in it.
CREATE UNIQUE INDEX sessions_alive_initiative_idx ON sessions (initiative_id, step_key) WHERE NOT ended;

-- The structured state of an initiative that the agent rewrites in each turn:
-- aim, decisions taken with a one-line reason for rejected options, open
-- questions, exclusions. It is the bounded memory of the conversation.
ALTER TABLE initiatives ADD COLUMN working_state text NOT NULL DEFAULT '' CHECK (char_length(working_state) <= 6000);

-- When a person asked for changes to a concept round. A turn reads what is newer than the last turn.
ALTER TABLE initiative_rounds ADD COLUMN change_requested_at timestamptz;

-- A free message of a person to an initiative.
CREATE TABLE initiative_messages (
    id                 uuid        PRIMARY KEY DEFAULT uuidv7(),
    initiative_id      uuid        NOT NULL REFERENCES initiatives (id),
    body               text        NOT NULL CHECK (char_length(body) BETWEEN 1 AND 4000),
    created_by_user_id uuid        NOT NULL REFERENCES users (id),
    created_at         timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX initiative_messages_initiative_id_idx ON initiative_messages (initiative_id, created_at);
CREATE INDEX initiative_messages_created_by_user_id_idx ON initiative_messages (created_by_user_id);

-- One turn of the conversation: a short, fresh agent session with a bounded
-- input built from the stored state.
CREATE TABLE initiative_turns (
    id             uuid        PRIMARY KEY DEFAULT uuidv7(),
    initiative_id  uuid        NOT NULL REFERENCES initiatives (id),
    trigger        text        NOT NULL CHECK (trigger IN ('created', 'answered', 'changes_requested', 'message', 'retry')),
    state          text        NOT NULL CHECK (state IN ('pending', 'running', 'succeeded', 'failed')),
    -- The latest run of the turn. Null while the turn waits for its first run.
    run_id         uuid        REFERENCES runs (id),
    -- The newest input this turn covers: what is newer than this is for the next turn.
    input_until    timestamptz,
    brief_bytes    integer     CHECK (brief_bytes >= 0),
    failure_detail text        CHECK (char_length(failure_detail) <= 4000),
    -- The comment of the agent of a turn that succeeded.
    comment        text        CHECK (char_length(comment) <= 20000),
    -- How many runs the turn started. A turn repeats a failed run once.
    attempts       integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX initiative_turns_initiative_id_idx ON initiative_turns (initiative_id, id DESC);
CREATE INDEX initiative_turns_run_id_idx ON initiative_turns (run_id);
-- A trigger while a turn is pending merges into it. A turn may run while the next waits.
CREATE UNIQUE INDEX initiative_turns_pending_idx ON initiative_turns (initiative_id) WHERE state = 'pending';
CREATE UNIQUE INDEX initiative_turns_running_idx ON initiative_turns (initiative_id) WHERE state = 'running';

-- The agent profile that runs the turns. Null turns them off.
ALTER TABLE settings ADD COLUMN initiative_agent_profile text REFERENCES agent_profiles (name) ON UPDATE CASCADE;
CREATE INDEX settings_initiative_agent_profile_idx ON settings (initiative_agent_profile);
