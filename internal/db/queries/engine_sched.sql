-- SPDX-License-Identifier: Elastic-2.0

-- name: ListNewTaskIDs :many
SELECT id FROM tasks WHERE state = 'new' ORDER BY id LIMIT @page_size::int;

-- resumed_at is not part of runners_public, so the runners are read from their table.
-- name: ListRunnersForScheduling :many
SELECT id, takes_work, last_seen_at, resumed_at, read_access, refused_until, not_ready_since, priority
FROM runners
WHERE deleted_at IS NULL;

-- name: ListRunnersWithHours :many
SELECT id, hours, outside_hours_until FROM runners WHERE hours IS NOT NULL AND deleted_at IS NULL;

-- The projects runners get no run of at the given time.
-- name: ListRunnerProjectRefusals :many
SELECT runner_id, project_id FROM runner_project_refusals WHERE refused_until > @now::timestamptz;

-- name: IsRunnerProjectRefused :one
SELECT EXISTS (
    SELECT 1 FROM runner_project_refusals
    WHERE runner_id = @runner_id AND project_id = @project_id AND refused_until > @now::timestamptz
);

-- name: GetProjectOfTask :one
SELECT project_id FROM tasks WHERE id = @id;

-- The project of a run of a task or of an opinion round. No row for another run.
-- name: GetProjectOfRun :one
SELECT t.project_id
FROM runs r
JOIN sessions s ON s.id = r.session_id
LEFT JOIN opinion_jobs j ON j.id = s.opinion_job_id
LEFT JOIN opinion_rounds o ON o.id = j.round_id
JOIN tasks t ON t.id = COALESCE(s.task_id, o.task_id)
WHERE r.id = @run_id;

-- name: CountLiveRunsByRunner :many
SELECT s.runner_id, s.agent_type, s.account, count(*) AS running
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE r.state IN ('starting', 'running')
GROUP BY s.runner_id, s.agent_type, s.account;

-- name: ListWaitingTasks :many
-- A page of the waiting tasks in the order of the contract, after the task the
-- cursor names. The place comes from the group of the project and the priority
-- of the task, lower first, and an urgent task stands before every group. At the
-- same place, tasks that ran before come first (not_ran is false for them).
WITH w AS (
    SELECT t.id, t.number, t.project_id, t.runner_id, t.step_key, t.priority_rank, t.created_at, t.created_by,
           t.limit_cost_micros, t.limit_runs, t.limit_run_seconds, t.limit_tokens,
           NOT EXISTS (SELECT 1 FROM sessions s WHERE s.task_id = t.id) AS not_ran,
           (CASE WHEN t.priority_rank = 0 THEN -1 ELSE g.group_number + t.priority_rank - 2 END)::int AS place,
           COALESCE(t.workflow_revision_id, pw.revision_id) AS revision_id, p.repository_url
    FROM tasks t
    JOIN projects p ON p.id = t.project_id
    JOIN workflows pw ON pw.id = COALESCE(t.workflow_id, p.workflow_id)
    JOIN project_group_numbers g ON g.project_id = t.project_id
    WHERE t.state = 'active' AND t.step_status = 'waiting'
)
SELECT id, number, project_id, runner_id, step_key, place, created_at, created_by, not_ran, revision_id,
       limit_cost_micros, limit_runs, limit_run_seconds, limit_tokens, repository_url
FROM w
WHERE (place, not_ran, created_at, id) > (@after_place::int, @after_not_ran::boolean, @after_created::timestamptz, @after_id::uuid)
ORDER BY place, not_ran, created_at, id
LIMIT @page_size::int;

-- name: ListStaleStartingRuns :many
-- The age counts on the clock of the database, the clock the rows were made with.
SELECT id FROM runs
WHERE state = 'starting' AND created_at < now() - make_interval(secs => @timeout_seconds::int)
LIMIT @page_size::int;

