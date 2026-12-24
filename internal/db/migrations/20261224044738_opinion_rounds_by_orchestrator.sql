-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The orchestrator asks for a round too, and a person can cancel one of it.
ALTER TABLE opinion_rounds
    ADD COLUMN by_orchestrator boolean NOT NULL DEFAULT false,
    ALTER COLUMN requested_by_user_id DROP NOT NULL,
    ADD CONSTRAINT opinion_rounds_origin_check
        CHECK ((requested_by_user_id IS NOT NULL)::int + by_orchestrator::int = 1) NOT VALID;
ALTER TABLE opinion_rounds VALIDATE CONSTRAINT opinion_rounds_origin_check;

ALTER TABLE opinion_rounds
    DROP CONSTRAINT opinion_rounds_state_check,
    ADD CONSTRAINT opinion_rounds_state_check CHECK (state IN ('running', 'done', 'failed', 'canceled')) NOT VALID;
ALTER TABLE opinion_rounds VALIDATE CONSTRAINT opinion_rounds_state_check;

ALTER TABLE opinion_jobs
    DROP CONSTRAINT opinion_jobs_state_check,
    ADD CONSTRAINT opinion_jobs_state_check
        CHECK (state IN ('pending', 'running', 'succeeded', 'failed', 'left_out', 'canceled')) NOT VALID;
ALTER TABLE opinion_jobs VALIDATE CONSTRAINT opinion_jobs_state_check;

-- +goose Down
-- The rounds of the orchestrator go with their jobs, sessions and runs, and with
-- what those runs left: without the column they have no origin.
UPDATE opinion_jobs SET run_id = NULL
WHERE round_id IN (SELECT id FROM opinion_rounds WHERE by_orchestrator);
DELETE FROM caught_secrets WHERE run_id IN (
    SELECT r.id FROM runs r
    JOIN sessions s ON s.id = r.session_id
    JOIN opinion_jobs j ON j.id = s.opinion_job_id
    JOIN opinion_rounds o ON o.id = j.round_id
    WHERE o.by_orchestrator);
DELETE FROM usage_events WHERE run_id IN (
    SELECT r.id FROM runs r
    JOIN sessions s ON s.id = r.session_id
    JOIN opinion_jobs j ON j.id = s.opinion_job_id
    JOIN opinion_rounds o ON o.id = j.round_id
    WHERE o.by_orchestrator);
DELETE FROM runs WHERE session_id IN (
    SELECT s.id FROM sessions s
    JOIN opinion_jobs j ON j.id = s.opinion_job_id
    JOIN opinion_rounds o ON o.id = j.round_id
    WHERE o.by_orchestrator);
DELETE FROM sessions WHERE opinion_job_id IN (
    SELECT j.id FROM opinion_jobs j JOIN opinion_rounds o ON o.id = j.round_id WHERE o.by_orchestrator);
DELETE FROM opinion_jobs WHERE round_id IN (SELECT id FROM opinion_rounds WHERE by_orchestrator);
DELETE FROM opinion_rounds WHERE by_orchestrator;

UPDATE opinion_jobs SET state = 'failed' WHERE state = 'canceled';
ALTER TABLE opinion_jobs
    DROP CONSTRAINT opinion_jobs_state_check,
    ADD CONSTRAINT opinion_jobs_state_check
        CHECK (state IN ('pending', 'running', 'succeeded', 'failed', 'left_out'));
UPDATE opinion_rounds SET state = 'failed' WHERE state = 'canceled';
ALTER TABLE opinion_rounds
    DROP CONSTRAINT opinion_rounds_state_check,
    ADD CONSTRAINT opinion_rounds_state_check CHECK (state IN ('running', 'done', 'failed')),
    DROP CONSTRAINT opinion_rounds_origin_check,
    ALTER COLUMN requested_by_user_id SET NOT NULL,
    DROP COLUMN by_orchestrator;
