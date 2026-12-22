-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- How many runs of a step in a row ended because the runner shut down,
-- restarted or was lost. It counts apart from the failures.
ALTER TABLE task_step_counters
    ADD COLUMN interruptions integer NOT NULL DEFAULT 0 CHECK (interruptions >= 0);

-- +goose Down
ALTER TABLE task_step_counters DROP COLUMN interruptions;
