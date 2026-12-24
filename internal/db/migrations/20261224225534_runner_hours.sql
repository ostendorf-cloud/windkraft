-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The hours in which a runner takes work. NULL: always. outside_hours_until is until when the
-- runner is outside them, written by the server from its own clock, NULL while it is inside them.
-- takes_work is what the scheduler asks: the switch of the person and the hours together.
ALTER TABLE runners
    ADD COLUMN hours jsonb,
    ADD COLUMN outside_hours_until timestamptz,
    ADD COLUMN takes_work boolean NOT NULL GENERATED ALWAYS AS (enabled AND outside_hours_until IS NULL) STORED;

CREATE OR REPLACE VIEW runners_public AS
SELECT id, name, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access,
       refused_reason, refused_until, not_ready_cause, not_ready_reason, not_ready_since, priority,
       boundary_state, boundary_reason, hours, outside_hours_until, takes_work
FROM runners
WHERE deleted_at IS NULL;

-- As before, with takes_work where it read enabled: a runner outside its hours waits like a paused one.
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

-- A view cannot lose columns, so it is created again.
DROP VIEW runners_public;
CREATE VIEW runners_public AS
SELECT id, name, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access,
       refused_reason, refused_until, not_ready_cause, not_ready_reason, not_ready_since, priority,
       boundary_state, boundary_reason
FROM runners
WHERE deleted_at IS NULL;

ALTER TABLE runners DROP COLUMN takes_work;
ALTER TABLE runners
    DROP COLUMN hours,
    DROP COLUMN outside_hours_until;
