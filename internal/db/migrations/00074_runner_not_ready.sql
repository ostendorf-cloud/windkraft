-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A runner whose host cannot prepare runs gets none until it reports that its
-- own check passed. The repository and the push say what that check repeats.
ALTER TABLE runners
    ADD COLUMN not_ready_cause text CHECK (not_ready_cause IN ('login', 'host_key', 'network', 'disk', 'preflight')),
    ADD COLUMN not_ready_reason text,
    ADD COLUMN not_ready_since timestamptz,
    ADD COLUMN not_ready_repository_url text,
    ADD COLUMN not_ready_push boolean;

CREATE OR REPLACE VIEW runners_public AS
SELECT id, name, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access,
       refused_reason, refused_until, not_ready_cause, not_ready_reason, not_ready_since
FROM runners
WHERE deleted_at IS NULL;

-- A notification about a runner has no task. Its title is the name of the
-- runner and its reason the cause.
ALTER TABLE notifications
    ALTER COLUMN task_id DROP NOT NULL,
    ALTER COLUMN project_id DROP NOT NULL,
    ALTER COLUMN task_number DROP NOT NULL,
    ADD COLUMN runner_id uuid REFERENCES runners (id) ON DELETE CASCADE,
    DROP CONSTRAINT notifications_kind_check,
    DROP CONSTRAINT notifications_reason_check;

ALTER TABLE notifications
    ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('needs_person', 'done', 'runner_not_ready')) NOT VALID,
    ADD CONSTRAINT notifications_reason_check
        CHECK (reason IN ('human_step', 'needs_attention', 'login', 'host_key', 'network', 'disk', 'preflight')) NOT VALID,
    ADD CONSTRAINT notifications_subject_check CHECK (
        CASE WHEN kind = 'runner_not_ready'
             THEN runner_id IS NOT NULL AND task_id IS NULL AND project_id IS NULL AND task_number IS NULL
             ELSE runner_id IS NULL AND task_id IS NOT NULL AND project_id IS NOT NULL AND task_number IS NOT NULL
        END) NOT VALID;

ALTER TABLE notifications VALIDATE CONSTRAINT notifications_kind_check;
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_reason_check;
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_subject_check;

CREATE INDEX notifications_runner_id_idx ON notifications (runner_id);

-- +goose Down
DROP INDEX notifications_runner_id_idx;

DELETE FROM notifications WHERE kind = 'runner_not_ready';

ALTER TABLE notifications
    DROP CONSTRAINT notifications_subject_check,
    DROP CONSTRAINT notifications_kind_check,
    DROP CONSTRAINT notifications_reason_check,
    DROP COLUMN runner_id,
    ALTER COLUMN task_id SET NOT NULL,
    ALTER COLUMN project_id SET NOT NULL,
    ALTER COLUMN task_number SET NOT NULL,
    ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('needs_person', 'done')),
    ADD CONSTRAINT notifications_reason_check CHECK (reason IN ('human_step', 'needs_attention'));

-- A view cannot lose columns, so it is created again.
DROP VIEW runners_public;
CREATE VIEW runners_public AS
SELECT id, name, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access,
       refused_reason, refused_until
FROM runners
WHERE deleted_at IS NULL;

ALTER TABLE runners
    DROP COLUMN not_ready_cause,
    DROP COLUMN not_ready_reason,
    DROP COLUMN not_ready_since,
    DROP COLUMN not_ready_repository_url,
    DROP COLUMN not_ready_push;
