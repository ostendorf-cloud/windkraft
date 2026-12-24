-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
ALTER TABLE tasks ADD COLUMN backlog_by_orchestrator boolean NOT NULL DEFAULT false;
COMMENT ON COLUMN tasks.backlog_by_orchestrator IS
    'The orchestrator put the task into the backlog, so it may start it.';

-- Existing tasks count as the person's. The one exception is a task that the
-- orchestrator filed into the backlog and that never left it: its open stay
-- began with the task, both at the now() of the creating transaction.
UPDATE tasks t SET backlog_by_orchestrator = true
FROM task_stays s
WHERE s.task_id = t.id AND s.ended_at IS NULL AND s.started_at = t.created_at
  AND t.created_by = 'orchestrator' AND t.state = 'backlog';

-- +goose Down
ALTER TABLE tasks DROP COLUMN backlog_by_orchestrator;
