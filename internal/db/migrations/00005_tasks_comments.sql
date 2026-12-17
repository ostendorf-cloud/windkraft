-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The short number of a task for people, one sequence for the instance.
CREATE SEQUENCE task_numbers AS bigint;

CREATE TABLE tasks (
    id                  uuid        PRIMARY KEY DEFAULT uuidv7(),
    number              bigint      NOT NULL UNIQUE DEFAULT nextval('task_numbers'),
    project_id          uuid        NOT NULL REFERENCES projects (id),
    title               text        NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    description         text        NOT NULL DEFAULT '' CHECK (char_length(description) <= 100000),
    priority            text        NOT NULL DEFAULT 'normal' CHECK (priority IN ('urgent', 'high', 'normal', 'low')),
    state               text        NOT NULL CHECK (state IN ('backlog', 'new', 'active', 'needs_attention', 'done', 'canceled')),
    step_key            text,
    step_status         text        CHECK (step_status IN ('waiting', 'running', 'waiting_for_person', 'checking')),
    step_entered_at     timestamptz,
    entry_step_key      text,
    pull_request_url    text,
    attention_reason    text        CHECK (attention_reason IN ('run_failed', 'visit_limit', 'step_missing', 'stopped', 'runner_lost', 'check_timeout', 'check_error')),
    attention_detail    text,
    runner_id           uuid        REFERENCES runners (id),
    created_by          text        NOT NULL CHECK (created_by IN ('user', 'agent')),
    -- The person who created the task, when created_by is user.
    created_by_user_id  uuid        REFERENCES users (id),
    parent_task_id      uuid        REFERENCES tasks (id),
    suggestion_target   text        CHECK (suggestion_target IN ('tool', 'prompt', 'skill')),
    -- What defer remembers, and activate restores.
    deferred_state      text        CHECK (deferred_state IN ('new', 'active', 'needs_attention')),
    deferred_step_key   text,
    deferred_step_status text       CHECK (deferred_step_status IN ('waiting', 'running', 'waiting_for_person', 'checking')),
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX tasks_project_id_idx ON tasks (project_id);
CREATE INDEX tasks_runner_id_idx ON tasks (runner_id);
CREATE INDEX tasks_created_by_user_id_idx ON tasks (created_by_user_id);
CREATE INDEX tasks_parent_task_id_idx ON tasks (parent_task_id);
CREATE INDEX tasks_state_idx ON tasks (state, updated_at DESC, id);

-- How often a task entered a step, and how often a run of it failed.
CREATE TABLE task_step_counters (
    task_id    uuid        NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    step_key   text        NOT NULL,
    visits     integer     NOT NULL DEFAULT 0 CHECK (visits >= 0),
    failures   integer     NOT NULL DEFAULT 0 CHECK (failures >= 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (task_id, step_key)
);

CREATE TABLE comments (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    task_id    uuid        NOT NULL REFERENCES tasks (id),
    kind       text        NOT NULL CHECK (kind IN ('comment', 'result', 'response', 'system')),
    -- The person, for comment and response.
    user_id    uuid        REFERENCES users (id),
    step_key   text,
    step_name  text,
    outcome    text,
    -- The foreign key to runs follows in a later migration of this series.
    run_id     uuid,
    body       text        NOT NULL CHECK (char_length(body) <= 100000),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX comments_task_id_created_at_idx ON comments (task_id, created_at, id);
CREATE INDEX comments_user_id_idx ON comments (user_id);
CREATE INDEX comments_run_id_idx ON comments (run_id);
