-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- An enabled runner that stays without a connection is reported once. The state
-- holds the last sight of the runner, when it was reported and who it waits
-- with. It is null while nothing is reported.
ALTER TABLE runners
    ADD COLUMN disconnected_since timestamptz,
    ADD COLUMN disconnected_reported_at timestamptz,
    ADD COLUMN disconnected_audience text CHECK (disconnected_audience IN ('person', 'orchestrator'));

-- The message about such a runner says since when.
ALTER TABLE notifications
    ADD COLUMN since timestamptz,
    DROP CONSTRAINT notifications_kind_check,
    DROP CONSTRAINT notifications_subject_check;
ALTER TABLE notifications
    ADD CONSTRAINT notifications_kind_check
        CHECK (kind IN ('needs_person', 'done', 'runner_not_ready', 'usage_review', 'runner_disconnected')) NOT VALID,
    ADD CONSTRAINT notifications_subject_check CHECK (
        CASE WHEN kind IN ('runner_not_ready', 'runner_disconnected')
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
DELETE FROM notifications WHERE kind = 'runner_disconnected';
ALTER TABLE notifications
    DROP COLUMN since,
    DROP CONSTRAINT notifications_kind_check,
    DROP CONSTRAINT notifications_subject_check;
ALTER TABLE notifications
    ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('needs_person', 'done', 'runner_not_ready', 'usage_review')),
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
        END);

ALTER TABLE runners
    DROP COLUMN disconnected_since,
    DROP COLUMN disconnected_reported_at,
    DROP COLUMN disconnected_audience;
