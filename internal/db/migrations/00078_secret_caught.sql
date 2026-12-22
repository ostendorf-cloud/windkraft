-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A runner that catches a secret tells the owner. A run of a chat or of the
-- sorting has no task, so a notification of this reason may have none.
ALTER TABLE notifications
    ADD COLUMN secret jsonb,
    DROP CONSTRAINT notifications_reason_check,
    DROP CONSTRAINT notifications_subject_check;

ALTER TABLE notifications
    ADD CONSTRAINT notifications_reason_check
        CHECK (reason IN ('human_step', 'needs_attention', 'login', 'host_key', 'network', 'disk', 'preflight', 'secret_caught')) NOT VALID,
    ADD CONSTRAINT notifications_subject_check CHECK (
        CASE WHEN kind = 'runner_not_ready'
             THEN runner_id IS NOT NULL AND task_id IS NULL AND project_id IS NULL AND task_number IS NULL
             WHEN reason = 'secret_caught'
             THEN runner_id IS NULL AND num_nulls(task_id, project_id, task_number) IN (0, 3)
             ELSE runner_id IS NULL AND task_id IS NOT NULL AND project_id IS NOT NULL AND task_number IS NOT NULL
        END) NOT VALID,
    ADD CONSTRAINT notifications_secret_check CHECK (
        (reason IS NOT DISTINCT FROM 'secret_caught') = (secret IS NOT NULL)
    ) NOT VALID;

ALTER TABLE notifications VALIDATE CONSTRAINT notifications_reason_check;
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_subject_check;
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_secret_check;

-- +goose Down
DELETE FROM notifications WHERE reason = 'secret_caught';

ALTER TABLE notifications
    DROP CONSTRAINT notifications_secret_check,
    DROP CONSTRAINT notifications_subject_check,
    DROP CONSTRAINT notifications_reason_check,
    DROP COLUMN secret,
    ADD CONSTRAINT notifications_reason_check
        CHECK (reason IN ('human_step', 'needs_attention', 'login', 'host_key', 'network', 'disk', 'preflight')),
    ADD CONSTRAINT notifications_subject_check CHECK (
        CASE WHEN kind = 'runner_not_ready'
             THEN runner_id IS NOT NULL AND task_id IS NULL AND project_id IS NULL AND task_number IS NULL
             ELSE runner_id IS NULL AND task_id IS NOT NULL AND project_id IS NOT NULL AND task_number IS NOT NULL
        END);
