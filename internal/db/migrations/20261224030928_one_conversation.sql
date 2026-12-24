-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The one conversation of the installation and the turns of the built-in
-- orchestrator (decisions/0009). The wall clock can step back, so write_order
-- says which row is newer, and no time and no uuidv7 id does.

ALTER TABLE orchestrator
    ADD COLUMN sort_run jsonb,
    ADD COLUMN decide_run jsonb,
    ADD COLUMN daily_limit_micros bigint CHECK (daily_limit_micros > 0);

CREATE TABLE orchestrator_turns (
    id             uuid        PRIMARY KEY DEFAULT uuidv7(),
    write_order    bigint      NOT NULL DEFAULT nextval('write_order'),
    stage          text        NOT NULL CHECK (stage IN ('sort', 'decide')),
    state          text        NOT NULL DEFAULT 'waiting'
                   CHECK (state IN ('waiting', 'running', 'performing', 'done', 'failed', 'dropped')),
    run_id         uuid        REFERENCES runs (id) ON DELETE SET NULL,
    attempts       integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    comment        text        CHECK (char_length(comment) <= 20000),
    failure_detail text        CHECK (char_length(failure_detail) <= 4000),
    brief_bytes    integer,
    notes          jsonb,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);

-- One turn is open at a time.
CREATE UNIQUE INDEX orchestrator_turns_open_idx ON orchestrator_turns ((true))
    WHERE state IN ('waiting', 'running', 'performing');
CREATE INDEX orchestrator_turns_order_idx ON orchestrator_turns (write_order DESC);
CREATE INDEX orchestrator_turns_run_id_idx ON orchestrator_turns (run_id);

CREATE TABLE orchestrator_messages (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    write_order bigint      NOT NULL DEFAULT nextval('write_order'),
    author      text        NOT NULL CHECK (author IN ('person', 'orchestrator')),
    user_id     uuid        REFERENCES users (id),
    turn_id     uuid        REFERENCES orchestrator_turns (id),
    body        text        NOT NULL CHECK (char_length(body) BETWEEN 1 AND 100000),
    corrects_id uuid        REFERENCES orchestrator_messages (id),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CHECK ((author = 'person') = (user_id IS NOT NULL))
);

CREATE INDEX orchestrator_messages_order_idx ON orchestrator_messages (write_order DESC);
CREATE INDEX orchestrator_messages_turn_id_idx ON orchestrator_messages (turn_id);
CREATE INDEX orchestrator_messages_user_id_idx ON orchestrator_messages (user_id);
CREATE INDEX orchestrator_messages_corrects_id_idx ON orchestrator_messages (corrects_id);
CREATE INDEX orchestrator_messages_body_idx ON orchestrator_messages USING gin (lower(body) gin_trgm_ops);

-- What wakes a turn. The event bus is in memory only, so each is a row written
-- in the transaction of the change it reports. due_at is real time.
CREATE TABLE orchestrator_events (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    write_order bigint      NOT NULL DEFAULT nextval('write_order'),
    kind        text        NOT NULL CHECK (kind IN ('message', 'person_decided', 'task_waiting', 'task_attention',
                            'task_done', 'task_canceled', 'run_slow', 'release_done', 'release_held', 'time', 'fallback')),
    task_id     uuid        REFERENCES tasks (id) ON DELETE CASCADE,
    run_id      uuid        REFERENCES runs (id) ON DELETE CASCADE,
    message_id  uuid        REFERENCES orchestrator_messages (id),
    entry_id    uuid        REFERENCES orchestrator_log (id),
    project_id  uuid        REFERENCES projects (id) ON DELETE CASCADE,
    release     text,
    -- A line that says what happened, for the brief.
    detail      text,
    -- The kind and the object, so an open event exists once.
    dedupe      text        NOT NULL,
    due_at      timestamptz NOT NULL,
    turn_id     uuid        REFERENCES orchestrator_turns (id),
    failures    integer     NOT NULL DEFAULT 0 CHECK (failures >= 0),
    -- An event of a failed turn does not start the next one by itself.
    parked      boolean     NOT NULL DEFAULT false,
    state       text        NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'taken', 'done', 'failed', 'dropped')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX orchestrator_events_open_idx ON orchestrator_events (dedupe) WHERE state = 'open';
