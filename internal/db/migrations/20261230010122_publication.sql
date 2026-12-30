-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
ALTER TABLE sessions DROP CONSTRAINT sessions_agent_type_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_agent_type_check
    CHECK (agent_type IN ('claude', 'codex', 'opencode', 'antigravity', 'runner'));

CREATE TABLE task_publications (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    task_id uuid NOT NULL UNIQUE REFERENCES tasks(id) ON DELETE CASCADE,
    evidence jsonb NOT NULL,
    approved_at timestamptz NOT NULL DEFAULT now()
);
