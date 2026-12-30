-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertTask :one
INSERT INTO tasks (project_id, title, description, priority, state, entry_step_key, created_by,
                   created_by_user_id, parent_task_id, suggestion_target, ask_level, branch, target_release, workflow_id,
                   backlog_by_orchestrator)
VALUES (@project_id, @title, @description, @priority, @state, @entry_step_key, @created_by,
        @created_by_user_id, @parent_task_id, @suggestion_target,
        COALESCE(sqlc.narg('ask_level')::text, (SELECT default_ask_level FROM projects WHERE id = @project_id)),
        sqlc.narg('branch')::text, sqlc.narg('target_release')::text, sqlc.narg('workflow_id')::uuid,
        @backlog_by_orchestrator)
RETURNING id, number, project_id, title, description, priority, state, step_key, step_status, step_entered_at,
          entry_step_key, pull_request_url, attention_reason, attention_detail, runner_id, created_by,
          created_by_user_id, parent_task_id, suggestion_target, deferred_state, deferred_step_status, priority_rank, attention_at, state_changed_at, created_at, updated_at,
          current_run_id, kept_questions, done_acknowledged_at, ask_level, initiative_id, limit_cost_micros, limit_runs, limit_run_seconds, attention_audience, passed_on_reason, branch, branch_pushed, target_release, released_in, workflow_revision_id, workflow_id, cancel_reason, lease, push_confirmed_run, person_reason, no_reaction_since, attention_level, pushed_commit, backlog_by_orchestrator, push_confirmed_commit, limit_tokens;

-- name: GetTask :one
SELECT id, number, project_id, title, description, priority, state, step_key, step_status, step_entered_at,
       entry_step_key, pull_request_url, attention_reason, attention_detail, runner_id, created_by,
       created_by_user_id, parent_task_id, suggestion_target, deferred_state, deferred_step_status, priority_rank, attention_at, state_changed_at, created_at, updated_at,
       current_run_id, kept_questions, done_acknowledged_at, ask_level, initiative_id, limit_cost_micros, limit_runs, limit_run_seconds, attention_audience, passed_on_reason, branch, branch_pushed, target_release, released_in, workflow_revision_id, workflow_id, cancel_reason, lease, push_confirmed_run, person_reason, no_reaction_since, attention_level, pushed_commit, backlog_by_orchestrator, push_confirmed_commit, limit_tokens
FROM tasks
WHERE id = @id;

-- name: GetProjectForShareTask :one
SELECT id, archived FROM projects WHERE id = @id FOR SHARE;

-- name: GetTaskForUpdate :one
SELECT id, number, project_id, title, description, priority, state, step_key, step_status, step_entered_at,
       entry_step_key, pull_request_url, attention_reason, attention_detail, runner_id, created_by,
       created_by_user_id, parent_task_id, suggestion_target, deferred_state, deferred_step_status, priority_rank, attention_at, state_changed_at, created_at, updated_at,
       current_run_id, kept_questions, done_acknowledged_at, ask_level, initiative_id, limit_cost_micros, limit_runs, limit_run_seconds, attention_audience, passed_on_reason, branch, branch_pushed, target_release, released_in, workflow_revision_id, workflow_id, cancel_reason, lease, push_confirmed_run, person_reason, no_reaction_since, attention_level, pushed_commit, backlog_by_orchestrator, push_confirmed_commit, limit_tokens
FROM tasks
WHERE id = @id
-- NO KEY: a new dependency takes a key share lock on the other task.
FOR NO KEY UPDATE;

-- name: SaveTask :exec
UPDATE tasks
SET state = @state,
    step_key = @step_key,
    step_status = @step_status,
    step_entered_at = @step_entered_at,
    pull_request_url = @pull_request_url,
    attention_reason = @attention_reason,
    attention_detail = @attention_detail,
    attention_audience = @attention_audience,
    passed_on_reason = @passed_on_reason,
    person_reason = @person_reason,
    no_reaction_since = @no_reaction_since,
    attention_level = @attention_level,
    attention_at = @attention_at,
    runner_id = @runner_id,
    lease = @lease,
    deferred_state = @deferred_state,
    deferred_step_status = @deferred_step_status,
    current_run_id = @current_run_id,
    kept_questions = @kept_questions,
    cancel_reason = @cancel_reason,
    backlog_by_orchestrator = @backlog_by_orchestrator,
    state_changed_at = CASE WHEN state IS DISTINCT FROM @state THEN now() ELSE state_changed_at END,
    updated_at = now()
WHERE id = @id;

-- name: UpdateTaskFields :exec
UPDATE tasks
SET title = @title, description = @description, priority = @priority, ask_level = @ask_level,
    limit_cost_micros = @limit_cost_micros, limit_runs = @limit_runs, limit_run_seconds = @limit_run_seconds, limit_tokens = @limit_tokens, updated_at = now()
WHERE id = @id;

-- name: ListTasks :many
SELECT id, number, project_id, title, description, priority, state, step_key, step_status, step_entered_at,
       entry_step_key, pull_request_url, attention_reason, attention_detail, runner_id, created_by,
       created_by_user_id, parent_task_id, suggestion_target, deferred_state, deferred_step_status, priority_rank, attention_at, state_changed_at, created_at, updated_at,
       current_run_id, kept_questions, done_acknowledged_at, ask_level, initiative_id, limit_cost_micros, limit_runs, limit_run_seconds, attention_audience, passed_on_reason, branch, branch_pushed, target_release, released_in, workflow_revision_id, workflow_id, cancel_reason, lease, push_confirmed_run, person_reason, no_reaction_since, attention_level, pushed_commit, backlog_by_orchestrator, push_confirmed_commit, limit_tokens
