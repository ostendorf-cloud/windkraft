-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A run that waits for input at start: since when, why, and the last screen of the
-- terminal. The run stays 'running'. The screen is kept after the run goes on or ends.
ALTER TABLE runs ADD COLUMN waiting_since timestamptz;
ALTER TABLE runs ADD COLUMN waiting_reason text CHECK (char_length(waiting_reason) <= 200);
ALTER TABLE runs ADD COLUMN last_screen text CHECK (char_length(last_screen) <= 4096);

-- The step status of a task whose agent step waits for an answer at start.
ALTER TABLE tasks DROP CONSTRAINT tasks_step_status_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_step_status_check
    CHECK (step_status IN ('waiting', 'running', 'waiting_for_person', 'waiting_for_input', 'checking'));
ALTER TABLE tasks DROP CONSTRAINT tasks_deferred_step_status_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_deferred_step_status_check
    CHECK (deferred_step_status IN ('waiting', 'running', 'waiting_for_person', 'waiting_for_input', 'checking'));

-- The inbox lists the tasks that wait on a person and the runs that wait for input.
DROP INDEX tasks_inbox_human_idx;
CREATE INDEX tasks_inbox_human_idx ON tasks (priority_rank, step_entered_at)
    WHERE state = 'active' AND step_status IN ('waiting_for_person', 'waiting_for_input');
