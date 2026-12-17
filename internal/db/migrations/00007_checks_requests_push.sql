-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A check step the server sent to a runner and waits for.
CREATE TABLE checks (
    id              uuid        PRIMARY KEY DEFAULT uuidv7(),
    task_id         uuid        NOT NULL REFERENCES tasks (id),
    runner_id       uuid        NOT NULL REFERENCES runners (id),
    step_key        text        NOT NULL,
    action          text        NOT NULL CHECK (action IN ('wait_for_ci', 'merge_pull_request', 'wait_for_merge')),
    state           text        NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'finished', 'canceled')),
    timeout_seconds integer     NOT NULL CHECK (timeout_seconds > 0),
    outcome         text        CHECK (outcome IN ('ok', 'failed', 'timeout', 'error')),
    detail          text,
    finished_at     timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CHECK ((state = 'finished') = (outcome IS NOT NULL AND finished_at IS NOT NULL))
);

CREATE INDEX checks_task_id_idx ON checks (task_id);
CREATE INDEX checks_runner_id_idx ON checks (runner_id);
CREATE INDEX checks_pending_idx ON checks (runner_id) WHERE state = 'pending';
-- A task has at most one check in flight.
CREATE UNIQUE INDEX checks_one_pending_idx ON checks (task_id) WHERE state = 'pending';

-- What a human step asks of a person. The ID is new every time the task
-- enters the step.
CREATE TABLE human_requests (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    task_id     uuid        NOT NULL REFERENCES tasks (id),
    step_key    text        NOT NULL,
    kind        text        NOT NULL CHECK (kind IN ('approval', 'answers', 'action')),
    instruction text,
    outcomes    text[]      NOT NULL,
    -- A request is open until it is closed: answered by a person, or canceled
    -- when the task left the step.
    closed_at   timestamptz,
    resolution  text        CHECK (resolution IN ('answered', 'canceled')),
    outcome     text,
    answered_by_user_id uuid REFERENCES users (id),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CHECK ((closed_at IS NOT NULL) = (resolution IS NOT NULL)),
    CHECK ((answered_by_user_id IS NOT NULL) = (resolution IS NOT DISTINCT FROM 'answered'))
);

CREATE INDEX human_requests_task_id_idx ON human_requests (task_id);
CREATE INDEX human_requests_answered_by_user_id_idx ON human_requests (answered_by_user_id);
CREATE UNIQUE INDEX human_requests_open_idx ON human_requests (task_id) WHERE closed_at IS NULL;

CREATE TABLE human_request_questions (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    request_id  uuid        NOT NULL REFERENCES human_requests (id) ON DELETE CASCADE,
    question_id text        NOT NULL CHECK (question_id ~ '^[A-Za-z0-9_-]{1,40}$'),
    position    integer     NOT NULL CHECK (position >= 0),
    title       text        NOT NULL CHECK (char_length(title) <= 200),
    body        text        NOT NULL CHECK (char_length(body) <= 4000),
    recommended text        CHECK (char_length(recommended) <= 4000),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (request_id, question_id),
    UNIQUE (request_id, position)
);

CREATE TABLE push_subscriptions (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    endpoint   text        NOT NULL UNIQUE CHECK (endpoint LIKE 'https://%' AND char_length(endpoint) <= 2000),
    p256dh     text        NOT NULL CHECK (char_length(p256dh) <= 200),
    auth       text        NOT NULL CHECK (char_length(auth) <= 200),
    locale     text        NOT NULL CHECK (char_length(locale) <= 35),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX push_subscriptions_user_id_idx ON push_subscriptions (user_id);
