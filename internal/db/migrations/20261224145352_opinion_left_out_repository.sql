-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A model of a round is also left out when no runner with an account for it may work
-- on the repository of the project.
ALTER TABLE opinion_jobs DROP CONSTRAINT opinion_jobs_left_out_check;
ALTER TABLE opinion_jobs
    ADD CONSTRAINT opinion_jobs_left_out_check
        CHECK (left_out IN ('limit', 'no_account', 'no_runner', 'runner_paused', 'failed', 'stopped', 'repository_not_allowed')) NOT VALID;
ALTER TABLE opinion_jobs VALIDATE CONSTRAINT opinion_jobs_left_out_check;

-- +goose Down
UPDATE opinion_jobs SET left_out = 'no_account' WHERE left_out = 'repository_not_allowed';

ALTER TABLE opinion_jobs
    DROP CONSTRAINT opinion_jobs_left_out_check,
    ADD CONSTRAINT opinion_jobs_left_out_check
        CHECK (left_out IN ('limit', 'no_account', 'no_runner', 'runner_paused', 'failed', 'stopped'));
