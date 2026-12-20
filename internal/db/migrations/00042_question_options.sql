-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- How a person answers a question of a request: free text or a choice among
-- options. Questions stored before this migration stay free text.
ALTER TABLE human_request_questions
    ADD COLUMN kind                text   NOT NULL DEFAULT 'text' CHECK (kind IN ('text', 'single', 'multiple')),
    ADD COLUMN options             jsonb  NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(options) = 'array'),
    ADD COLUMN recommended_options text[] NOT NULL DEFAULT '{}';
