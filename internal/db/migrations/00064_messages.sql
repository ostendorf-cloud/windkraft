-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A message of a person that one short agent run sorts into a task, a chat or
-- a message of an open chat.
CREATE TABLE messages (
    id                 uuid        PRIMARY KEY DEFAULT uuidv7(),
    body               text        NOT NULL CHECK (char_length(body) BETWEEN 1 AND 4000),
    created_by_user_id uuid        NOT NULL REFERENCES users (id),
    state              text        NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'running', 'sorted', 'failed')),
    -- The latest run of the sorting. Null while the message waits for its first run.
    run_id             uuid        REFERENCES runs (id),
    -- How many runs the sorting started. A failed run repeats once.
    attempts           integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    -- What the sorting did. Null until the message is sorted.
    action             text        CHECK (action IN ('task', 'chat', 'continue')),
    task_id            uuid        REFERENCES tasks (id),
    initiative_id      uuid        REFERENCES initiatives (id),
    -- The comment of the agent.
    comment            text        CHECK (char_length(comment) <= 20000),
    failure_detail     text        CHECK (char_length(failure_detail) <= 4000),
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT messages_link_check CHECK (
        CASE action
            WHEN 'task' THEN task_id IS NOT NULL AND initiative_id IS NULL
            WHEN 'chat' THEN task_id IS NULL AND initiative_id IS NOT NULL
            WHEN 'continue' THEN task_id IS NULL AND initiative_id IS NOT NULL
            ELSE task_id IS NULL AND initiative_id IS NULL
        END
    ),
    CONSTRAINT messages_sorted_check CHECK ((state = 'sorted') = (action IS NOT NULL))
);

CREATE INDEX messages_created_by_user_id_idx ON messages (created_by_user_id, id DESC);
CREATE INDEX messages_run_id_idx ON messages (run_id);
CREATE INDEX messages_task_id_idx ON messages (task_id);
CREATE INDEX messages_initiative_id_idx ON messages (initiative_id);
CREATE INDEX messages_pending_idx ON messages (id) WHERE state = 'pending';

-- A session belongs to a task, an initiative or a message. Exactly one is set.
ALTER TABLE sessions ADD COLUMN message_id uuid REFERENCES messages (id);
ALTER TABLE sessions DROP CONSTRAINT sessions_owner_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_owner_check CHECK (
    (task_id IS NOT NULL)::int + (initiative_id IS NOT NULL)::int + (message_id IS NOT NULL)::int = 1
);
CREATE INDEX sessions_message_id_idx ON sessions (message_id);
CREATE UNIQUE INDEX sessions_alive_message_idx ON sessions (message_id, step_key) WHERE NOT ended;