CREATE INDEX orchestrator_events_due_idx ON orchestrator_events (due_at) WHERE state = 'open' AND NOT parked;
CREATE INDEX orchestrator_events_turn_id_idx ON orchestrator_events (turn_id);
CREATE INDEX orchestrator_events_task_id_idx ON orchestrator_events (task_id);
CREATE INDEX orchestrator_events_run_id_idx ON orchestrator_events (run_id);
CREATE INDEX orchestrator_events_message_id_idx ON orchestrator_events (message_id);
CREATE INDEX orchestrator_events_entry_id_idx ON orchestrator_events (entry_id);
CREATE INDEX orchestrator_events_project_id_idx ON orchestrator_events (project_id);

-- The actions of a turn, stored with its result and then performed one by one.
CREATE TABLE orchestrator_turn_actions (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    turn_id    uuid        NOT NULL REFERENCES orchestrator_turns (id),
    position   integer     NOT NULL CHECK (position >= 0),
    message_id uuid        REFERENCES orchestrator_messages (id),
    action     jsonb       NOT NULL,
    state      text        NOT NULL DEFAULT 'pending'
               CHECK (state IN ('pending', 'done', 'proposed', 'refused', 'failed', 'dropped')),
    detail     text,
    -- How often the server could not perform it, so it gives up in the end.
    failures   integer     NOT NULL DEFAULT 0 CHECK (failures >= 0),
    entry_id   uuid        REFERENCES orchestrator_log (id),
    task_id    uuid        REFERENCES tasks (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (turn_id, position)
);

CREATE INDEX orchestrator_turn_actions_message_id_idx ON orchestrator_turn_actions (message_id);
CREATE INDEX orchestrator_turn_actions_entry_id_idx ON orchestrator_turn_actions (entry_id);
CREATE INDEX orchestrator_turn_actions_task_id_idx ON orchestrator_turn_actions (task_id);

-- Questions and cards, under a message of the orchestrator.
CREATE TABLE orchestrator_questions (
    id            uuid        PRIMARY KEY DEFAULT uuidv7(),
    write_order   bigint      NOT NULL DEFAULT nextval('write_order'),
    message_id    uuid        NOT NULL REFERENCES orchestrator_messages (id),
    kind          text        NOT NULL CHECK (kind IN ('question', 'card')),
    title         text        NOT NULL,
    body          text        NOT NULL,
    options       jsonb       NOT NULL DEFAULT '[]',
    recommended   integer,
    task_ids      uuid[]      NOT NULL DEFAULT '{}',
    commands      jsonb       NOT NULL DEFAULT '[]',
    expected      text        NOT NULL DEFAULT '',
    state         text        NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'answered', 'closed')),
    answer_option integer,
    answer_id     uuid        REFERENCES orchestrator_messages (id),
    answered_by   uuid        REFERENCES users (id),
    closed_reason text,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX orchestrator_questions_message_id_idx ON orchestrator_questions (message_id);
CREATE INDEX orchestrator_questions_open_idx ON orchestrator_questions (write_order) WHERE state = 'open';
CREATE INDEX orchestrator_questions_answer_id_idx ON orchestrator_questions (answer_id);
CREATE INDEX orchestrator_questions_answered_by_idx ON orchestrator_questions (answered_by);

-- What an option of a question means for a task: the answer to its open request.
CREATE TABLE orchestrator_question_effects (
    id            uuid        PRIMARY KEY DEFAULT uuidv7(),
    question_id   uuid        NOT NULL REFERENCES orchestrator_questions (id),
    option_index  integer     NOT NULL CHECK (option_index >= 0),
    task_id       uuid        NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    request_id    uuid        NOT NULL,
    response      jsonb       NOT NULL,
    state         text        CHECK (state IN ('applied', 'skipped')),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (question_id, option_index, task_id)
);

