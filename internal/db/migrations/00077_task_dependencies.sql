-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A task waits for the tasks it depends on, in any project. A waived link stays
-- visible and holds nothing: a person started the task anyway.
CREATE TABLE task_dependencies (
    task_id       uuid        NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    blocked_by_id uuid        NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    created_by    text        NOT NULL CHECK (created_by IN ('user', 'agent')),
    waived_at     timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (task_id, blocked_by_id),
    CHECK (task_id <> blocked_by_id)
);

CREATE INDEX task_dependencies_blocked_by_id_idx ON task_dependencies (blocked_by_id);

-- The one definition of "held": an active task that waits on a queue step and
-- has a link that is not waived to a task that is not done.
CREATE VIEW held_tasks AS
SELECT t.id AS task_id
FROM tasks t
JOIN projects p ON p.id = t.project_id
JOIN workflows w ON w.id = p.workflow_id
WHERE t.state = 'active' AND t.step_status = 'waiting'
  AND EXISTS (SELECT 1 FROM jsonb_array_elements(w.document -> 'steps') s
              WHERE s ->> 'key' = t.step_key AND s ->> 'type' = 'queue')
  AND EXISTS (SELECT 1 FROM task_dependencies d
              JOIN tasks b ON b.id = d.blocked_by_id
              WHERE d.task_id = t.id AND d.waived_at IS NULL AND b.state <> 'done');

ALTER TABLE tasks DROP CONSTRAINT tasks_attention_reason_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_attention_reason_check CHECK (attention_reason IN (
    'run_failed', 'visit_limit', 'step_missing', 'stopped', 'runner_lost', 'check_timeout', 'check_error',
    'agent_blocked', 'limit_reached', 'dependency_canceled'));

-- +goose Down
UPDATE tasks SET attention_reason = 'stopped' WHERE attention_reason = 'dependency_canceled';
ALTER TABLE tasks DROP CONSTRAINT tasks_attention_reason_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_attention_reason_check CHECK (attention_reason IN (
    'run_failed', 'visit_limit', 'step_missing', 'stopped', 'runner_lost', 'check_timeout', 'check_error',
    'agent_blocked', 'limit_reached'));
DROP VIEW held_tasks;
DROP TABLE task_dependencies;
