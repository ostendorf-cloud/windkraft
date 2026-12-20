-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- How much the agent of a task asks: 'everything' asks every unclear point,
-- 'owner_decisions' asks only what the owner must decide.
ALTER TABLE tasks ADD COLUMN ask_level text NOT NULL DEFAULT 'everything'
    CHECK (ask_level IN ('everything', 'owner_decisions'));

-- The level a new task of the project starts with. Changing it does not change
-- the tasks that exist.
ALTER TABLE projects ADD COLUMN default_ask_level text NOT NULL DEFAULT 'everything'
    CHECK (default_ask_level IN ('everything', 'owner_decisions'));

-- +goose Down
ALTER TABLE projects DROP COLUMN default_ask_level;
ALTER TABLE tasks DROP COLUMN ask_level;
