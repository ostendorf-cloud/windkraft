-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
ALTER TABLE tasks
    ADD COLUMN attention_audience text NOT NULL DEFAULT 'operator' CHECK (attention_audience IN ('owner', 'operator')),
    ADD COLUMN escalation_reason text CHECK (char_length(escalation_reason) BETWEEN 1 AND 500);

-- Keep the operator default for technical failures and unknown reasons.
-- Parked tasks keep their reason until they resume.
UPDATE tasks SET attention_audience = 'owner' WHERE attention_reason = 'limit_reached';

UPDATE tasks t SET attention_audience = 'owner'
FROM human_requests hr
CROSS JOIN projects p
JOIN workflows w ON w.id = p.workflow_id
WHERE hr.task_id = t.id AND hr.closed_at IS NULL AND p.id = t.project_id
  AND t.state = 'active' AND t.step_status = 'waiting_for_person'
  AND hr.kind IN ('answers', 'action', 'approval')
  AND NOT EXISTS (
      SELECT 1 FROM jsonb_array_elements(w.document -> 'steps') step
      WHERE step ->> 'key' = hr.step_key AND step ->> 'skip_for_user_tasks' = 'true'
  )
  AND NOT (hr.kind = 'approval' AND EXISTS (
      SELECT 1 FROM initiatives i WHERE i.id = t.initiative_id AND i.approved_version = i.current_version
  ));

ALTER TABLE users ADD COLUMN notify_operator boolean NOT NULL DEFAULT false;
ALTER TABLE notifications ADD COLUMN audience text NOT NULL DEFAULT 'operator' CHECK (audience IN ('owner', 'operator'));
UPDATE notifications n SET audience = t.attention_audience FROM tasks t
WHERE n.task_id = t.id AND n.kind = 'needs_person' AND t.attention_audience = 'owner';

-- +goose Down
ALTER TABLE notifications DROP COLUMN audience;
ALTER TABLE users DROP COLUMN notify_operator;
ALTER TABLE tasks DROP COLUMN escalation_reason, DROP COLUMN attention_audience;
