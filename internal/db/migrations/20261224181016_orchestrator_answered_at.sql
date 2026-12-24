-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Taking an entry back overwrites who decided and when, so a proposal keeps the
-- time of its first decision here.
ALTER TABLE orchestrator_log ADD COLUMN answered_at timestamptz;
COMMENT ON COLUMN orchestrator_log.answered_at IS
    'When a person accepted or declined the proposal. Null for an action done alone.';

UPDATE orchestrator_log SET answered_at = decided_at
WHERE state IN ('declined', 'done', 'failed') AND decided_by IS NOT NULL;

-- An entry that was taken back names the time only in the event of its
-- acceptance. Without one it counts as done alone.
UPDATE orchestrator_log l SET answered_at = e.accepted_at
FROM (
    SELECT entry_id, min(created_at) AS accepted_at
    FROM orchestrator_events
    WHERE kind = 'person_decided' AND starts_with(detail, 'A person accepted the proposal')
    GROUP BY entry_id
) e
WHERE l.id = e.entry_id AND l.state = 'taken_back';

-- +goose Down
ALTER TABLE orchestrator_log DROP COLUMN answered_at;
