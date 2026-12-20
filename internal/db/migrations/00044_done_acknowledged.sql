-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- When a person marked a finished task as seen in the inbox. NULL means the
-- task still shows in the section "Done" of the inbox.
ALTER TABLE tasks ADD COLUMN done_acknowledged_at timestamptz;

-- The section "Done" lists the finished tasks that nobody marked yet, newest first.
CREATE INDEX tasks_done_unacknowledged_idx ON tasks (state_changed_at DESC, id DESC)
    WHERE state = 'done' AND done_acknowledged_at IS NULL;