-- The time a check waited for the API limit of GitHub extends its deadline.
-- A check that was not sent waits while its runner takes no work (paused or
-- outside its hours) or the scheduler is paused, and its time starts again after that.
-- name: ListOverdueChecks :many
SELECT c.id FROM checks c
JOIN runners r ON r.id = c.runner_id
WHERE c.state = 'pending' AND (c.sent_at IS NOT NULL
    OR ((r.takes_work OR r.deleted_at IS NOT NULL) AND NOT EXISTS (SELECT 1 FROM settings WHERE scheduler_paused)))
  AND greatest(c.created_at, r.resumed_at, c.scheduler_resumed_at) + make_interval(secs => c.timeout_seconds) + make_interval(secs => c.limit_waited_seconds) + make_interval(secs => @margin_seconds::int) < now()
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
SELECT c.id, c.task_id, c.runner_id, c.action, c.timeout_seconds, t.pull_request_url, p.repository_url, t.lease
FROM checks c
JOIN tasks t ON t.id = c.task_id
JOIN projects p ON p.id = t.project_id
WHERE c.state = 'pending' AND c.sent_at IS NULL
  -- A held merge waits for the default branch.
  AND NOT (c.action = 'merge_pull_request' AND EXISTS (SELECT 1 FROM merge_held_tasks h WHERE h.task_id = c.task_id))
ORDER BY c.id;

-- name: ListPendingChecksOfRunner :many
-- Only what the runner was sent before: the scheduler sends a check for the first
-- time, so that a pause or the hours of the runner, or a pause of the scheduler,
-- hold it back.
SELECT c.id, c.task_id, c.runner_id, c.action, c.timeout_seconds, t.pull_request_url, p.repository_url, t.lease
FROM checks c
JOIN tasks t ON t.id = c.task_id
JOIN projects p ON p.id = t.project_id
WHERE c.state = 'pending' AND c.runner_id = @runner_id
  -- A held merge waits for the default branch.
  AND NOT (c.action = 'merge_pull_request' AND EXISTS (SELECT 1 FROM merge_held_tasks h WHERE h.task_id = c.task_id))
  AND c.sent_at IS NOT NULL
ORDER BY c.id;

-- The timeout of the checks a pause of the scheduler held back starts at the resume.
-- name: RestartUnsentChecks :exec
UPDATE checks SET scheduler_resumed_at = now(), updated_at = now() WHERE state = 'pending' AND sent_at IS NULL;

-- name: MarkCheckSent :exec
UPDATE checks SET sent_at = now(), updated_at = now() WHERE id = @id AND state = 'pending';

-- name: GetCheck :one
SELECT id, task_id, runner_id, step_key, action, state, timeout_seconds
FROM checks
WHERE id = @id;

-- No row changes when the check has ended meanwhile.
-- name: FinishCheck :execrows
UPDATE checks
SET state = 'finished', outcome = @outcome, detail = @detail, finished_at = now(), updated_at = now(),
    merge_url_without_lines = sqlc.narg('merge_url_without_lines'),
    merged_pull_request_url = sqlc.narg('merged_pull_request_url'),
    lines_added = sqlc.narg('lines_added'), lines_removed = sqlc.narg('lines_removed')
WHERE id = @id AND state = 'pending';

-- Ends a check at its deadline. The condition is the one of ListOverdueChecks: the
-- check may have ended or got more time since it was listed.
-- name: TimeOutCheck :execrows
UPDATE checks c
SET state = 'finished', outcome = 'timeout', detail = @detail, finished_at = now(), updated_at = now()
FROM runners r
WHERE c.id = @id AND r.id = c.runner_id
  AND c.state = 'pending' AND (c.sent_at IS NOT NULL
    OR ((r.takes_work OR r.deleted_at IS NOT NULL) AND NOT EXISTS (SELECT 1 FROM settings WHERE scheduler_paused)))
  AND greatest(c.created_at, r.resumed_at, c.scheduler_resumed_at) + make_interval(secs => c.timeout_seconds) + make_interval(secs => c.limit_waited_seconds) + make_interval(secs => @margin_seconds::int) < now();

-- name: GetAliveSession :one
SELECT id, task_id, step_key, step_name, runner_id, account, login, agent_type, model, thinking, ended, agent_session_id
FROM sessions
WHERE task_id = @task_id AND step_key = @step_key AND NOT ended;

-- name: InsertSession :one
INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, login, agent_type, model, thinking)
VALUES (@task_id, @step_key, @step_name, @runner_id, @account, @login, @agent_type, @model, @thinking)
RETURNING id;

-- name: NextAttempt :one
SELECT (COALESCE(max(attempt), 0) + 1)::int AS attempt, (count(*) FILTER (WHERE started_at IS NOT NULL)) AS runs
FROM runs
WHERE session_id = @session_id;

