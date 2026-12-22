-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A session belongs to one thinking level, like it belongs to one model. Empty
-- is the default of the program.
ALTER TABLE sessions ADD COLUMN thinking text NOT NULL DEFAULT '' CHECK (thinking IN ('', 'low', 'medium', 'high'));

-- +goose Down
ALTER TABLE sessions DROP COLUMN thinking;
