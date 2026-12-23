-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A runner that is not enabled is paused. resumed_at is when it was last enabled again: the time a
-- task or a check spent behind the pause does not count as waiting. It is not part of runners_public.
ALTER TABLE runners ADD COLUMN resumed_at timestamptz;

-- The waiting tasks that no dependency holds. waiting_since is when the wait started: the entry of
-- the step, the last dependency or the resume of the runner, whichever is latest. paused says that
-- the task waits only for paused runners: its own one while it is bound, otherwise every runner its
-- project allows. A project without a list allows every runner. A deleted runner does not count.
CREATE VIEW waiting_tasks AS
SELECT t.id AS task_id,
       greatest(t.step_entered_at,
                (SELECT max(coalesce(d.waived_at, b.state_changed_at))
                 FROM task_dependencies d JOIN tasks b ON b.id = d.blocked_by_id
                 WHERE d.task_id = t.id AND (d.waived_at IS NOT NULL OR b.state = 'done')),
                (SELECT max(r.resumed_at)
                 FROM runners r
                 WHERE r.deleted_at IS NULL
                   AND CASE WHEN t.runner_id IS NOT NULL THEN r.id = t.runner_id
                            ELSE r.enabled
                                 AND (NOT EXISTS (SELECT 1 FROM project_runners pr WHERE pr.project_id = t.project_id)
                                      OR EXISTS (SELECT 1 FROM project_runners pr WHERE pr.project_id = t.project_id AND pr.runner_id = r.id))
                       END))::timestamptz AS waiting_since,
       CASE WHEN t.runner_id IS NOT NULL
            THEN EXISTS (SELECT 1 FROM runners r WHERE r.id = t.runner_id AND r.deleted_at IS NULL AND NOT r.enabled)
            ELSE coalesce((SELECT NOT bool_or(r.enabled)
                           FROM runners r
                           WHERE r.deleted_at IS NULL
                             AND (NOT EXISTS (SELECT 1 FROM project_runners pr WHERE pr.project_id = t.project_id)
                                  OR EXISTS (SELECT 1 FROM project_runners pr WHERE pr.project_id = t.project_id AND pr.runner_id = r.id))),
                          false)
       END::boolean AS paused
FROM tasks t
WHERE t.state = 'active' AND t.step_status = 'waiting'
  AND NOT EXISTS (SELECT 1 FROM held_tasks h WHERE h.task_id = t.id);

-- +goose Down
DROP VIEW waiting_tasks;
ALTER TABLE runners DROP COLUMN resumed_at;
