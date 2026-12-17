-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The questions the last agent step of a task asked. An answers step shows
-- them to a person. An agent step that asks nothing replaces them with an
-- empty list.
ALTER TABLE tasks
    ADD COLUMN kept_questions jsonb NOT NULL DEFAULT '[]'
    CHECK (jsonb_typeof(kept_questions) = 'array' AND jsonb_array_length(kept_questions) <= 20);