FROM tasks
WHERE (sqlc.narg('project_id')::uuid IS NULL OR project_id = sqlc.narg('project_id'))
  AND (cardinality(@states::text[]) = 0 OR state = ANY(@states::text[]))
  AND (cardinality(@step_statuses::text[]) = 0 OR step_status = ANY(@step_statuses::text[]))
  AND (sqlc.narg('step_key')::text IS NULL OR step_key = sqlc.narg('step_key'))
  AND (sqlc.narg('priority')::text IS NULL OR priority = sqlc.narg('priority'))
  AND (sqlc.narg('release')::text IS NULL
       OR released_in = sqlc.narg('release')::text
       OR (target_release = sqlc.narg('release')::text
           AND (released_in IS NULL OR NOT EXISTS (
               SELECT 1 FROM project_releases r
               WHERE r.project_id = tasks.project_id AND r.version = sqlc.narg('release')::text))))
  AND (NOT @has_cursor::boolean OR id < @after_id::uuid)
ORDER BY id DESC
LIMIT @page_size::int;

-- The search queries read the IDs of the matches first. The longest pattern
-- goes in alone: PostgreSQL uses the trigram index for LIKE with one value, not
-- for LIKE ALL. The task with the number matches whatever its text says.
-- Order: the number (0), all words in the title (1), the rest (2).
-- name: SearchTasks :many
WITH found AS MATERIALIZED (
    SELECT n.id, 0::int AS match_rank
    FROM tasks n
    WHERE n.number = sqlc.narg('number')::bigint
    UNION ALL
    SELECT s.task_id,
           CASE WHEN lower(t.title) LIKE ALL (string_to_array(lower(array_to_string(@words::text[], E'\n')), E'\n'))
                THEN 1 ELSE 2 END
    FROM task_search s
    JOIN tasks t ON t.id = s.task_id
    WHERE s.body LIKE lower(@longest::text)
      AND s.body LIKE ALL (string_to_array(lower(array_to_string(@rest::text[], E'\n')), E'\n'))
      AND t.number IS DISTINCT FROM sqlc.narg('number')::bigint
)
SELECT sqlc.embed(tasks), found.match_rank
FROM found
JOIN tasks ON tasks.id = found.id
WHERE (sqlc.narg('project_id')::uuid IS NULL OR tasks.project_id = sqlc.narg('project_id'))
  AND (cardinality(@states::text[]) = 0 OR tasks.state = ANY(@states::text[]))
  AND (cardinality(@step_statuses::text[]) = 0 OR tasks.step_status = ANY(@step_statuses::text[]))
  AND (sqlc.narg('step_key')::text IS NULL OR tasks.step_key = sqlc.narg('step_key'))
  AND (sqlc.narg('priority')::text IS NULL OR tasks.priority = sqlc.narg('priority'))
  AND (sqlc.narg('release')::text IS NULL
       OR released_in = sqlc.narg('release')::text
       OR (target_release = sqlc.narg('release')::text
           AND (released_in IS NULL OR NOT EXISTS (
               SELECT 1 FROM project_releases r
               WHERE r.project_id = tasks.project_id AND r.version = sqlc.narg('release')::text))))
  AND (NOT @has_cursor::boolean OR found.match_rank > @after_rank::int
       OR (found.match_rank = @after_rank::int AND tasks.id < @after_id::uuid))
ORDER BY found.match_rank, tasks.id DESC
LIMIT @page_size::int;

-- IS NOT TRUE, not NOT: a task without a step gives null for a step filter.
-- name: CountHiddenMatches :one
WITH found AS MATERIALIZED (
    SELECT s.task_id AS id
    FROM task_search s
    WHERE s.body LIKE lower(@longest::text)
      AND s.body LIKE ALL (string_to_array(lower(array_to_string(@rest::text[], E'\n')), E'\n'))
    UNION
    SELECT n.id
    FROM tasks n
    WHERE n.number = sqlc.narg('number')::bigint
)
SELECT count(*)
FROM found
JOIN tasks ON tasks.id = found.id
WHERE ((sqlc.narg('project_id')::uuid IS NULL OR tasks.project_id = sqlc.narg('project_id'))
  AND (cardinality(@states::text[]) = 0 OR tasks.state = ANY(@states::text[]))
  AND (cardinality(@step_statuses::text[]) = 0 OR tasks.step_status = ANY(@step_statuses::text[]))
  AND (sqlc.narg('step_key')::text IS NULL OR tasks.step_key = sqlc.narg('step_key'))
  AND (sqlc.narg('priority')::text IS NULL OR tasks.priority = sqlc.narg('priority'))
  AND (sqlc.narg('release')::text IS NULL
       OR released_in = sqlc.narg('release')::text
       OR (target_release = sqlc.narg('release')::text
           AND (released_in IS NULL OR NOT EXISTS (
               SELECT 1 FROM project_releases r
               WHERE r.project_id = tasks.project_id AND r.version = sqlc.narg('release')::text))))) IS NOT TRUE;

