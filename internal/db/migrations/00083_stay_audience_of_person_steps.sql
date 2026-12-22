-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A step that waits for a person has an audience too: a triage approval is for
-- the operator, a plan approval for the owner. Only the open stays can take it
-- from their task: a closed stay of such a step keeps none.
UPDATE task_stays s
SET audience = t.attention_audience, updated_at = now()
FROM tasks t
WHERE t.id = s.task_id AND s.ended_at IS NULL AND s.step_status = 'waiting_for_person'
  AND t.step_status = 'waiting_for_person' AND s.audience IS DISTINCT FROM t.attention_audience;

COMMENT ON COLUMN task_stays.audience IS
    'Who must act: on a task that needs attention and at a step that waits for a person. Empty in every other state, and in closed stays of a person step from before this was recorded.';

-- +goose Down
UPDATE task_stays SET audience = '', updated_at = now()
WHERE step_status = 'waiting_for_person' AND state <> 'needs_attention';
COMMENT ON COLUMN task_stays.audience IS NULL;