-- name: InsertRun :one
INSERT INTO runs (session_id, attempt, state, account, family, workflow_id, workflow_revision, release, rules_hash, command_output_chars, run_warning_tokens, run_stop_tokens, task_limit_tokens)
VALUES (@session_id, @attempt, 'starting', @account, @family, sqlc.narg('workflow_id'), sqlc.narg('workflow_revision'),
        @release::text, @rules_hash::text, @command_output_chars, @run_warning_tokens, @run_stop_tokens, @task_limit_tokens)
RETURNING id;

-- name: GetRunForUpdate :one
SELECT r.id, r.session_id, r.attempt, r.state, s.task_id, s.initiative_id, s.message_id, s.opinion_job_id, s.orchestrator_turn_id, s.usage_review_id, s.runner_id, s.step_key, s.agent_type, s.ended, r.account, r.run_stop_tokens, r.usage_requests, r.usage_input_tokens, r.usage_output_tokens, r.usage_cache_creation_tokens, r.usage_cache_read_tokens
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
    exit_code = @exit_code, diff_identity = @diff_identity, moved_tip_pushed = @moved_tip_pushed, not_sent = @not_sent,
    read_token_hash = NULL, ended_at = now(), updated_at = now()
WHERE runs.id = @id AND runs.state IN ('starting', 'running')
RETURNING state, failure, created_at, started_at, ended_at,
          (SELECT s.agent_type FROM sessions s WHERE s.id = runs.session_id)::text AS agent_type;

-- Marks a run that was never sent and that a reconnect of the runner ended as lost
-- before the server saw the failed send. EndRun marks every other one: a second
-- update of a run in a transaction locks its session, which comes after the round.
-- name: MarkLostRunNotSent :exec
UPDATE runs SET not_sent = true, updated_at = now()
WHERE id = @id AND state = 'lost' AND started_at IS NULL AND NOT not_sent;

-- name: StepPushedSince :one
-- Whether a run of a step that was written after a comment of the task moved the
-- tip of the task branch and left that tip on the remote. The write order
-- decides, because the clock can step back. Only when both rows are from before
-- the write order, the times decide.
SELECT EXISTS (
    SELECT 1
    FROM runs r
    JOIN sessions s ON s.id = r.session_id
    JOIN comments c ON c.id = @comment_id AND c.task_id = s.task_id
    WHERE s.task_id = @task_id::uuid AND s.step_key = @step_key AND r.moved_tip_pushed
      AND (r.write_order > c.write_order
           OR (r.write_order = 0 AND c.write_order = 0 AND r.created_at >= c.created_at))
);

-- When the runner was last seen, held until the transaction ends: a hello of the
-- runner waits, and then finds what the transaction did to its runs.
-- name: ShareRunnerLastSeen :one
SELECT last_seen_at FROM runners WHERE id = @id FOR SHARE;

-- name: GetRunnerReadAccess :one
SELECT read_access FROM runners WHERE id = @id AND deleted_at IS NULL;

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

-- name: GetLimitPause :one
SELECT paused_until FROM limit_pauses WHERE account = @account AND agent_type = @agent_type;

-- name: UpsertLimitPause :exec
INSERT INTO limit_pauses (account, agent_type, paused_until, hit_at, limit_window)
VALUES (@account, @agent_type, @paused_until, @hit_at::timestamptz, sqlc.narg(limit_window))
ON CONFLICT (account, agent_type) DO UPDATE
SET paused_until = GREATEST(limit_pauses.paused_until, EXCLUDED.paused_until),
    hit_at = GREATEST(limit_pauses.hit_at, EXCLUDED.hit_at),
    limit_window = CASE WHEN limit_pauses.paused_until <= EXCLUDED.hit_at
                         OR limit_pauses.limit_window = EXCLUDED.limit_window
                        THEN EXCLUDED.limit_window END,
    updated_at = now();

-- name: ReleaseLimitPause :execrows
DELETE FROM limit_pauses
WHERE account = @account AND agent_type = @agent_type AND limit_window = @limit_window::text
  AND paused_until > @now::timestamptz AND hit_at < @observed_at::timestamptz;

-- name: DeleteExpiredLimitPauses :exec
DELETE FROM limit_pauses WHERE paused_until <= @now::timestamptz;

-- name: GetCapacityAccount :one
-- A capacity without an account gives no row.
SELECT account::text AS account FROM runner_capacities
WHERE runner_id = @runner_id AND agent_type = @agent_type AND login = @login AND account IS NOT NULL;

