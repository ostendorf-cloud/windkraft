-- SPDX-License-Identifier: Elastic-2.0

-- name: ListNewTaskIDs :many
SELECT id FROM tasks WHERE state = 'new' ORDER BY id LIMIT @page_size::int;

-- name: ListRunnersForScheduling :many
SELECT id, account, enabled, last_seen_at, read_access, refused_until
FROM runners_public;

-- name: CountLiveRunsByRunner :many
SELECT s.runner_id, s.agent_type, count(*) AS running
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE r.state IN ('starting', 'running')
GROUP BY s.runner_id, s.agent_type;

-- name: ListWaitingTasks :many
-- A page of the waiting tasks in the order of the contract, after the task the
-- cursor names. Tasks that ran before come first (not_ran is false for them).
WITH w AS (
    SELECT t.id, t.number, t.project_id, t.runner_id, t.step_key, t.priority_rank, t.created_at, t.created_by,
           t.limit_cost_micros, t.limit_runs, t.limit_run_seconds,
           t.initiative_id, lower(p.repository_url)::text AS repository,
           NOT EXISTS (SELECT 1 FROM sessions s WHERE s.task_id = t.id) AS not_ran,
           p.workflow_id
    FROM tasks t
    JOIN projects p ON p.id = t.project_id
    WHERE t.state = 'active' AND t.step_status = 'waiting'
)
SELECT id, number, project_id, runner_id, step_key, priority_rank, created_at, created_by, initiative_id, repository, not_ran, workflow_id,
       limit_cost_micros, limit_runs, limit_run_seconds
FROM w
WHERE (priority_rank, not_ran, created_at, id) > (@after_rank::smallint, @after_not_ran::boolean, @after_created::timestamptz, @after_id::uuid)
ORDER BY priority_rank, not_ran, created_at, id
LIMIT @page_size::int;

-- name: ListStaleStartingRuns :many
-- The age counts on the clock of the database, the clock the rows were made with.
SELECT id FROM runs
WHERE state = 'starting' AND created_at < now() - make_interval(secs => @timeout_seconds::int)
LIMIT @page_size::int;

-- name: ListOverdueChecks :many
SELECT id FROM checks
WHERE state = 'pending' AND created_at + make_interval(secs => timeout_seconds) + make_interval(secs => @margin_seconds::int) < now()
LIMIT @page_size::int;

-- name: EndSessionOfRunIfUnstarted :exec
UPDATE sessions
SET ended = true, updated_at = now()
WHERE id = (SELECT session_id FROM runs WHERE runs.id = @run_id)
  AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.session_id = sessions.id AND r.started_at IS NOT NULL);

-- Whether any run of the task started: only then a workspace of the task may
-- exist on its runner.
-- name: TaskHasStartedRun :one
SELECT EXISTS (
    SELECT 1 FROM runs r JOIN sessions s ON s.id = r.session_id
    WHERE s.task_id = @task_id AND r.started_at IS NOT NULL
);

-- name: EndSession :exec
UPDATE sessions SET ended = true, updated_at = now() WHERE id = @id;

-- name: ListPendingChecksToSend :many
SELECT c.id, c.task_id, c.runner_id, c.action, c.timeout_seconds, t.pull_request_url, p.repository_url
FROM checks c
JOIN tasks t ON t.id = c.task_id
JOIN projects p ON p.id = t.project_id
WHERE c.state = 'pending' AND c.sent_at IS NULL
ORDER BY c.id;

-- name: ListPendingChecksOfRunner :many
SELECT c.id, c.task_id, c.runner_id, c.action, c.timeout_seconds, t.pull_request_url, p.repository_url
FROM checks c
JOIN tasks t ON t.id = c.task_id
JOIN projects p ON p.id = t.project_id
WHERE c.state = 'pending' AND c.runner_id = @runner_id
ORDER BY c.id;

-- name: MarkCheckSent :exec
UPDATE checks SET sent_at = now(), updated_at = now() WHERE id = @id AND state = 'pending';

-- name: GetCheck :one
SELECT id, task_id, runner_id, step_key, action, state, timeout_seconds
FROM checks
WHERE id = @id;

-- name: FinishCheck :exec
UPDATE checks
SET state = 'finished', outcome = @outcome, detail = @detail, finished_at = now(), updated_at = now()
WHERE id = @id AND state = 'pending';

-- name: GetAliveSession :one
SELECT id, task_id, step_key, step_name, runner_id, agent_profile, agent_type, model, arguments, ended, agent_session_id
FROM sessions
WHERE task_id = @task_id AND step_key = @step_key AND NOT ended;

-- name: InsertSession :one
INSERT INTO sessions (task_id, step_key, step_name, runner_id, agent_profile, agent_type, model, arguments, writes)
VALUES (@task_id, @step_key, @step_name, @runner_id, @agent_profile, @agent_type, @model, @arguments, @writes)
RETURNING id;

-- name: NextAttempt :one
SELECT (COALESCE(max(attempt), 0) + 1)::int AS attempt, (count(*) FILTER (WHERE started_at IS NOT NULL)) AS runs
FROM runs
WHERE session_id = @session_id;

-- name: InsertRun :one
INSERT INTO runs (session_id, attempt, state, account, family)
VALUES (@session_id, @attempt, 'starting', @account, @family)
RETURNING id;

-- name: GetRunForUpdate :one
SELECT r.id, r.session_id, r.attempt, r.state, s.task_id, s.runner_id, s.step_key, s.agent_type, s.ended
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE r.id = @id
FOR UPDATE OF r;

-- name: MarkRunRunning :exec
UPDATE runs
SET state = 'running', started_at = COALESCE(started_at, now()), updated_at = now()
WHERE id = @id AND state = 'starting';

