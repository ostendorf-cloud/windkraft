-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- How often a check step sent its task back for a conflict with the default
-- branch, and whether the round it started is open. Such a round counts no
-- visit of the steps it repeats.
ALTER TABLE task_step_counters
    ADD COLUMN conflict_returns integer NOT NULL DEFAULT 0 CHECK (conflict_returns >= 0),
    ADD COLUMN conflict_round boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE task_step_counters
    DROP COLUMN conflict_returns,
    DROP COLUMN conflict_round;
