-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A round also starts by itself for a text a person has to approve. Nobody asks
-- for it, and it holds the hash of the text it started with.
ALTER TABLE opinion_rounds
    ADD COLUMN text_sha256 text,
    DROP CONSTRAINT opinion_rounds_origin_check,
    ADD CONSTRAINT opinion_rounds_origin_check
        CHECK ((requested_by_user_id IS NOT NULL)::int + by_orchestrator::int + (text_sha256 IS NOT NULL)::int = 1) NOT VALID;
ALTER TABLE opinion_rounds VALIDATE CONSTRAINT opinion_rounds_origin_check;

-- Until when the notification is not sent. Null: it is not held.
ALTER TABLE notifications ADD COLUMN held_until timestamptz;

-- +goose Down
-- A round that started by itself has nobody who asked, which the old schema
-- cannot hold. It goes with its jobs, sessions and runs, and with what those
-- runs left.
UPDATE opinion_jobs SET run_id = NULL
WHERE round_id IN (SELECT id FROM opinion_rounds WHERE text_sha256 IS NOT NULL);
DELETE FROM caught_secrets WHERE run_id IN (
    SELECT r.id FROM runs r
    JOIN sessions s ON s.id = r.session_id
    JOIN opinion_jobs j ON j.id = s.opinion_job_id
    JOIN opinion_rounds o ON o.id = j.round_id
    WHERE o.text_sha256 IS NOT NULL);
DELETE FROM usage_events WHERE run_id IN (
    SELECT r.id FROM runs r
    JOIN sessions s ON s.id = r.session_id
    JOIN opinion_jobs j ON j.id = s.opinion_job_id
    JOIN opinion_rounds o ON o.id = j.round_id
    WHERE o.text_sha256 IS NOT NULL);
DELETE FROM runs WHERE session_id IN (
    SELECT s.id FROM sessions s
    JOIN opinion_jobs j ON j.id = s.opinion_job_id
    JOIN opinion_rounds o ON o.id = j.round_id
    WHERE o.text_sha256 IS NOT NULL);
DELETE FROM sessions WHERE opinion_job_id IN (
    SELECT j.id FROM opinion_jobs j JOIN opinion_rounds o ON o.id = j.round_id WHERE o.text_sha256 IS NOT NULL);
DELETE FROM opinion_jobs WHERE round_id IN (SELECT id FROM opinion_rounds WHERE text_sha256 IS NOT NULL);
DELETE FROM opinion_rounds WHERE text_sha256 IS NOT NULL;

ALTER TABLE notifications DROP COLUMN held_until;

ALTER TABLE opinion_rounds
    DROP CONSTRAINT opinion_rounds_origin_check,
    ADD CONSTRAINT opinion_rounds_origin_check
        CHECK ((requested_by_user_id IS NOT NULL)::int + by_orchestrator::int = 1),
    DROP COLUMN text_sha256;
