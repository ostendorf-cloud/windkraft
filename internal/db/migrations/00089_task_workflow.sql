-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The workflow a task names when it is created. Without one the task follows
-- the workflow of its project.
ALTER TABLE tasks ADD COLUMN workflow_id uuid REFERENCES workflows (id);
CREATE INDEX tasks_workflow_id_idx ON tasks (workflow_id);

CREATE OR REPLACE VIEW held_tasks AS
SELECT t.id AS task_id
FROM tasks t
JOIN projects p ON p.id = t.project_id
JOIN workflows w ON w.id = COALESCE(t.workflow_id, p.workflow_id)
JOIN workflow_revisions r ON r.id = COALESCE(t.workflow_revision_id, w.revision_id)
WHERE t.state = 'active' AND t.step_status = 'waiting'
  AND EXISTS (SELECT 1 FROM jsonb_array_elements(r.document -> 'steps') s
              WHERE s ->> 'key' = t.step_key AND s ->> 'type' = 'queue')
  AND EXISTS (SELECT 1 FROM task_dependencies d
              JOIN tasks b ON b.id = d.blocked_by_id
              WHERE d.task_id = t.id AND d.waived_at IS NULL AND b.state <> 'done');

-- +goose Down
CREATE OR REPLACE VIEW held_tasks AS
SELECT t.id AS task_id
FROM tasks t
JOIN projects p ON p.id = t.project_id
JOIN workflows w ON w.id = p.workflow_id
JOIN workflow_revisions r ON r.id = COALESCE(t.workflow_revision_id, w.revision_id)
WHERE t.state = 'active' AND t.step_status = 'waiting'
  AND EXISTS (SELECT 1 FROM jsonb_array_elements(r.document -> 'steps') s
              WHERE s ->> 'key' = t.step_key AND s ->> 'type' = 'queue')
  AND EXISTS (SELECT 1 FROM task_dependencies d
              JOIN tasks b ON b.id = d.blocked_by_id
              WHERE d.task_id = t.id AND d.waived_at IS NULL AND b.state <> 'done');

DROP INDEX tasks_workflow_id_idx;
ALTER TABLE tasks DROP COLUMN workflow_id;
