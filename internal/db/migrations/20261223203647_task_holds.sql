-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A hold marks a task that waits in a list on purpose. It stops nothing. The
-- rows stay after the end, because the clock of an item reads them.
CREATE TABLE task_holds (
    id              uuid        PRIMARY KEY DEFAULT uuidv7(),
    task_id         uuid        NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    reason          text        NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 500),
    until_task_id   uuid        REFERENCES tasks (id) ON DELETE SET NULL,
    user_id         uuid        REFERENCES users (id),
    by_orchestrator boolean     NOT NULL DEFAULT false,
    ended_at        timestamptz,
    end_reason      text        CHECK (end_reason IN ('task_done', 'task_canceled', 'ended', 'item_ended', 'passed_on', 'taken_back')),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CHECK ((user_id IS NOT NULL) <> by_orchestrator),
    CHECK ((ended_at IS NULL) = (end_reason IS NULL))
);

CREATE UNIQUE INDEX task_holds_open_idx ON task_holds (task_id) WHERE ended_at IS NULL;
CREATE INDEX task_holds_task_id_idx ON task_holds (task_id);
CREATE INDEX task_holds_until_task_id_idx ON task_holds (until_task_id);
CREATE INDEX task_holds_open_until_idx ON task_holds (until_task_id) WHERE ended_at IS NULL;
CREATE INDEX task_holds_user_id_idx ON task_holds (user_id);

-- When an item of the orchestrator goes to a person for a missing reaction.
ALTER TABLE orchestrator
    ADD COLUMN no_reaction_minutes integer NOT NULL DEFAULT 60 CHECK (no_reaction_minutes BETWEEN 5 AND 10080),
    ADD COLUMN failed_turns integer NOT NULL DEFAULT 0 CHECK (failed_turns >= 0),
    ADD COLUMN not_reacting_since timestamptz,
    ADD COLUMN not_reacting_cause text CHECK (not_reacting_cause IN ('failed_turns', 'no_call', 'daily_limit')),
    ADD CONSTRAINT orchestrator_not_reacting_check CHECK ((not_reacting_since IS NULL) = (not_reacting_cause IS NULL));

ALTER TABLE tasks
    DROP CONSTRAINT tasks_person_reason_check,
    ADD CONSTRAINT tasks_person_reason_check
        CHECK (person_reason IN ('passed_on', 'action', 'person_only', 'limit', 'authority', 'no_reaction', 'orchestrator_limit')),
    -- The start of the clock of an item that went to a person without a reaction.
    ADD COLUMN no_reaction_since timestamptz;

-- Who a runner that is not ready waits with. Null while it is ready.
ALTER TABLE runners ADD COLUMN not_ready_audience text CHECK (not_ready_audience IN ('person', 'orchestrator'));
UPDATE runners SET not_ready_audience = 'person' WHERE not_ready_since IS NOT NULL;

ALTER TABLE notifications
    ADD COLUMN orchestrator jsonb,
    DROP CONSTRAINT notifications_reason_check,
    DROP CONSTRAINT notifications_subject_check;
ALTER TABLE notifications
    ADD CONSTRAINT notifications_reason_check
        CHECK (reason IN ('human_step', 'needs_attention', 'login', 'host_key', 'network', 'disk', 'preflight', 'secret_caught', 'default_branch_red', 'proposal', 'orchestrator_not_reacting')),
    ADD CONSTRAINT notifications_subject_check CHECK (
        CASE WHEN kind = 'runner_not_ready'
             THEN runner_id IS NOT NULL AND task_id IS NULL AND project_id IS NULL AND task_number IS NULL
             WHEN reason IN ('secret_caught', 'proposal')
             THEN runner_id IS NULL AND num_nulls(task_id, project_id, task_number) IN (0, 3)
             WHEN reason = 'orchestrator_not_reacting'
             THEN runner_id IS NULL AND num_nulls(task_id, project_id, task_number) = 3
             ELSE runner_id IS NULL AND task_id IS NOT NULL AND project_id IS NOT NULL AND task_number IS NOT NULL
        END);

-- +goose Down
DELETE FROM notifications WHERE reason = 'orchestrator_not_reacting';
ALTER TABLE notifications
    DROP COLUMN orchestrator,
    DROP CONSTRAINT notifications_reason_check,
    DROP CONSTRAINT notifications_subject_check;
ALTER TABLE notifications
    ADD CONSTRAINT notifications_reason_check
        CHECK (reason IN ('human_step', 'needs_attention', 'login', 'host_key', 'network', 'disk', 'preflight', 'secret_caught', 'default_branch_red', 'proposal')),
    ADD CONSTRAINT notifications_subject_check CHECK (
        CASE WHEN kind = 'runner_not_ready'
             THEN runner_id IS NOT NULL AND task_id IS NULL AND project_id IS NULL AND task_number IS NULL
             WHEN reason IN ('secret_caught', 'proposal')
             THEN runner_id IS NULL AND num_nulls(task_id, project_id, task_number) IN (0, 3)
             ELSE runner_id IS NULL AND task_id IS NOT NULL AND project_id IS NOT NULL AND task_number IS NOT NULL
        END);

ALTER TABLE runners DROP COLUMN not_ready_audience;

UPDATE tasks SET person_reason = NULL WHERE person_reason IN ('no_reaction', 'orchestrator_limit');
ALTER TABLE tasks
    DROP COLUMN no_reaction_since,
    DROP CONSTRAINT tasks_person_reason_check,
    ADD CONSTRAINT tasks_person_reason_check
        CHECK (person_reason IN ('passed_on', 'action', 'person_only', 'limit', 'authority'));

ALTER TABLE orchestrator
    DROP CONSTRAINT orchestrator_not_reacting_check,
    DROP COLUMN no_reaction_minutes,
    DROP COLUMN failed_turns,
    DROP COLUMN not_reacting_since,
    DROP COLUMN not_reacting_cause;

DROP TABLE task_holds;
