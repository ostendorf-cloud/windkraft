-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- When the weekly review of the usage was switched on, null while it is off,
-- and what the review runs on, null for the default of the installation.
ALTER TABLE settings
    ADD COLUMN usage_review_since timestamptz,
    ADD COLUMN usage_review_run jsonb;

-- One review of the usage: the numbers of a range, one short run that names the
-- wastes, and its report.
CREATE TABLE usage_reviews (
    id                   uuid        PRIMARY KEY DEFAULT uuidv7(),
    state                text        NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'running', 'done', 'failed')),
    requested_by_user_id uuid        REFERENCES users (id),
    -- The due time of a weekly review. It is unique, so a week has one.
    scheduled_for        timestamptz UNIQUE,
    range_start          timestamptz NOT NULL,
    range_end            timestamptz NOT NULL,
    -- The input of the run, computed once when the review first gets a slot.
    numbers              jsonb,
    comment              text,
    -- The latest run. Null while the review waits for its first one.
    run_id               uuid        REFERENCES runs (id),
    attempts             integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    -- The runs in a row that ended because the runner shut down or restarted.
    interruptions        integer     NOT NULL DEFAULT 0 CHECK (interruptions >= 0),
    -- Since when the review waits for an account.
    waiting_since        timestamptz NOT NULL DEFAULT now(),
    failure_detail       text        CHECK (char_length(failure_detail) <= 4000),
    finished_at          timestamptz,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT usage_reviews_origin_check CHECK ((requested_by_user_id IS NOT NULL)::int + (scheduled_for IS NOT NULL)::int = 1),
    CONSTRAINT usage_reviews_range_check CHECK (range_start < range_end)
);

CREATE INDEX usage_reviews_requested_by_user_id_idx ON usage_reviews (requested_by_user_id);
CREATE INDEX usage_reviews_run_id_idx ON usage_reviews (run_id);
-- At most one review of the installation waits or runs.
CREATE UNIQUE INDEX usage_reviews_open_idx ON usage_reviews ((true)) WHERE state IN ('waiting', 'running');

-- One waste a review named, with its proposal.
CREATE TABLE usage_review_findings (
    id             uuid        PRIMARY KEY DEFAULT uuidv7(),
    review_id      uuid        NOT NULL REFERENCES usage_reviews (id) ON DELETE CASCADE,
    number         integer     NOT NULL CHECK (number BETWEEN 1 AND 5),
    -- The ids of rows of the input. The first one is the main one.
    refs           text[]      NOT NULL CHECK (cardinality(refs) BETWEEN 1 AND 5),
    title          text        NOT NULL CHECK (char_length(title) <= 200),
    cause          text        NOT NULL CHECK (char_length(cause) <= 1000),
    proposal_kind  text        NOT NULL CHECK (proposal_kind IN ('skill_rule', 'skip_step', 'model', 'check', 'other')),
    proposal_title text        NOT NULL CHECK (char_length(proposal_title) <= 200),
    proposal_text  text        NOT NULL CHECK (char_length(proposal_text) <= 2000),
    -- The task a person made of the proposal.
    task_id        uuid        REFERENCES tasks (id) ON DELETE SET NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT usage_review_findings_key UNIQUE (review_id, number)
);

CREATE INDEX usage_review_findings_task_id_idx ON usage_review_findings (task_id);

-- A session belongs to a task, an initiative, a message, a run of an opinion
-- round, a turn of the orchestrator or a usage review. Exactly one is set.
ALTER TABLE sessions ADD COLUMN usage_review_id uuid REFERENCES usage_reviews (id);
ALTER TABLE sessions DROP CONSTRAINT sessions_owner_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_owner_check CHECK (
    (task_id IS NOT NULL)::int + (initiative_id IS NOT NULL)::int + (message_id IS NOT NULL)::int
    + (opinion_job_id IS NOT NULL)::int + (orchestrator_turn_id IS NOT NULL)::int
    + (usage_review_id IS NOT NULL)::int = 1
) NOT VALID;
ALTER TABLE sessions VALIDATE CONSTRAINT sessions_owner_check;
CREATE INDEX sessions_usage_review_id_idx ON sessions (usage_review_id);
CREATE UNIQUE INDEX sessions_alive_usage_review_idx ON sessions (usage_review_id, step_key) WHERE NOT ended;

