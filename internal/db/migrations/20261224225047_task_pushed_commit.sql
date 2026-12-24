-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The commit of the task branch on the remote, as the runner last saw it when a
-- run ended.
ALTER TABLE tasks ADD COLUMN pushed_commit text;
ALTER TABLE tasks
    ADD CONSTRAINT tasks_pushed_commit_check
        CHECK (pushed_commit ~ '^([0-9a-f]{40}|[0-9a-f]{64})$') NOT VALID;
ALTER TABLE tasks VALIDATE CONSTRAINT tasks_pushed_commit_check;

-- +goose Down
ALTER TABLE tasks DROP COLUMN pushed_commit;