-- name: CountMatches :one
WITH found AS MATERIALIZED (
    SELECT s.task_id AS id
    FROM task_search s
    WHERE s.body LIKE lower(@longest::text)
      AND s.body LIKE ALL (string_to_array(lower(array_to_string(@rest::text[], E'\n')), E'\n'))
    UNION
    SELECT n.id
    FROM tasks n
    WHERE n.number = sqlc.narg('number')::bigint
)
SELECT count(*) FROM found;

-- name: ListCounters :many
SELECT step_key, visits, failures, interruptions, approval_identity, approval_outcome, conflict_returns, conflict_round,
       outdated_returns, unchanged_returns, return_open, reviewed_commit, reviewed_change
FROM task_step_counters
WHERE task_id = @task_id;

-- name: UpsertCounters :exec
INSERT INTO task_step_counters (task_id, step_key, visits, failures, interruptions, approval_identity, approval_outcome, conflict_returns, conflict_round,
                                outdated_returns, unchanged_returns, return_open, reviewed_commit, reviewed_change)
SELECT @task_id::uuid, unnest(@step_keys::text[]), unnest(@visits::int[]), unnest(@failures::int[]), unnest(@interruptions::int[]),
       -- An empty text is a step without an approval.
       NULLIF(unnest(@approval_identities::text[]), ''), NULLIF(unnest(@approval_outcomes::text[]), ''),
       unnest(@conflict_returns::int[]), unnest(@conflict_rounds::boolean[]),
       unnest(@outdated_returns::int[]), unnest(@unchanged_returns::int[]), unnest(@return_opens::boolean[]),
       NULLIF(unnest(@reviewed_commits::text[]), ''), NULLIF(unnest(@reviewed_changes::text[]), '')
ON CONFLICT (task_id, step_key) DO UPDATE
SET visits = EXCLUDED.visits, failures = EXCLUDED.failures, interruptions = EXCLUDED.interruptions,
    approval_identity = EXCLUDED.approval_identity,
    approval_outcome = EXCLUDED.approval_outcome, conflict_returns = EXCLUDED.conflict_returns,
    conflict_round = EXCLUDED.conflict_round, outdated_returns = EXCLUDED.outdated_returns,
    unchanged_returns = EXCLUDED.unchanged_returns, return_open = EXCLUDED.return_open,
    reviewed_commit = EXCLUDED.reviewed_commit, reviewed_change = EXCLUDED.reviewed_change, updated_at = now();

-- name: DeleteCountersExcept :exec
DELETE FROM task_step_counters
WHERE task_id = @task_id AND step_key <> ALL (@step_keys::text[]);

-- name: GetOpenRequest :one
SELECT id, task_id, step_key, kind, instruction, outcomes, created_at
FROM human_requests
WHERE task_id = @task_id AND closed_at IS NULL;

-- name: GetOpenRequestByID :one
SELECT id, task_id, step_key, kind, outcomes
FROM human_requests
WHERE id = @id AND closed_at IS NULL;

-- name: RenewApprovalRequest :exec
-- A new ID refuses the answers to the text before. The row stays, so the waiting time runs on.
UPDATE human_requests
SET id = uuidv7(), updated_at = now()
WHERE task_id = @task_id AND closed_at IS NULL AND kind = 'approval';

-- name: InsertRequest :exec
INSERT INTO human_requests (id, task_id, step_key, kind, instruction, outcomes)
VALUES (@id, @task_id, @step_key, @kind, @instruction, @outcomes);

-- name: InsertRequestQuestions :exec
INSERT INTO human_request_questions (request_id, question_id, position, title, body, recommended, kind, options, recommended_options)
SELECT @request_id::uuid, t.question_id, t.position, t.title, t.body, NULLIF(t.recommended, ''), t.kind, t.options,
       ARRAY(SELECT jsonb_array_elements_text(t.recommended_options))
FROM (
    SELECT unnest(@question_ids::text[]) AS question_id, unnest(@positions::int[]) AS position,
           unnest(@titles::text[]) AS title, unnest(@bodies::text[]) AS body,
           unnest(@recommended::text[]) AS recommended, unnest(@kinds::text[]) AS kind,
           unnest(@options::jsonb[]) AS options, unnest(@recommended_options::jsonb[]) AS recommended_options
) AS t;

-- name: ListRequestQuestions :many
SELECT question_id, title, body, recommended, kind, options, recommended_options
FROM human_request_questions
WHERE request_id = @request_id
ORDER BY position;

-- name: CloseRequest :one
UPDATE human_requests
SET closed_at = now(), resolution = @resolution, outcome = @outcome, answered_by_user_id = @user_id,
    by_orchestrator = @by_orchestrator, updated_at = now()
WHERE id = @id AND closed_at IS NULL
RETURNING resolution, created_at, closed_at;

-- The time a request waited for a person: the stays of its task that wait for a
-- person, cut to the creation and the closing of the request. An open stay ends
-- with the request. stays is 0 when the request never was a person's, which is
-- not the same as a wait of 0 seconds.
-- name: SumPersonStays :one
SELECT count(*) AS stays,
       COALESCE(sum(extract(epoch FROM LEAST(ended_at, @closed_at::timestamptz) - GREATEST(started_at, @opened_at::timestamptz))), 0)::float8 AS seconds
FROM task_stays
WHERE task_id = @task_id AND state = 'active' AND step_status = 'waiting_for_person' AND audience = 'person'
  AND started_at < @closed_at::timestamptz AND (ended_at IS NULL OR ended_at > @opened_at::timestamptz);