-- A message about a finished review is about no task and no runner.
ALTER TABLE notifications
    DROP CONSTRAINT notifications_kind_check,
    DROP CONSTRAINT notifications_subject_check;
ALTER TABLE notifications
    ADD CONSTRAINT notifications_kind_check
        CHECK (kind IN ('needs_person', 'done', 'runner_not_ready', 'usage_review')) NOT VALID,
    ADD CONSTRAINT notifications_subject_check CHECK (
        CASE WHEN kind = 'runner_not_ready'
             THEN runner_id IS NOT NULL AND task_id IS NULL AND project_id IS NULL AND task_number IS NULL
             WHEN kind = 'usage_review'
             THEN runner_id IS NULL AND num_nulls(task_id, project_id, task_number) = 3
             WHEN reason IN ('secret_caught', 'proposal')
             THEN runner_id IS NULL AND num_nulls(task_id, project_id, task_number) IN (0, 3)
             WHEN reason = 'orchestrator_not_reacting'
             THEN runner_id IS NULL AND num_nulls(task_id, project_id, task_number) = 3
             ELSE runner_id IS NULL AND task_id IS NOT NULL AND project_id IS NOT NULL AND task_number IS NOT NULL
        END) NOT VALID;
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_kind_check;
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_subject_check;

-- +goose Down
DELETE FROM notifications WHERE kind = 'usage_review';
ALTER TABLE notifications
    DROP CONSTRAINT notifications_kind_check,
    DROP CONSTRAINT notifications_subject_check;
ALTER TABLE notifications
    ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('needs_person', 'done', 'runner_not_ready')),
    ADD CONSTRAINT notifications_subject_check CHECK (
        CASE WHEN kind = 'runner_not_ready'
             THEN runner_id IS NOT NULL AND task_id IS NULL AND project_id IS NULL AND task_number IS NULL
             WHEN reason IN ('secret_caught', 'proposal')
             THEN runner_id IS NULL AND num_nulls(task_id, project_id, task_number) IN (0, 3)
             WHEN reason = 'orchestrator_not_reacting'
             THEN runner_id IS NULL AND num_nulls(task_id, project_id, task_number) = 3
             ELSE runner_id IS NULL AND task_id IS NOT NULL AND project_id IS NOT NULL AND task_number IS NOT NULL
        END);

-- The sessions of the reviews go with their runs and what those left: without a
-- review they have no owner.
UPDATE usage_reviews SET run_id = NULL;
DELETE FROM caught_secrets WHERE run_id IN (
    SELECT r.id FROM runs r JOIN sessions s ON s.id = r.session_id WHERE s.usage_review_id IS NOT NULL);
DELETE FROM usage_events WHERE run_id IN (
    SELECT r.id FROM runs r JOIN sessions s ON s.id = r.session_id WHERE s.usage_review_id IS NOT NULL);
DELETE FROM runs WHERE session_id IN (SELECT id FROM sessions WHERE usage_review_id IS NOT NULL);
DELETE FROM sessions WHERE usage_review_id IS NOT NULL;
ALTER TABLE sessions DROP CONSTRAINT sessions_owner_check;
ALTER TABLE sessions DROP COLUMN usage_review_id;
ALTER TABLE sessions ADD CONSTRAINT sessions_owner_check CHECK (
    (task_id IS NOT NULL)::int + (initiative_id IS NOT NULL)::int + (message_id IS NOT NULL)::int
    + (opinion_job_id IS NOT NULL)::int + (orchestrator_turn_id IS NOT NULL)::int = 1
);
DROP TABLE usage_review_findings;
DROP TABLE usage_reviews;
ALTER TABLE settings
    DROP COLUMN usage_review_since,
    DROP COLUMN usage_review_run;
