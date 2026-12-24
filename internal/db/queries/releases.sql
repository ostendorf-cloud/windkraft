-- SPDX-License-Identifier: Elastic-2.0

-- The tasks of a release: released_in is the release, or it is the target and
-- the task has no released_in or the release is not published. The same rule
-- filters the task list and the board. Canceled tasks do not count in a view.

-- One row per project, release and group. A release without a task has a row
-- only when it is published, with the group "" and no task. A version published
-- in one project says nothing about the same version in another.
-- name: CountReleaseGroups :many
WITH published AS (
    SELECT project_id, version, published_at FROM project_releases r
    WHERE r.project_id = ANY(@project_ids::uuid[])
), members AS (
    SELECT project_id, released_in AS release, state, step_status, released_in
    FROM tasks
    WHERE tasks.project_id = ANY(@project_ids::uuid[]) AND released_in IS NOT NULL AND state <> 'canceled'
    UNION ALL
    SELECT project_id, target_release, state, step_status, released_in
    FROM tasks
    WHERE tasks.project_id = ANY(@project_ids::uuid[]) AND target_release IS NOT NULL AND state <> 'canceled'
      AND (released_in IS NULL
           OR (released_in <> target_release
               AND NOT EXISTS (SELECT 1 FROM published x
                               WHERE x.project_id = tasks.project_id AND x.version = tasks.target_release)))
), grouped AS (
    SELECT m.project_id, m.release,
           (CASE
               WHEN p.version IS NOT NULL AND m.released_in = m.release THEN 'done'
               WHEN m.state = 'done' THEN CASE WHEN p.version IS NOT NULL THEN 'late' ELSE 'done' END
               WHEN m.state = 'active' AND m.step_status IN ('running', 'checking') THEN 'running'
               WHEN m.state IN ('backlog', 'new') THEN 'not_started'
               ELSE 'waiting'
           END)::text AS task_group
    FROM members m
    LEFT JOIN published p ON p.project_id = m.project_id AND p.version = m.release
)
SELECT n.project_id::uuid AS project_id, n.release::text AS release, COALESCE(g.task_group, '')::text AS task_group,
       count(g.release) AS tasks, p.published_at
FROM (SELECT project_id, release FROM grouped UNION SELECT project_id, version FROM published) n
LEFT JOIN grouped g ON g.project_id = n.project_id AND g.release = n.release
LEFT JOIN published p ON p.project_id = n.project_id AND p.version = n.release
GROUP BY n.project_id, n.release, g.task_group, p.published_at;

-- One lateral query per group, as for the columns of the board.
-- name: ReleaseTasks :many
SELECT g.task_group::text AS task_group, t.id, t.number, t.project_id, t.title, t.priority, t.state, t.step_key, t.step_status,
       t.current_run_id, t.suggestion_target, t.attention_reason, t.runner_id, t.created_by, t.initiative_id, t.updated_at,
       t.attention_audience, t.passed_on_reason, t.person_reason, t.no_reaction_since, t.target_release, t.released_in
FROM unnest(ARRAY['done', 'late', 'running', 'waiting', 'not_started']) AS g(task_group)
CROSS JOIN LATERAL (
    SELECT id, number, project_id, title, priority, priority_rank, state, step_key, step_status, current_run_id,
           suggestion_target, attention_reason, runner_id, created_by, initiative_id, updated_at, attention_audience,
           passed_on_reason, person_reason, no_reaction_since, target_release, released_in
    FROM tasks
    WHERE project_id = @project_id AND state <> 'canceled'
      AND (released_in = @release::text
           OR (target_release = @release::text AND (released_in IS NULL OR NOT @published::boolean)))
      AND g.task_group = CASE
              WHEN @published::boolean AND released_in = @release::text THEN 'done'
              WHEN state = 'done' THEN CASE WHEN @published::boolean THEN 'late' ELSE 'done' END
              WHEN state = 'active' AND step_status IN ('running', 'checking') THEN 'running'
              WHEN state IN ('backlog', 'new') THEN 'not_started'
              ELSE 'waiting'
          END
    ORDER BY priority_rank, id
    LIMIT 50
) t
ORDER BY g.task_group, t.priority_rank, t.id;

-- Locks in the order of the ID, so two bulk changes cannot block each other.
-- name: LockTasksForRelease :many
SELECT id, project_id
FROM tasks
WHERE id = ANY(@task_ids::uuid[])
ORDER BY id
FOR NO KEY UPDATE;

-- name: SetTargetRelease :exec
UPDATE tasks SET target_release = sqlc.narg('target_release')::text, updated_at = now()
WHERE id = ANY(@task_ids::uuid[]);

-- name: ListTasksByIDs :many
SELECT id, number, project_id, title, description, priority, state, step_key, step_status, step_entered_at,
       entry_step_key, pull_request_url, attention_reason, attention_detail, runner_id, created_by,
       created_by_user_id, parent_task_id, suggestion_target, deferred_state, deferred_step_status, priority_rank, attention_at, state_changed_at, created_at, updated_at,
       current_run_id, kept_questions, done_acknowledged_at, ask_level, initiative_id, limit_cost_micros, limit_runs, limit_run_seconds, attention_audience, passed_on_reason, branch, branch_pushed, target_release, released_in, workflow_revision_id, workflow_id, cancel_reason, lease, push_confirmed_run, person_reason, no_reaction_since, attention_level
FROM tasks
WHERE id = ANY(@task_ids::uuid[])
ORDER BY id;

-- Two publications of a project run one after the other. The lock is not on the
-- project row: an agent step that creates tasks holds its task and then takes
-- the row FOR SHARE, and a publication locks tasks.
-- name: LockReleasePublication :exec
SELECT pg_advisory_xact_lock(hashtext('project_releases'), hashtext(sqlc.arg('project_key')::text));

-- name: ListPublishedReleases :many
SELECT version, published_at FROM project_releases WHERE project_id = @project_id;

-- name: InsertProjectRelease :exec
INSERT INTO project_releases (project_id, version, published_at)
VALUES (@project_id, @version, @published_at);

-- The tasks a publication may change, locked in the order of the ID.
-- name: LockTasksForPublish :many
SELECT id
FROM tasks
WHERE project_id = @project_id
  AND (target_release IS NOT NULL OR (state = 'done' AND released_in IS NULL))
ORDER BY id
FOR NO KEY UPDATE;

-- name: MoveNextToVersion :many
UPDATE tasks SET target_release = @version::text, updated_at = now()
WHERE project_id = @project_id AND target_release = 'next'
RETURNING id;

-- A new highest version also takes the finished tasks with another target, and
-- the untargeted ones with a pull request that finished after the version
-- before. previous_published_at is null when there is none.
-- name: AssignReleasedIn :exec
UPDATE tasks SET released_in = @version::text, updated_at = now()
WHERE project_id = @project_id AND state = 'done' AND released_in IS NULL
  AND state_changed_at <= @published_at::timestamptz
  AND (target_release = @version::text
       OR (@newest::boolean
           AND (target_release IS NOT NULL
                OR (pull_request_url IS NOT NULL
                    AND state_changed_at > sqlc.narg('previous_published_at')::timestamptz))));