-- name: InsertCheck :exec
INSERT INTO checks (id, task_id, runner_id, step_key, action, timeout_seconds)
VALUES (@id, @task_id, @runner_id, @step_key, @action, @timeout_seconds);

-- name: GetPendingCheckID :one
SELECT id
FROM checks
WHERE task_id = @task_id AND state = 'pending';

-- Whether the runner of a task takes no work and got no pending check of it, so
-- that a person may move the task while it waits.
-- name: TaskCanLeavePausedRunner :one
SELECT EXISTS (
    SELECT 1
    FROM tasks t
    JOIN runners r ON r.id = t.runner_id
    WHERE t.id = @task_id AND r.deleted_at IS NULL AND NOT r.takes_work
      AND NOT EXISTS (SELECT 1 FROM checks c WHERE c.task_id = t.id AND c.state = 'pending' AND c.sent_at IS NOT NULL)
)::boolean AS can_leave;

-- Why the runner of a task did not start its last run, with a row only while
-- the task stays with it because an automatic move never widens read access: it
-- waits, no run of it ever started, and its runner takes work, gives its agents
-- no read access and lost a start. A runner that is paused or outside its hours
-- is left to TaskCanLeavePausedRunner.
-- name: TaskKeptOnRunner :one
SELECT coalesce(l.failure_detail, '')::text AS reason
FROM tasks t
JOIN runners r ON r.id = t.runner_id
JOIN sessions s ON s.task_id = t.id AND s.runner_id = r.id
JOIN runs l ON l.session_id = s.id AND l.state = 'lost'
WHERE t.id = @task_id AND t.state = 'active' AND t.step_status = 'waiting'
  AND r.deleted_at IS NULL AND r.takes_work AND NOT r.read_access
  AND NOT EXISTS (SELECT 1 FROM runs started JOIN sessions of_task ON of_task.id = started.session_id
                  WHERE of_task.task_id = t.id AND started.started_at IS NOT NULL)
ORDER BY l.write_order DESC, l.created_at DESC, l.id DESC
LIMIT 1;

-- name: GetCheckLimit :one
SELECT limited_until
FROM checks
WHERE task_id = @task_id AND state = 'pending' AND limited_until > now();

-- name: CancelCheck :exec
UPDATE checks
SET state = 'canceled', updated_at = now()
WHERE id = @id AND state = 'pending';

-- name: SetCheckRepeating :one
UPDATE checks
SET repeating_checks = sqlc.narg('names')::text[], updated_at = now()
WHERE id = @id AND state = 'pending' AND repeating_checks IS DISTINCT FROM sqlc.narg('names')::text[]
RETURNING task_id;

-- name: GetRepeatingChecks :one
SELECT repeating_checks
FROM checks
WHERE task_id = @task_id AND state = 'pending';

-- name: InsertComment :one
INSERT INTO comments (task_id, kind, code, user_id, step_key, step_name, outcome, run_id, body, return_reason, by_orchestrator)
VALUES (@task_id, @kind, @code, @user_id, @step_key, @step_name, @outcome, @run_id, @body, sqlc.narg('return_reason'), @by_orchestrator)
RETURNING id, task_id, kind, code, user_id, step_key, step_name, outcome, run_id, body, created_at, updated_at, return_reason, by_orchestrator;

-- name: ListComments :many
SELECT c.id, c.task_id, c.kind, c.code, c.user_id, c.step_key, c.step_name, c.outcome, c.run_id, c.body, c.created_at, c.by_orchestrator,
       u.github_login AS user_login, u.name AS user_name, u.avatar_url AS user_avatar_url
FROM comments c
LEFT JOIN users u ON u.id = c.user_id
WHERE c.task_id = @task_id AND (NOT @has_cursor::boolean OR c.id > @after_id::uuid)
ORDER BY c.id
LIMIT @page_size::int;

-- name: GetCommentWithUser :one
SELECT c.id, c.task_id, c.kind, c.code, c.user_id, c.step_key, c.step_name, c.outcome, c.run_id, c.body, c.created_at, c.by_orchestrator,
       u.github_login AS user_login, u.name AS user_name, u.avatar_url AS user_avatar_url
FROM comments c
LEFT JOIN users u ON u.id = c.user_id
WHERE c.id = @id;

-- name: EndSessionsOfTask :exec
UPDATE sessions
SET ended = true, updated_at = now()
WHERE task_id = @task_id AND NOT ended;

-- name: GetRunRunner :one
SELECT r.id AS run_id, s.runner_id, r.state
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE r.id = @run_id;