-- name: ListWriterFamilies :many
-- The families that wrote on a task, with the step of each run. The workflow
-- says which steps are independent.
SELECT DISTINCT s.step_key, r.family
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE s.task_id = @task_id AND r.family IS NOT NULL AND NOT r.not_sent;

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
JOIN workflows w ON w.id = COALESCE(t.workflow_id, p.workflow_id)
JOIN workflow_revisions r ON r.id = COALESCE(t.workflow_revision_id, w.revision_id)
WHERE t.state = 'active'
  AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(r.document -> 'steps') s WHERE s ->> 'key' = t.step_key)
LIMIT @page_size::int;

-- name: ListBoundTasksOfRunner :many
SELECT id, step_status FROM tasks
WHERE runner_id = @runner_id AND state = 'active' AND step_status IN ('waiting', 'checking');

-- The tasks that wait for one of these runners to come back.
-- name: ListRunnerLostTasks :many
SELECT id, runner_id FROM tasks
WHERE state = 'needs_attention' AND attention_reason = 'runner_lost' AND runner_id = ANY (@runner_ids::uuid[])
ORDER BY id
LIMIT @page_size::int;

-- The newest run is the one written last, as the clock of the database host can
-- step back. Runs from before the upgrade have write_order 0: they sort below
-- every newer run and by their times among themselves. A run that was never sent
-- left nothing on a runner.
-- name: LastRunStateOfTask :one
SELECT r.state FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE s.task_id = @task_id AND NOT r.not_sent
ORDER BY r.write_order DESC, r.created_at DESC, r.id DESC
LIMIT 1;

-- The newest run of the step that the agent ended itself, in any of its
-- sessions. A lost or stopped run and one paused by a usage limit leave the work
-- of the run before them in the worktree, so they do not count.
-- name: LastFinishedRunOfStep :one
SELECT r.failure, s.runner_id FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE s.task_id = @task_id AND s.step_key = @step_key
  AND r.state IN ('succeeded', 'failed') AND r.failure IS DISTINCT FROM 'usage_limit'
ORDER BY r.write_order DESC, r.created_at DESC, r.id DESC
LIMIT 1;

-- The newest run of the task whose agent started. A refused run never started.
-- name: LastStartedRunStateOfTask :one
SELECT r.state FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE s.task_id = @task_id AND r.started_at IS NOT NULL
ORDER BY r.write_order DESC, r.created_at DESC, r.id DESC
LIMIT 1;

-- The runners that are not ready and that a waiting task waits for: its own
-- one, or while it is unbound those that take work and its project allows. A task held
-- by a dependency waits for no runner.
-- name: ListNotReadyRunnersOfTask :many
SELECT r.id, r.name, r.not_ready_cause, r.not_ready_reason, r.not_ready_since
FROM tasks t
JOIN runners_public r ON r.not_ready_since IS NOT NULL AND (
    r.id = t.runner_id
    OR (t.runner_id IS NULL AND r.takes_work AND (
        NOT EXISTS (SELECT 1 FROM project_runners p WHERE p.project_id = t.project_id)
        OR EXISTS (SELECT 1 FROM project_runners p WHERE p.project_id = t.project_id AND p.runner_id = r.id)))
)
WHERE t.id = @task_id AND t.state = 'active' AND t.step_status = 'waiting'
  AND NOT EXISTS (SELECT 1 FROM held_tasks h WHERE h.task_id = t.id)
ORDER BY r.name, r.id
LIMIT 100;

-- kept is true when the runner keeps the workspace of a task that moved away from it.
-- check_pushed is true when the runner is to check such a workspace and remove it.
-- name: ListTasksWithWorkspaceOnRunner :many
SELECT t.id, t.number, t.branch, t.state, t.runner_id,
       (k.task_id IS NOT NULL)::boolean AS kept,
       coalesce(k.check_pushed, false)::boolean AS check_pushed
FROM tasks t
LEFT JOIN kept_workspaces k ON k.task_id = t.id AND k.runner_id = @runner_id
WHERE t.id = ANY(@ids::uuid[]);

-- Remembers that the runner keeps the workspace of the task, and returns its name.
-- name: KeepWorkspace :one
WITH kept AS (
    INSERT INTO kept_workspaces (task_id, runner_id, check_pushed)
    VALUES (@task_id, @runner_id, @check_pushed)
    ON CONFLICT (task_id, runner_id) DO UPDATE SET check_pushed = EXCLUDED.check_pushed, updated_at = now()
    RETURNING runner_id
)
SELECT r.name FROM kept JOIN runners r ON r.id = kept.runner_id;

