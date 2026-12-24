-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A run of a round that waited for a paused runner is left out with its own reason.
ALTER TABLE opinion_jobs DROP CONSTRAINT opinion_jobs_left_out_check;
ALTER TABLE opinion_jobs
    ADD CONSTRAINT opinion_jobs_left_out_check
        CHECK (left_out IN ('limit', 'no_account', 'no_runner', 'runner_paused', 'failed', 'stopped')) NOT VALID;
ALTER TABLE opinion_jobs VALIDATE CONSTRAINT opinion_jobs_left_out_check;

-- +goose Down
UPDATE opinion_jobs SET left_out = 'no_runner' WHERE left_out = 'runner_paused';

ALTER TABLE opinion_jobs
    DROP CONSTRAINT opinion_jobs_left_out_check,
    ADD CONSTRAINT opinion_jobs_left_out_check
        CHECK (left_out IN ('limit', 'no_account', 'no_runner', 'failed', 'stopped'));
