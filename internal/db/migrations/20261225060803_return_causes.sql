-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- What a task needs to count its returns: the returns without visits for an
-- outdated approval and for a change that stayed the same, next to those for a
-- conflict, a return of the step that is not counted yet, and what a judging
-- step last reviewed without a finding.
ALTER TABLE task_step_counters
    ADD COLUMN outdated_returns integer NOT NULL DEFAULT 0 CHECK (outdated_returns >= 0),
    ADD COLUMN unchanged_returns integer NOT NULL DEFAULT 0 CHECK (unchanged_returns >= 0),
    ADD COLUMN return_open boolean NOT NULL DEFAULT false,
    ADD COLUMN reviewed_commit text CHECK (reviewed_commit ~ '^([0-9a-f]{40}|[0-9a-f]{64})$'),
    ADD COLUMN reviewed_change text;

-- +goose Down
ALTER TABLE task_step_counters
    DROP COLUMN outdated_returns,
    DROP COLUMN unchanged_returns,
    DROP COLUMN return_open,
    DROP COLUMN reviewed_commit,
    DROP COLUMN reviewed_change;
