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
       current_run_id, kept_questions, done_acknowledged_at, ask_level, initiative_id, limit_cost_micros, limit_runs, limit_run_seconds, attention_audience, passed_on_reason, branch, branch_pushed, target_release, released_in, workflow_revision_id, workflow_id, cancel_reason, lease, push_confirmed_run, person_reason, no_reaction_since, attention_level, pushed_commit, backlog_by_orchestrator, push_confirmed_commit, limit_tokens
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

-- One row for each task whose target really changes. It runs before the update,
-- while the tasks are locked.
-- name: InsertReleaseMoves :exec
INSERT INTO task_release_moves (task_id, from_release, to_release, user_id, by_orchestrator, reason)
SELECT id, target_release, sqlc.narg('target_release')::text, sqlc.narg('user_id')::uuid,
       @by_orchestrator::boolean, sqlc.narg('reason')::text
FROM tasks
WHERE id = ANY(@task_ids::uuid[]) AND target_release IS DISTINCT FROM sqlc.narg('target_release')::text
ORDER BY id;

-- "next" became a version: the moves stay with the release they belong to.
-- name: RenameNextInReleaseMoves :exec
UPDATE task_release_moves m
SET from_release = CASE WHEN m.from_release = 'next' THEN @version::text ELSE m.from_release END,
    to_release   = CASE WHEN m.to_release = 'next' THEN @version::text ELSE m.to_release END,
    updated_at   = now()
FROM tasks t
WHERE t.id = m.task_id AND t.project_id = @project_id
  AND (m.from_release = 'next' OR m.to_release = 'next');

-- The newest move of each task away from the release, unless the task is
-- canceled, planned for it again or contained in it.
-- name: ListMovedOut :many
SELECT m.task_id, m.created_at, m.user_id, m.by_orchestrator, m.reason,
       u.github_login, u.name AS user_name, u.avatar_url
FROM (
    SELECT DISTINCT ON (x.task_id) x.task_id, x.write_order, x.created_at, x.user_id, x.by_orchestrator, x.reason
    FROM task_release_moves x
    JOIN tasks t ON t.id = x.task_id
    WHERE t.project_id = @project_id AND x.from_release = @release::text
      AND t.state <> 'canceled'
      AND t.target_release IS DISTINCT FROM @release::text
      AND t.released_in IS DISTINCT FROM @release::text
    ORDER BY x.task_id, x.write_order DESC
) m
LEFT JOIN users u ON u.id = m.user_id
ORDER BY m.write_order DESC
LIMIT 50;

-- What the orchestrator took out of a version and nobody planned again: the
-- newest move of the task is its own, from this version to no release.
-- name: ListTasksToPlanAgain :many
SELECT t.id, t.number, t.title, m.reason
FROM tasks t
JOIN LATERAL (
    SELECT x.from_release, x.to_release, x.by_orchestrator, x.reason
    FROM task_release_moves x
    WHERE x.task_id = t.id
    ORDER BY x.write_order DESC
    LIMIT 1
) m ON true
WHERE t.project_id = @project_id AND t.target_release IS NULL AND t.state NOT IN ('done', 'canceled')
  AND m.by_orchestrator AND m.from_release = @version::text AND m.to_release IS NULL
ORDER BY t.number
LIMIT 50;

-- Asks for a comparison of a published version with the tags. renew replaces a
-- pending request, so a running check runs again.
-- name: RequestTagCheck :execrows
UPDATE project_releases
SET tag_check_state = 'pending', tag_check_reason = '', tag_check_requested_at = clock_timestamp(),
    tag_checked_at = NULL, updated_at = now()
WHERE project_id = @project_id AND version = @version AND (@renew::boolean OR tag_check_state <> 'pending');

-- name: GetReleaseTagCheck :one
SELECT tag_check_state, tag_check_reason, tag_checked_at
FROM project_releases
WHERE project_id = @project_id AND version = @version;

-- name: ListPendingTagChecks :many
SELECT r.project_id, r.version, r.tag_check_requested_at::timestamptz AS requested_at, p.repository_url
FROM project_releases r
JOIN projects p ON p.id = r.project_id
WHERE r.tag_check_state = 'pending'
ORDER BY r.tag_check_requested_at, r.id;

-- The tasks a check of a version looks at: those released in it, and the
-- finished ones planned for it that are released in none.
-- name: ListTagCheckTasks :many
SELECT t.id, t.pull_request_url, c.merge_commit_sha
FROM tasks t
LEFT JOIN task_tag_checks c ON c.task_id = t.id
WHERE t.project_id = @project_id AND t.state = 'done'
  AND (t.released_in = @version::text OR (t.target_release = @version::text AND t.released_in IS NULL))
ORDER BY t.number;

-- The same tasks with what the last check saw of them. A task no check has seen
-- yet is left out.
-- name: ListTagCheckResults :many
SELECT t.id, t.number, t.title, t.released_in, c.tag_version, c.reason
FROM tasks t
JOIN task_tag_checks c ON c.task_id = t.id
WHERE t.project_id = @project_id AND t.state = 'done'
  AND (t.released_in = @version::text OR (t.target_release = @version::text AND t.released_in IS NULL))
ORDER BY t.number;

-- name: LockProjectForTagCheck :one
SELECT repository_url FROM projects WHERE id = @project_id FOR SHARE;

-- name: LockPendingTagCheck :one
SELECT tag_check_requested_at::timestamptz AS requested_at
FROM project_releases
WHERE project_id = @project_id AND version = @version AND tag_check_state = 'pending'
FOR NO KEY UPDATE;

-- A task that was deleted during the check is skipped.
-- name: SaveTaskTagCheck :exec
INSERT INTO task_tag_checks (task_id, merge_commit_sha, tag_version, reason, checked_at)
SELECT t.id, sqlc.narg('merge_commit_sha'), sqlc.narg('tag_version'), @reason, @checked_at
FROM tasks t WHERE t.id = @task_id
ON CONFLICT (task_id) DO UPDATE
SET merge_commit_sha = excluded.merge_commit_sha, tag_version = excluded.tag_version,
    reason = excluded.reason, checked_at = excluded.checked_at, updated_at = now();

-- name: FinishTagCheck :exec
UPDATE project_releases
SET tag_check_state = @state, tag_check_reason = @reason, tag_checked_at = @checked_at, updated_at = now()
WHERE project_id = @project_id AND version = @version;

-- The stored merge commits and results belong to the repository of the project.
-- name: DeleteTaskTagChecks :exec
DELETE FROM task_tag_checks WHERE task_id IN (SELECT id FROM tasks WHERE project_id = @project_id);

-- name: ResetTagChecks :exec
UPDATE project_releases
SET tag_check_state = 'none', tag_check_reason = '', tag_check_requested_at = NULL, tag_checked_at = NULL, updated_at = now()
WHERE project_id = @project_id;