CREATE INDEX orchestrator_question_effects_task_id_idx ON orchestrator_question_effects (task_id);

-- Times the orchestrator set to be woken at.
CREATE TABLE orchestrator_times (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    at         timestamptz NOT NULL,
    note       text        NOT NULL CHECK (char_length(note) <= 500),
    turn_id    uuid        NOT NULL REFERENCES orchestrator_turns (id),
    state      text        NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'fired', 'dropped')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX orchestrator_times_open_idx ON orchestrator_times (at) WHERE state = 'open';
CREATE INDEX orchestrator_times_turn_id_idx ON orchestrator_times (turn_id);

-- Rules of a person on how the orchestrator acts.
CREATE TABLE orchestrator_rules (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    text       text        NOT NULL CHECK (char_length(text) BETWEEN 1 AND 500),
    project_id uuid        REFERENCES projects (id) ON DELETE CASCADE,
    enabled    boolean     NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX orchestrator_rules_project_id_idx ON orchestrator_rules (project_id);

-- The release a check saw last, so it is noted once and again only after its
-- set of open tasks changed.
CREATE TABLE orchestrator_release_marks (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    release    text        NOT NULL,
    open_tasks text        NOT NULL,
    noted      boolean     NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (project_id, release)
);

-- The log names the rule of a proposal about one.
ALTER TABLE orchestrator_log ADD COLUMN rule_id uuid;

-- A session belongs to a task, an initiative, a message, a run of an opinion
-- round or a turn of the orchestrator. Exactly one is set.
ALTER TABLE sessions ADD COLUMN orchestrator_turn_id uuid REFERENCES orchestrator_turns (id);
ALTER TABLE sessions DROP CONSTRAINT sessions_owner_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_owner_check CHECK (
    (task_id IS NOT NULL)::int + (initiative_id IS NOT NULL)::int + (message_id IS NOT NULL)::int
    + (opinion_job_id IS NOT NULL)::int + (orchestrator_turn_id IS NOT NULL)::int = 1
);
CREATE INDEX sessions_orchestrator_turn_id_idx ON sessions (orchestrator_turn_id);
CREATE UNIQUE INDEX sessions_alive_orchestrator_turn_idx ON sessions (orchestrator_turn_id, step_key) WHERE NOT ended;

-- Nothing sorts a message any more. The table stays: the runs and the usage of
-- old sortings hang on it.
UPDATE messages SET state = 'failed', failure_detail = 'The upgrade ended the sorting of messages.', updated_at = now()
WHERE state IN ('pending', 'running');

-- +goose Down
DELETE FROM usage_events WHERE run_id IN (
    SELECT r.id FROM runs r JOIN sessions s ON s.id = r.session_id WHERE s.orchestrator_turn_id IS NOT NULL);
UPDATE orchestrator_turns SET run_id = NULL;
DELETE FROM runs WHERE session_id IN (SELECT id FROM sessions WHERE orchestrator_turn_id IS NOT NULL);
DELETE FROM sessions WHERE orchestrator_turn_id IS NOT NULL;
ALTER TABLE sessions DROP CONSTRAINT sessions_owner_check;
ALTER TABLE sessions DROP COLUMN orchestrator_turn_id;
ALTER TABLE sessions ADD CONSTRAINT sessions_owner_check CHECK (
    (task_id IS NOT NULL)::int + (initiative_id IS NOT NULL)::int + (message_id IS NOT NULL)::int
    + (opinion_job_id IS NOT NULL)::int = 1
);
ALTER TABLE orchestrator_log DROP COLUMN rule_id;
DROP TABLE orchestrator_release_marks;
DROP TABLE orchestrator_rules;
DROP TABLE orchestrator_times;
DROP TABLE orchestrator_question_effects;
DROP TABLE orchestrator_questions;
DROP TABLE orchestrator_turn_actions;
DROP TABLE orchestrator_events;
DROP TABLE orchestrator_messages;
DROP TABLE orchestrator_turns;
ALTER TABLE orchestrator
    DROP COLUMN sort_run,
    DROP COLUMN decide_run,
    DROP COLUMN daily_limit_micros;
