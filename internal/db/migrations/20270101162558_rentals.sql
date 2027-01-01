-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A server rented from Hetzner Cloud for a few hours. The row stays after the
-- end as the history of what was rented.
CREATE TABLE rentals (
    id            uuid        PRIMARY KEY DEFAULT uuidv7(),
    name          text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 40),
    server_type   text        NOT NULL CHECK (char_length(server_type) BETWEEN 1 AND 60),
    location      text        NOT NULL CHECK (char_length(location) BETWEEN 1 AND 60),
    hours         integer     NOT NULL CHECK (hours BETWEEN 1 AND 48),
    priority      integer     NOT NULL CHECK (priority BETWEEN -100 AND 100),
    -- The slots the command line tool sets once the sign-in of an account works.
    slots         jsonb       NOT NULL,
    state         text        NOT NULL DEFAULT 'preparing' CHECK (state IN ('preparing', 'active', 'ending', 'ended')),
    stop_runs     boolean     NOT NULL DEFAULT false,
    host_id       uuid        REFERENCES hosts (id) ON DELETE SET NULL,
    created_by    uuid        REFERENCES users (id) ON DELETE SET NULL,
    -- Gross, for the server and its primary IPv4 address together.
    price_hourly  numeric     NOT NULL CHECK (price_hourly >= 0),
    price_monthly numeric     NOT NULL CHECK (price_monthly >= 0),
    currency      text        NOT NULL CHECK (char_length(currency) BETWEEN 1 AND 10),
    firewall_id   bigint,
    server_id     bigint,
    -- The volumes and primary IPs that were attached to the server, kept because
    -- nothing names them any more once the server is deleted.
    resource_ids  jsonb       NOT NULL DEFAULT '{}',
    ends_at       timestamptz,
    server_created_at          timestamptz,
    server_deleted_at          timestamptz,
    -- Set before the firewall is deleted. A firewall that is missing without it
    -- says that the token sees another project.
    firewall_delete_started_at timestamptz,
    -- What the last message said and when it went out.
    message_reason             text CHECK (message_reason IN ('unsaved_work', 'unreachable', 'cleanup_failed', 'ended')),
    message_sent_at            timestamptz,
    ended_at                   timestamptz,
    waiting_for                text,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CHECK ((state = 'ended') = (ended_at IS NOT NULL))
);

CREATE UNIQUE INDEX rentals_live_name_idx ON rentals (name) WHERE state <> 'ended';
CREATE INDEX rentals_host_id_idx ON rentals (host_id);
CREATE INDEX rentals_created_by_idx ON rentals (created_by);

-- The message about a rental names no runner, task or project.
ALTER TABLE notifications
    DROP CONSTRAINT notifications_reason_check,
    DROP CONSTRAINT notifications_kind_check,
    DROP CONSTRAINT notifications_subject_check;
ALTER TABLE notifications
    ADD CONSTRAINT notifications_reason_check
        CHECK (reason IN ('human_step', 'needs_attention', 'login', 'host_key', 'network', 'disk', 'preflight', 'secret_caught', 'default_branch_red', 'proposal', 'orchestrator_not_reacting',
            'unsaved_work', 'unreachable', 'cleanup_failed', 'ended')) NOT VALID,
    ADD CONSTRAINT notifications_kind_check
        CHECK (kind IN ('needs_person', 'done', 'runner_not_ready', 'usage_review', 'runner_disconnected', 'rental')) NOT VALID,
    ADD CONSTRAINT notifications_subject_check CHECK (
        CASE WHEN kind IN ('runner_not_ready', 'runner_disconnected')
             THEN runner_id IS NOT NULL AND task_id IS NULL AND project_id IS NULL AND task_number IS NULL
             WHEN kind IN ('usage_review', 'rental')
             THEN runner_id IS NULL AND num_nulls(task_id, project_id, task_number) = 3
             WHEN reason IN ('secret_caught', 'proposal')
             THEN runner_id IS NULL AND num_nulls(task_id, project_id, task_number) IN (0, 3)
             WHEN reason = 'orchestrator_not_reacting'
             THEN runner_id IS NULL AND num_nulls(task_id, project_id, task_number) = 3
             ELSE runner_id IS NULL AND task_id IS NOT NULL AND project_id IS NOT NULL AND task_number IS NOT NULL
        END) NOT VALID;
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_reason_check;
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_kind_check;
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_subject_check;

-- +goose Down
DELETE FROM notifications WHERE kind = 'rental';
ALTER TABLE notifications
    DROP CONSTRAINT notifications_reason_check,
    DROP CONSTRAINT notifications_kind_check,
    DROP CONSTRAINT notifications_subject_check;
ALTER TABLE notifications
    ADD CONSTRAINT notifications_reason_check
        CHECK (reason IN ('human_step', 'needs_attention', 'login', 'host_key', 'network', 'disk', 'preflight', 'secret_caught', 'default_branch_red', 'proposal', 'orchestrator_not_reacting')) NOT VALID,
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
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_reason_check;
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_kind_check;
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_subject_check;
DROP TABLE rentals;
