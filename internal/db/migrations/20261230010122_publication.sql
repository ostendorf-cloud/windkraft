-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
ALTER TABLE sessions DROP CONSTRAINT sessions_agent_type_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_agent_type_check
    CHECK (agent_type IN ('claude', 'codex', 'opencode', 'antigravity', 'runner'));

CREATE TABLE task_publications (
    task_id uuid PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
    evidence jsonb NOT NULL,
    approved_at timestamptz NOT NULL DEFAULT now()
);