-- The keys of one page of the inbox: what waits, tasks, open proposals of the
-- orchestrator and open caught secrets in one order. A caught secret ranks as
-- urgent and waits for a person. A proposal on a task that waits for a person
-- already adds no row: the row of the task stands for it.
-- name: ListInbox :many
SELECT items.kind::text AS kind, items.id::uuid AS id, items.place::int AS place, items.since::timestamptz AS since
FROM (
    SELECT 'task' AS kind, t.id,
           (CASE WHEN t.priority_rank = 0 THEN -1 ELSE g.group_number + t.priority_rank - 2 END)::int AS place,
           COALESCE(t.attention_at, t.step_entered_at, t.updated_at) AS since
    FROM tasks t
    JOIN project_group_numbers g ON g.project_id = t.project_id
    WHERE (t.state = 'needs_attention' OR (t.state = 'active' AND t.step_status = 'waiting_for_person'))
      AND (@audience::text = 'all' OR t.attention_audience = @audience)
    UNION ALL
    SELECT 'proposal', l.id,
           (CASE WHEN t.priority_rank = 0 THEN -1
                 ELSE COALESCE(g.group_number, (SELECT max(position) FROM priority_groups), 1) + COALESCE(t.priority_rank, 2) - 2 END)::int,
           l.created_at
    FROM orchestrator_log l
    LEFT JOIN tasks t ON t.id = l.task_id
    LEFT JOIN project_group_numbers g ON g.project_id = t.project_id
    WHERE l.state = 'proposed' AND @proposals::boolean AND @audience::text IN ('all', 'person')
      AND NOT COALESCE((t.state = 'needs_attention' OR (t.state = 'active' AND t.step_status = 'waiting_for_person'))
                       AND t.attention_audience = 'person', false)
    UNION ALL
    SELECT 'secret', s.id, -1, s.caught_at
    FROM caught_secrets s
    WHERE s.closed_at IS NULL AND @secrets::boolean AND @audience::text IN ('all', 'person')
) items
WHERE (items.place, items.since, items.id) > (@after_place::int, @after_since::timestamptz, @after_id::uuid)
ORDER BY items.place, items.since, items.id
LIMIT @page_size::int;

-- name: CountInbox :one
SELECT ((SELECT count(*)
         FROM tasks
         WHERE (state = 'needs_attention' OR (state = 'active' AND step_status = 'waiting_for_person'))
           AND (@audience::text = 'all' OR attention_audience = @audience))
      + (SELECT count(*)
         FROM orchestrator_log l
         LEFT JOIN tasks t ON t.id = l.task_id
         WHERE l.state = 'proposed' AND @proposals::boolean AND @audience::text IN ('all', 'person')
           AND NOT COALESCE((t.state = 'needs_attention' OR (t.state = 'active' AND t.step_status = 'waiting_for_person'))
                            AND t.attention_audience = 'person', false))
      + (SELECT count(*)
         FROM caught_secrets
         WHERE closed_at IS NULL AND @secrets::boolean AND @audience::text IN ('all', 'person')))::bigint AS items;

-- The tasks of a page of the inbox. open_proposals counts what the row of a
-- task that waits for a person stands for besides itself.
-- name: ListInboxTasks :many
SELECT t.id, t.number, t.project_id, t.title, t.priority, t.state, t.step_key, t.step_status, t.current_run_id,
       t.suggestion_target, t.attention_reason, t.runner_id, t.created_by, t.initiative_id, t.updated_at,
       t.attention_audience, t.passed_on_reason, t.person_reason, t.no_reaction_since, t.attention_level, t.target_release, t.released_in, p.name AS project_name,
       COALESCE(t.attention_at, t.step_entered_at, t.updated_at)::timestamptz AS waiting_since,
       hr.kind AS human_kind,
       (SELECT count(*) FROM orchestrator_log l
        WHERE l.task_id = t.id AND l.state = 'proposed' AND @proposals::boolean AND t.attention_audience = 'person') AS open_proposals
FROM tasks t
JOIN projects p ON p.id = t.project_id
LEFT JOIN human_requests hr ON hr.task_id = t.id AND hr.closed_at IS NULL
WHERE t.id = ANY(@ids::uuid[])
  AND (t.state = 'needs_attention' OR (t.state = 'active' AND t.step_status = 'waiting_for_person'));

-- The IDs of the waiting items the orchestrator has.
-- name: ListOrchestratorItems :many
SELECT id FROM tasks
WHERE attention_audience = 'orchestrator'
  AND (state = 'needs_attention' OR (state = 'active' AND step_status = 'waiting_for_person'));

-- The caught secrets of a page of the inbox.
-- name: ListInboxSecrets :many
SELECT c.id, c.task_id, c.source, c.name, r.name AS runner, c.caught_at
FROM caught_secrets c
JOIN runners r ON r.id = c.runner_id
WHERE c.id = ANY(@ids::uuid[]) AND c.closed_at IS NULL;

-- name: GetCaughtSecretForUpdate :one
SELECT c.source, c.task_id, c.closed_at, t.project_id
FROM caught_secrets c
LEFT JOIN tasks t ON t.id = c.task_id
WHERE c.id = @id
FOR UPDATE OF c;

-- name: CloseCaughtSecret :exec
UPDATE caught_secrets
SET closed_at = now(), closed_by_user_id = @user_id::uuid, resolution = @resolution::text, updated_at = now()
WHERE id = @id;

-- name: ListInboxDone :many
SELECT t.id, t.number, t.project_id, t.title, t.priority, t.state, t.step_key, t.step_status, t.current_run_id,
       t.suggestion_target, t.attention_reason, t.runner_id, t.created_by, t.initiative_id, t.updated_at, t.priority_rank,
       t.target_release, t.released_in, p.name AS project_name,
       t.state_changed_at AS done_at
FROM tasks t
JOIN projects p ON p.id = t.project_id
WHERE t.state = 'done' AND t.done_acknowledged_at IS NULL
  AND (NOT @has_cursor::boolean OR (t.state_changed_at, t.id) < (@before_at::timestamptz, @before_id::uuid))
ORDER BY t.state_changed_at DESC, t.id DESC
LIMIT @page_size::int;

