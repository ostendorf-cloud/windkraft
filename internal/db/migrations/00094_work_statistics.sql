-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Why an agent step sent a task back, as its result said it.
ALTER TABLE comments ADD COLUMN return_reason text
    CHECK (return_reason IS NULL OR (kind = 'result' AND return_reason IN ('finding', 'conflict')));
-- Why a person canceled or rejected a task.
ALTER TABLE tasks ADD COLUMN cancel_reason text
    CHECK (cancel_reason IS NULL OR (state = 'canceled' AND cancel_reason IN ('duplicate', 'not_wanted')));

-- The statistics read the results and the finished checks of a period.
CREATE INDEX comments_result_created_at_idx ON comments (created_at) WHERE kind = 'result';
CREATE INDEX checks_finished_at_idx ON checks (finished_at) WHERE state = 'finished';

-- A task that was closed as a duplicate before says so too.
UPDATE tasks t SET cancel_reason = 'duplicate'
FROM task_reports r
WHERE r.reporter_id = t.id AND r.duplicate AND t.state = 'canceled';

-- +goose Down
DROP INDEX checks_finished_at_idx;
DROP INDEX comments_result_created_at_idx;
ALTER TABLE tasks DROP COLUMN cancel_reason;
ALTER TABLE comments DROP COLUMN return_reason;
