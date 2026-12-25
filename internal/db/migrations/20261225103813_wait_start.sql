-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- waiting_since is when the current wait started, not only when the task entered its step. It is the
-- latest of: the entry of the step, the last dependency, the resume of the runner, the end of the
-- last run of the task and the end of the last stay in the backlog or in needs_attention. A lost
-- run that never started does not count: its start was refused, not sent or never reported, so the
-- task never stopped waiting.
CREATE OR REPLACE VIEW waiting_tasks AS
SELECT t.id AS task_id,
       greatest(t.step_entered_at,
                (SELECT max(r.ended_at)
                 FROM sessions s JOIN runs r ON r.session_id = s.id
                 WHERE s.task_id = t.id AND NOT (r.state = 'lost' AND r.started_at IS NULL)),
                (SELECT max(s.ended_at)
                 FROM task_stays s
                 WHERE s.task_id = t.id AND s.state IN ('backlog', 'needs_attention')),
                (SELECT max(coalesce(d.waived_at, b.state_changed_at))
                 FROM task_dependencies d JOIN tasks b ON b.id = d.blocked_by_id
                 WHERE d.task_id = t.id AND (d.waived_at IS NOT NULL OR b.state = 'done')),
                (SELECT max(r.resumed_at)
                 FROM runners r
                 WHERE r.deleted_at IS NULL
                   AND CASE WHEN t.runner_id IS NOT NULL THEN r.id = t.runner_id
                            ELSE r.takes_work
                                 AND (NOT EXISTS (SELECT 1 FROM project_runners pr WHERE pr.project_id = t.project_id)
                                      OR EXISTS (SELECT 1 FROM project_runners pr WHERE pr.project_id = t.project_id AND pr.runner_id = r.id))
                       END))::timestamptz AS waiting_since,
       CASE WHEN t.runner_id IS NOT NULL
            THEN EXISTS (SELECT 1 FROM runners r WHERE r.id = t.runner_id AND r.deleted_at IS NULL AND NOT r.takes_work)
            ELSE coalesce((SELECT NOT bool_or(r.takes_work)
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
CREATE OR REPLACE VIEW waiting_tasks AS
SELECT t.id AS task_id,
       greatest(t.step_entered_at,
                (SELECT max(coalesce(d.waived_at, b.state_changed_at))
                 FROM task_dependencies d JOIN tasks b ON b.id = d.blocked_by_id
                 WHERE d.task_id = t.id AND (d.waived_at IS NOT NULL OR b.state = 'done')),
                (SELECT max(r.resumed_at)
                 FROM runners r
                 WHERE r.deleted_at IS NULL
                   AND CASE WHEN t.runner_id IS NOT NULL THEN r.id = t.runner_id
                            ELSE r.takes_work
                                 AND (NOT EXISTS (SELECT 1 FROM project_runners pr WHERE pr.project_id = t.project_id)
                                      OR EXISTS (SELECT 1 FROM project_runners pr WHERE pr.project_id = t.project_id AND pr.runner_id = r.id))
                       END))::timestamptz AS waiting_since,
       CASE WHEN t.runner_id IS NOT NULL
            THEN EXISTS (SELECT 1 FROM runners r WHERE r.id = t.runner_id AND r.deleted_at IS NULL AND NOT r.takes_work)
            ELSE coalesce((SELECT NOT bool_or(r.takes_work)
                           FROM runners r
                           WHERE r.deleted_at IS NULL
                             AND (NOT EXISTS (SELECT 1 FROM project_runners pr WHERE pr.project_id = t.project_id)
                                  OR EXISTS (SELECT 1 FROM project_runners pr WHERE pr.project_id = t.project_id AND pr.runner_id = r.id))),
                          false)
       END::boolean AS paused
FROM tasks t
WHERE t.state = 'active' AND t.step_status = 'waiting'
  AND NOT EXISTS (SELECT 1 FROM held_tasks h WHERE h.task_id = t.id);