-- name: CountInboxDone :one
SELECT count(*)
FROM tasks
WHERE state = 'done' AND done_acknowledged_at IS NULL;

-- name: AcknowledgeDoneTask :one
UPDATE tasks SET done_acknowledged_at = COALESCE(done_acknowledged_at, now())
WHERE id = @id AND state = 'done'
RETURNING id, project_id, done_acknowledged_at;

-- name: AcknowledgeAllDoneTasks :many
UPDATE tasks SET done_acknowledged_at = now()
WHERE state = 'done' AND done_acknowledged_at IS NULL
RETURNING id, project_id;

-- name: BoardCounts :many
SELECT state, step_key, count(*) AS tasks
FROM tasks
WHERE tasks.project_id = @project_id
  AND (sqlc.narg('release')::text IS NULL
       OR released_in = sqlc.narg('release')::text
       OR (target_release = sqlc.narg('release')::text
           AND (released_in IS NULL OR NOT EXISTS (
               SELECT 1 FROM project_releases r
               WHERE r.project_id = tasks.project_id AND r.version = sqlc.narg('release')::text))))
GROUP BY state, step_key;

-- One lateral query per column keeps the work bounded: the index of the
-- board gives each column its first 50 tasks without sorting the rest.
-- name: BoardTasks :many
SELECT t.id, t.number, t.project_id, t.title, t.priority, t.state, t.step_key, t.step_status,
       t.current_run_id, t.suggestion_target, t.attention_reason, t.runner_id, t.created_by, t.initiative_id, t.updated_at, t.attention_audience, t.passed_on_reason, t.person_reason, t.no_reaction_since, t.target_release, t.released_in
FROM (
    SELECT s AS col_state, ''::text AS col_step FROM unnest(@states::text[]) AS s
    UNION ALL
    SELECT 'active', k FROM unnest(@step_keys::text[]) AS k
) cols
CROSS JOIN LATERAL (
    SELECT id, number, project_id, title, priority, priority_rank, state, step_key, step_status, current_run_id,
           suggestion_target, attention_reason, runner_id, created_by, initiative_id, updated_at, attention_audience, passed_on_reason, person_reason, no_reaction_since, target_release, released_in
    FROM tasks
    WHERE tasks.project_id = @project_id AND state = cols.col_state AND (cols.col_step = '' OR step_key = cols.col_step)
    AND (sqlc.narg('release')::text IS NULL
           OR released_in = sqlc.narg('release')::text
           OR (target_release = sqlc.narg('release')::text
               AND (released_in IS NULL OR NOT EXISTS (
                   SELECT 1 FROM project_releases r
                   WHERE r.project_id = tasks.project_id AND r.version = sqlc.narg('release')::text))))
    ORDER BY priority_rank, id
    LIMIT 50
) t
ORDER BY cols.col_state, cols.col_step, t.priority_rank, t.id;

-- The counts and the first 50 cards of each column of a board with a search, in
-- one query. An active task on a step the workflow no longer has is left out, as
-- on the board without a search.
-- name: SearchBoard :many
WITH found AS MATERIALIZED (
    SELECT n.id, 0::int AS match_rank
    FROM tasks n
    WHERE n.number = sqlc.narg('number')::bigint
    UNION ALL
    SELECT s.task_id,
           CASE WHEN lower(t.title) LIKE ALL (string_to_array(lower(array_to_string(@words::text[], E'\n')), E'\n'))
                THEN 1 ELSE 2 END
    FROM task_search s
    JOIN tasks t ON t.id = s.task_id
    WHERE s.body LIKE lower(@longest::text)
      AND s.body LIKE ALL (string_to_array(lower(array_to_string(@rest::text[], E'\n')), E'\n'))
      AND t.number IS DISTINCT FROM sqlc.narg('number')::bigint
), matched AS (
    SELECT tasks.id, tasks.number, tasks.project_id, tasks.title, tasks.priority, tasks.priority_rank, tasks.state,
           tasks.step_key, tasks.step_status, tasks.current_run_id, tasks.suggestion_target, tasks.attention_reason,
           tasks.runner_id, tasks.created_by, tasks.initiative_id, tasks.updated_at, tasks.attention_audience,
           tasks.passed_on_reason, tasks.person_reason, tasks.no_reaction_since, tasks.target_release, tasks.released_in, found.match_rank,
           CASE WHEN tasks.state = 'active' THEN tasks.step_key ELSE '' END AS column_step
    FROM found
    JOIN tasks ON tasks.id = found.id
    WHERE tasks.project_id = @project_id
      AND (tasks.state <> 'active' OR tasks.step_key = ANY(@step_keys::text[]))
      AND (sqlc.narg('release')::text IS NULL
         OR released_in = sqlc.narg('release')::text
         OR (target_release = sqlc.narg('release')::text
             AND (released_in IS NULL OR NOT EXISTS (
                 SELECT 1 FROM project_releases r
                 WHERE r.project_id = tasks.project_id AND r.version = sqlc.narg('release')::text))))
), numbered AS (
    SELECT matched.*,
           count(*) OVER (PARTITION BY matched.state, matched.column_step) AS column_tasks,
           row_number() OVER (PARTITION BY matched.state, matched.column_step
                              ORDER BY matched.match_rank, matched.priority_rank, matched.id) AS place
    FROM matched
)
SELECT id, number, project_id, title, priority, state, step_key, step_status, current_run_id, suggestion_target,
       attention_reason, runner_id, created_by, initiative_id, updated_at, attention_audience, passed_on_reason, person_reason, no_reaction_since,
       target_release, released_in, column_tasks
