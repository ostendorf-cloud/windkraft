-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- How urgent the current item of a task is. Null while nothing waits.
ALTER TABLE tasks ADD COLUMN attention_level text CHECK (attention_level IN ('normal', 'important', 'urgent'));
-- What waits already was pushed as important.
UPDATE tasks SET attention_level = 'important'
WHERE state = 'needs_attention' OR (state = 'active' AND step_status = 'waiting_for_person');

-- +goose Down
ALTER TABLE tasks DROP COLUMN attention_level;