-- name: EndRun :one
UPDATE runs
SET state = @state, outcome = @outcome, failure = @failure, failure_detail = @failure_detail,
    exit_code = @exit_code, read_token_hash = NULL, ended_at = now(), updated_at = now()
WHERE runs.id = @id AND runs.state IN ('starting', 'running')
RETURNING state, failure, created_at, started_at, ended_at,
          (SELECT s.agent_type FROM sessions s WHERE s.id = runs.session_id)::text AS agent_type;

-- name: GetRunnerReadAccess :one
SELECT read_access FROM runners WHERE id = @id;

-- name: ListLiveRunsOfRunner :many
SELECT r.id, s.task_id
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE s.runner_id = @runner_id AND r.state IN ('starting', 'running');

-- name: ListLiveRuns :many
SELECT r.id, s.task_id, s.runner_id
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE r.state IN ('starting', 'running');

-- name: GetAgentProfileByName :one
SELECT id, name, agent_type, model, arguments
FROM agent_profiles
WHERE name = @name;

-- name: GetLimitPause :one
SELECT paused_until FROM limit_pauses WHERE account = @account AND agent_type = @agent_type;

-- name: UpsertLimitPause :exec
INSERT INTO limit_pauses (account, agent_type, paused_until)
VALUES (@account, @agent_type, @paused_until)
ON CONFLICT (account, agent_type) DO UPDATE
SET paused_until = GREATEST(limit_pauses.paused_until, EXCLUDED.paused_until), updated_at = now();

-- name: DeleteExpiredLimitPauses :exec
DELETE FROM limit_pauses WHERE paused_until <= @now::timestamptz;

-- name: GetCapacityAccount :one
SELECT account FROM runner_capacities WHERE runner_id = @runner_id AND agent_type = @agent_type;

-- name: ListWriterFamilies :many
-- The families that wrote on a task, with the step of each run. The workflow
-- says which steps are independent.
SELECT DISTINCT s.step_key, r.family
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE s.task_id = @task_id AND r.family IS NOT NULL;

-- name: UnbindWaitingTask :execrows
-- Frees a waiting task of its runner so the scheduler places it again.
UPDATE tasks SET runner_id = NULL, updated_at = now()
WHERE tasks.id = @id AND tasks.runner_id = @runner_id AND tasks.state = 'active' AND tasks.step_status = 'waiting'
  AND NOT EXISTS (SELECT 1 FROM sessions s JOIN runs r ON r.session_id = s.id
                  WHERE s.task_id = tasks.id AND r.state IN ('starting', 'running'));

-- name: GetProjectPrivate :one
SELECT private FROM projects WHERE id = @id;

-- name: ListTasksOnMissingSteps :many
SELECT t.id
FROM tasks t
JOIN projects p ON p.id = t.project_id
JOIN workflows w ON w.id = p.workflow_id
WHERE t.state = 'active'
  AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(w.document -> 'steps') s WHERE s ->> 'key' = t.step_key)
LIMIT @page_size::int;

-- name: ListBoundTasksOfRunner :many
SELECT id FROM tasks
WHERE runner_id = @runner_id AND state = 'active' AND step_status IN ('waiting', 'checking');

-- name: ListTasksWithWorkspaceOnRunner :many
SELECT id, number, state, runner_id FROM tasks WHERE id = ANY(@ids::uuid[]);

-- name: GetSettingsRow :one
SELECT scheduler_paused, suggestion_project_tool, suggestion_project_prompt, suggestion_project_skill
FROM settings WHERE singleton;

-- name: ListRecentComments :many
SELECT c.id, c.kind, c.step_key, c.step_name, c.outcome, c.body, c.created_at, u.github_login AS user_login
FROM comments c
LEFT JOIN users u ON u.id = c.user_id
WHERE c.task_id = @task_id
ORDER BY c.id;

-- name: GetTaskNumber :one
SELECT number, title FROM tasks WHERE id = @id;

-- name: GetPushSubscription :one
SELECT id, user_id, endpoint, p256dh, auth, locale FROM push_subscriptions WHERE id = @id;

-- name: UpsertPushSubscription :one
INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, locale)
VALUES (@user_id, @endpoint, @p256dh, @auth, @locale)
ON CONFLICT (endpoint) DO UPDATE
SET user_id = EXCLUDED.user_id, p256dh = EXCLUDED.p256dh, auth = EXCLUDED.auth, locale = EXCLUDED.locale, updated_at = now()
RETURNING id, created_at;

-- name: DeletePushSubscription :execrows
DELETE FROM push_subscriptions WHERE id = @id AND user_id = @user_id;

-- name: DeletePushSubscriptionByID :exec
DELETE FROM push_subscriptions WHERE id = @id;

-- name: ListCheckingTasksWithoutCheck :many
SELECT t.id, t.project_id, t.runner_id
FROM tasks t
WHERE t.state = 'active' AND t.step_status = 'checking'
  AND NOT EXISTS (SELECT 1 FROM checks c WHERE c.task_id = t.id AND c.state = 'pending')
LIMIT @page_size::int;

-- name: CountLiveWritingRunsByRepository :many
SELECT lower(p.repository_url)::text AS repository, count(*) AS running
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN tasks t ON t.id = s.task_id
JOIN projects p ON p.id = t.project_id
WHERE r.state IN ('starting', 'running') AND s.writes
GROUP BY lower(p.repository_url);

-- name: ListRepositoryLastServed :many
SELECT lower(p.repository_url)::text AS repository, max(s.created_at)::timestamptz AS last_served
FROM sessions s
JOIN tasks t ON t.id = s.task_id
JOIN projects p ON p.id = t.project_id
WHERE s.writes
GROUP BY lower(p.repository_url);