FROM numbered
WHERE place <= 50
ORDER BY state, column_step, place;

-- No row changes when the scheduler already is in that state.
-- name: SetSchedulerPaused :execrows
UPDATE settings SET scheduler_paused = @paused, updated_at = now() WHERE singleton AND scheduler_paused <> @paused;

-- name: ListRunnerSlots :many
SELECT r.id, c.account, c.login, r.takes_work, c.agent_type, c.slots, c.sign_in_state, c.sign_in_kind
FROM runners r
JOIN runner_capacities c ON c.runner_id = r.id
WHERE r.deleted_at IS NULL
ORDER BY r.id, c.agent_type, c.login, c.account;

-- name: CountLiveRunsByAgentType :many
SELECT s.agent_type, count(*) AS running
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE r.state IN ('starting', 'running')
GROUP BY s.agent_type;

-- name: ListActiveLimitPauses :many
SELECT account, agent_type, paused_until
FROM limit_pauses
WHERE paused_until > @now::timestamptz
ORDER BY account, agent_type;

-- name: CountRunningTasks :one
SELECT count(*) FROM tasks WHERE state = 'active' AND step_status IN ('running', 'checking');

-- name: CountWaitingTasks :one
-- A task held by a dependency does not wait for a runner.
SELECT count(*) FROM tasks
WHERE state = 'active' AND step_status = 'waiting'
  AND NOT EXISTS (SELECT 1 FROM held_tasks h WHERE h.task_id = tasks.id);

-- name: ListTasksOfWorkflow :many
SELECT t.id
FROM tasks t
JOIN projects p ON p.id = t.project_id
WHERE COALESCE(t.workflow_id, p.workflow_id) = @workflow_id::uuid AND t.state = 'active';

-- name: ListActiveTasksOfProject :many
SELECT id FROM tasks WHERE project_id = @project_id AND state = 'active';

-- name: SetTaskBranch :execrows
UPDATE tasks SET branch = @branch, pushed_commit = NULL, updated_at = now()
WHERE id = @id AND NOT branch_pushed AND push_confirmed_run IS NULL AND push_confirmed_commit IS NULL AND pull_request_url IS NULL;

-- name: MarkTaskBranchPushed :exec
UPDATE tasks SET branch_pushed = true WHERE id = @id AND NOT branch_pushed;

-- name: TaskBranchTaken :one
SELECT EXISTS (
    SELECT 1 FROM tasks WHERE project_id = @project_id AND branch = @branch AND id <> @except_id
);

-- A person changes the name only while no run uses it.
-- name: SetTaskBranchIdle :execrows
UPDATE tasks SET branch = @branch, pushed_commit = NULL, updated_at = now()
WHERE tasks.id = @id AND NOT branch_pushed AND current_run_id IS NULL
  AND push_confirmed_run IS NULL AND push_confirmed_commit IS NULL AND pull_request_url IS NULL
  AND NOT EXISTS (SELECT 1 FROM runs r JOIN sessions s ON s.id = r.session_id
                  WHERE s.task_id = tasks.id AND r.state IN ('starting', 'running'));

-- name: ListBoardSteps :many
-- The names of steps that the newest revision of the workflow of the project
-- lacks, from the revisions the active tasks of the project on them walk. The
-- newest one counts.
SELECT DISTINCT ON (t.step_key) t.step_key::text AS step_key, (s.step ->> 'name')::text AS name, (s.step ->> 'type')::text AS type
FROM tasks t
JOIN projects p ON p.id = t.project_id
JOIN workflows w ON w.id = COALESCE(t.workflow_id, p.workflow_id)
JOIN workflow_revisions r ON r.id = COALESCE(t.workflow_revision_id, w.revision_id)
CROSS JOIN jsonb_array_elements(r.document -> 'steps') AS s(step)
WHERE t.project_id = @project_id AND t.state = 'active' AND t.step_key = ANY(@step_keys::text[])
  AND s.step ->> 'key' = t.step_key
ORDER BY t.step_key, r.created_at DESC, r.id DESC
LIMIT 100;

-- name: ListOpenProjectTasks :many
-- The other tasks of a project that are being worked on, for the brief.
SELECT number, title, state, step_key, step_status, pull_request_url, branch
FROM tasks
WHERE project_id = @project_id
  AND id <> @exclude_id
  AND state IN ('active', 'needs_attention')
ORDER BY state_changed_at DESC, id DESC
LIMIT @max_rows;

-- name: CountOpenProjectTasks :one
SELECT count(*)::bigint
FROM tasks
WHERE project_id = @project_id
  AND id <> @exclude_id
  AND state IN ('active', 'needs_attention');

-- name: ListRecentlyDoneProjectTasks :many
SELECT number, title, pull_request_url, state_changed_at
FROM tasks
WHERE project_id = @project_id
  AND state = 'done'
ORDER BY state_changed_at DESC, id DESC
LIMIT @max_rows;