-- name: ForgetKeptWorkspace :exec
DELETE FROM kept_workspaces WHERE task_id = @task_id AND runner_id = @runner_id;

-- Nothing is left to check: the runner removed the workspace, or the task is
-- back on it.
-- name: ForgetCheckedWorkspace :exec
DELETE FROM kept_workspaces WHERE task_id = @task_id AND runner_id = @runner_id AND check_pushed;

-- The runner keeps the workspace it was to check, and returns its name. No row
-- when nothing was to check.
-- name: KeepCheckedWorkspace :one
WITH kept AS (
    UPDATE kept_workspaces SET check_pushed = false, updated_at = now()
    WHERE task_id = @task_id AND runner_id = @runner_id AND check_pushed
    RETURNING runner_id
)
SELECT r.name FROM kept JOIN runners r ON r.id = kept.runner_id;

-- The runners that keep a workspace of the task.
-- name: ListRunnersKeepingTask :many
SELECT runner_id FROM kept_workspaces WHERE task_id = @task_id;

-- Forgets every runner that keeps a workspace of the task, and returns them.
-- name: TakeKeptWorkspaces :many
DELETE FROM kept_workspaces WHERE task_id = @task_id RETURNING runner_id;

-- Takes back the note of a move that did not happen.
-- name: DeleteKeptComment :many
DELETE FROM comments WHERE run_id = @run_id AND code = 'work_kept_on_runner' RETURNING id;

-- name: GetSettingsRow :one
SELECT scheduler_paused, suggestion_project_tool, suggestion_project_prompt, suggestion_project_skill
FROM settings WHERE singleton;

-- name: ListRecentComments :many
SELECT c.id, c.kind, c.code, c.step_key, c.step_name, c.outcome, c.body, c.created_at, c.by_orchestrator, u.github_login AS user_login
FROM comments c
LEFT JOIN users u ON u.id = c.user_id
WHERE c.task_id = @task_id
ORDER BY c.write_order, c.id;

-- The questions of the rounds of a task that a person answered, oldest round
-- first. The brief shows them next to the answers.
-- name: ListAnsweredQuestions :many
SELECT r.id AS request_id, r.closed_at, q.position, q.question_id, q.title, q.body, q.kind, q.options,
       q.recommended_options, q.recommended
FROM human_requests r
JOIN human_request_questions q ON q.request_id = r.id
WHERE r.task_id = @task_id AND r.kind = 'answers' AND r.resolution = 'answered'
ORDER BY r.closed_at, r.id, q.position;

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
-- A page of the tasks after the ID of the cursor.
SELECT t.id, t.project_id, t.runner_id, t.step_key, t.workflow_revision_id, t.workflow_id,
       EXISTS (SELECT 1 FROM merge_held_tasks h WHERE h.task_id = t.id) AS merge_held, p.repository_url
FROM tasks t
JOIN projects p ON p.id = t.project_id
WHERE t.state = 'active' AND t.step_status = 'checking'
  AND NOT EXISTS (SELECT 1 FROM checks c WHERE c.task_id = t.id AND c.state = 'pending')
  AND t.id > @after_id::uuid
ORDER BY t.id
LIMIT @page_size::int;

-- name: SecretCommentExists :one
SELECT EXISTS (
    SELECT 1 FROM comments WHERE run_id = @run_id AND code = 'secret_caught' AND body = @body
);

-- The partial index holds one open item for a login of a runner, also against a
-- catch of another run at the same time. A run that was closed once stays closed.
-- name: InsertCaughtSecret :one
INSERT INTO caught_secrets (source, name, runner_id, run_id, task_id, caught_at)
SELECT @source::text, @name::text, @runner_id::uuid, @run_id::uuid, sqlc.narg('task_id')::uuid, @caught_at::timestamptz
WHERE NOT EXISTS (
    SELECT 1 FROM caught_secrets c
    WHERE c.run_id = @run_id::uuid AND c.source = @source::text AND c.name = @name::text
)
ON CONFLICT (runner_id, source, name) WHERE closed_at IS NULL DO NOTHING
RETURNING id;

-- name: SecretNotificationExists :one
SELECT EXISTS (
    SELECT 1 FROM notifications
    WHERE reason = 'secret_caught' AND secret ->> 'run_id' = @run_id::text
      AND secret ->> 'source' = @source::text AND secret ->> 'name' = @name::text
);

-- name: LockSchedulerTick :exec
-- Holds the lock of the tick until the transaction ends.
SELECT pg_advisory_xact_lock(@key::bigint);
