-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
ALTER TABLE tasks ADD COLUMN push_confirmed_commit text;
ALTER TABLE tasks ADD CONSTRAINT tasks_push_confirmed_commit_check
    CHECK (push_confirmed_commit ~ '^[0-9a-f]{40}([0-9a-f]{24})?$'
           AND push_confirmed_commit !~ '^0+$') NOT VALID;
ALTER TABLE tasks VALIDATE CONSTRAINT tasks_push_confirmed_commit_check;

-- +goose Down
ALTER TABLE tasks DROP COLUMN push_confirmed_commit;