-- name: ListOpenTaskTitles :many
-- The open tasks whose titles a new title is compared with, with closed also
-- the closed tasks that take repeats. A nil project means every project.
-- @exclude_ids must not be NULL.
SELECT t.id, t.number, t.project_id, t.title, t.state, t.step_key, t.pull_request_url
FROM tasks t
JOIN projects p ON p.id = t.project_id
WHERE NOT p.archived
  AND (t.state IN ('new', 'backlog', 'active', 'needs_attention')
       OR (@closed::boolean AND EXISTS (SELECT 1 FROM tasks_taking_reports r WHERE r.task_id = t.id)))
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id')::uuid)
  AND t.id <> ALL(@exclude_ids::uuid[]);

-- Whether a task waits only for paused runners: as waiting_tasks says while it
-- waits, and on a check step while its runner is paused and got no check of it.
-- name: TaskWaitsForPausedRunner :one
SELECT (
    EXISTS (SELECT 1 FROM waiting_tasks w WHERE w.task_id = t.id AND w.paused)
    OR (t.state = 'active' AND t.step_status = 'checking'
        AND CASE WHEN t.runner_id IS NOT NULL
            THEN EXISTS (SELECT 1 FROM runners r WHERE r.id = t.runner_id AND r.deleted_at IS NULL AND NOT r.takes_work)
                 AND NOT EXISTS (SELECT 1 FROM checks c WHERE c.task_id = t.id AND c.state = 'pending' AND c.sent_at IS NOT NULL)
            ELSE coalesce((SELECT NOT bool_or(r.takes_work)
                           FROM runners r
                           WHERE r.deleted_at IS NULL
                             AND (NOT EXISTS (SELECT 1 FROM project_runners pr WHERE pr.project_id = t.project_id)
                                  OR EXISTS (SELECT 1 FROM project_runners pr WHERE pr.project_id = t.project_id AND pr.runner_id = r.id))),
                          false)
        END)
)::boolean AS paused
FROM tasks t
WHERE t.id = @id;

-- Why a waiting task got no run, and whether it stays on its full runner because
-- its last started run did not succeed (see LastStartedRunStateOfTask).
-- name: TaskWait :one
SELECT s.reason,
       (s.reason = 'no_slot' AND t.runner_id IS NOT NULL AND coalesce((
            SELECT r.state FROM runs r
            JOIN sessions se ON se.id = r.session_id
            WHERE se.task_id = t.id AND r.started_at IS NOT NULL
            ORDER BY r.write_order DESC, r.created_at DESC, r.id DESC
            LIMIT 1), 'succeeded') <> 'succeeded')::boolean AS unpushed
FROM tasks t
JOIN task_stays s ON s.task_id = t.id AND s.ended_at IS NULL
WHERE t.id = @id AND t.state = 'active' AND t.step_status = 'waiting';

-- The server confirmed a push of the branch. The push may arrive although its
-- report never does.
-- name: MarkTaskPushConfirmed :exec
UPDATE tasks SET push_confirmed_run = @run_id, push_confirmed_commit = @commit_id WHERE id = @id;

-- name: ClearTaskPushConfirmed :exec
UPDATE tasks SET push_confirmed_run = NULL, push_confirmed_commit = NULL WHERE id = @id AND push_confirmed_run = @run_id AND push_confirmed_commit = @commit_id;

-- The keys of the steps that finished with a result for a task.
-- name: ListSucceededStepKeysOfTask :many
SELECT DISTINCT s.step_key
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE s.task_id = @task_id AND r.state = 'succeeded';

-- The state of the newest run of the task that was judged.
-- name: NewestJudgedRunStateOfTask :one
SELECT r.state FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE s.task_id = @task_id AND r.state IN ('succeeded', 'failed')
ORDER BY r.write_order DESC, r.created_at DESC, r.id DESC
LIMIT 1;

-- The lease of the task a run belongs to.
-- name: GetRunTaskLease :one
SELECT t.id AS task_id, t.lease
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN tasks t ON t.id = s.task_id
WHERE r.id = @run_id;

-- A report with an old lease changes nothing.
-- name: SetTaskPushedCommit :exec
UPDATE tasks SET pushed_commit = @commit::text WHERE id = @id AND lease = @lease;

-- The succeeded run of a task that ended last. Opinion runs have no task_id in
-- their session, so they do not count.
-- name: LastFinishedRunOfTask :one
SELECT COALESCE(s.step_key, '')::text AS step_key,
       COALESCE(s.step_name, s.step_key, '')::text AS step_name,
       r.ended_at::timestamptz AS ended_at,
       r.workflow_id, r.workflow_revision, r.release, r.rules_hash
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE s.task_id = @task_id::uuid AND r.state = 'succeeded' AND r.ended_at IS NOT NULL
ORDER BY r.ended_at DESC, r.id DESC
LIMIT 1;

-- name: HasPreReviewReturn :one
SELECT EXISTS (
    SELECT 1 FROM comments
    WHERE task_id = @task_id AND kind = 'system' AND code = 'pre_review_return'
      AND split_part(body, E'\n', 1) = @tips::text
);

-- name: ListTemporaryBranches :many
SELECT id, number FROM tasks
WHERE number > sqlc.arg(after_number)::bigint AND branch LIKE 'windkraft/%' AND NOT branch_pushed AND current_run_id IS NULL
  AND push_confirmed_run IS NULL AND push_confirmed_commit IS NULL AND pull_request_url IS NULL
  AND state NOT IN ('done', 'canceled')
  AND NOT EXISTS (SELECT 1 FROM runs r JOIN sessions s ON s.id = r.session_id
                  WHERE s.task_id = tasks.id AND r.state IN ('starting', 'running'))
ORDER BY number LIMIT 100;
