-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The history that later graphs read: how long a task stayed in a state and why
-- it waited, how many slots there were and what the subscriptions had left. A
-- row is written only when a value changes. The history starts with this
-- migration and claims nothing earlier.

-- A stay of a task in one state for one reason. A task that is done or canceled
-- has no open stay.
CREATE TABLE task_stays (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    task_id     uuid        NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    state       text        NOT NULL CHECK (state IN ('backlog', 'new', 'active', 'needs_attention')),
    step_key    text,
    step_status text        CHECK (step_status IN ('waiting', 'running', 'waiting_for_person', 'checking')),
    -- Who must act on a task that needs attention, empty in every other state.
    audience    text        NOT NULL DEFAULT '',
    -- Why a waiting task got no run, empty when the scheduler named no reason.
    reason      text        NOT NULL DEFAULT '',
    started_at  timestamptz NOT NULL,
    ended_at    timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX task_stays_open_idx ON task_stays (task_id) WHERE ended_at IS NULL;
CREATE INDEX task_stays_task_id_idx ON task_stays (task_id);
CREATE INDEX task_stays_ended_at_idx ON task_stays (ended_at) WHERE ended_at IS NOT NULL;

-- The slots of a program on a runner from a moment on. A removed program has a
-- row with 0 slots.
CREATE TABLE runner_slot_changes (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    runner_id  uuid        NOT NULL REFERENCES runners (id) ON DELETE CASCADE,
    agent_type text        NOT NULL,
    slots      integer     NOT NULL CHECK (slots >= 0),
    enabled    boolean     NOT NULL,
    changed_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX runner_slot_changes_current_idx ON runner_slot_changes (runner_id, agent_type, changed_at DESC, id DESC);
CREATE INDEX runner_slot_changes_changed_at_idx ON runner_slot_changes (changed_at);

-- A quota value of an account and how long it held. A time without a row is a
-- time without a known value.
CREATE TABLE provider_limit_readings (
    id                uuid        PRIMARY KEY DEFAULT uuidv7(),
    account_id        uuid        NOT NULL REFERENCES provider_accounts (id) ON DELETE CASCADE,
    "window"          text        NOT NULL,
    left_percent      integer     NOT NULL CHECK (left_percent BETWEEN 0 AND 100),
    resets_at         timestamptz,
    first_observed_at timestamptz NOT NULL,
    last_observed_at  timestamptz NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX provider_limit_readings_current_idx ON provider_limit_readings (account_id, "window", first_observed_at DESC, id DESC);
CREATE INDEX provider_limit_readings_last_observed_at_idx ON provider_limit_readings (last_observed_at);

INSERT INTO task_stays (task_id, state, step_key, step_status, audience, started_at)
SELECT id, state, step_key, step_status,
       CASE WHEN state = 'needs_attention' THEN attention_audience ELSE '' END, now()
FROM tasks
WHERE state NOT IN ('done', 'canceled');
