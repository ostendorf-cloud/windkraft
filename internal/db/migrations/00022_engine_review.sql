-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A system comment has a stable code. The web app translates it and shows the
-- body as the detail.
ALTER TABLE comments ADD COLUMN code text CHECK (code IS NULL OR (kind = 'system' AND char_length(code) <= 60));

-- The column was never used: the step a deferred task stood on stays in step_key.
ALTER TABLE tasks DROP COLUMN deferred_step_key;

-- The board lists the first tasks of each column by priority.
CREATE INDEX tasks_board_idx ON tasks (project_id, state, priority_rank, id);
