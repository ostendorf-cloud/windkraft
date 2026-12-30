-- SPDX-License-Identifier: Elastic-2.0

-- A session with the number and title of its task. A turn of a chat, from before
-- the chats became concept tasks, has the task with the id of its chat: a chat
-- without a project became none. Most recently active first.
-- name: ListSessions :many
SELECT s.id, t.id AS task_id, t.number AS task_number, t.title AS task_title, s.message_id,
       oj.round_id AS opinion_round_id, s.orchestrator_turn_id, s.usage_review_id,
       s.step_key, s.step_name, s.runner_id, n.name AS runner_name, s.account, s.agent_type, s.model, s.thinking, s.ended, s.created_at, s.updated_at
FROM sessions s
JOIN runners n ON n.id = s.runner_id
LEFT JOIN opinion_jobs oj ON oj.id = s.opinion_job_id
LEFT JOIN opinion_rounds o ON o.id = oj.round_id
LEFT JOIN tasks t ON t.id = COALESCE(s.task_id, o.task_id, s.initiative_id)
WHERE s.agent_type <> 'runner' AND (NOT @has_cursor::bool OR (s.updated_at, s.id) < (@after_time::timestamptz, @after_id::uuid))
  AND (@task_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR s.task_id = @task_id::uuid OR s.initiative_id = @task_id::uuid OR s.opinion_job_id = ANY(ARRAY(
        SELECT j.id FROM opinion_jobs j JOIN opinion_rounds rd ON rd.id = j.round_id WHERE rd.task_id = @task_id::uuid)))
  AND (@runner_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR s.runner_id = @runner_id::uuid)
  AND (NOT @only_running::bool OR EXISTS (
        SELECT 1 FROM runs r WHERE r.session_id = s.id AND r.state IN ('starting', 'running')))
  -- The same rules as ListProjectsOfSessions. The filter is here because the list is paged.
  AND (@project_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR EXISTS (
        SELECT 1
        FROM (SELECT 1) one
        LEFT JOIN messages m ON m.id = s.message_id
        JOIN tasks pt ON pt.id = COALESCE(s.task_id, m.task_id, m.initiative_id, o.task_id, s.initiative_id)
        WHERE pt.project_id = @project_id::uuid))
ORDER BY s.updated_at DESC, s.id DESC
LIMIT @page_size::int;

-- name: GetSessionWithTask :one
SELECT s.id, t.id AS task_id, t.number AS task_number, t.title AS task_title, s.message_id,
       oj.round_id AS opinion_round_id, s.orchestrator_turn_id, s.usage_review_id,
       s.step_key, s.step_name, s.runner_id, n.name AS runner_name, s.account, s.agent_type, s.model, s.thinking, s.ended, s.created_at, s.updated_at
FROM sessions s
JOIN runners n ON n.id = s.runner_id
LEFT JOIN opinion_jobs oj ON oj.id = s.opinion_job_id
LEFT JOIN opinion_rounds o ON o.id = oj.round_id
LEFT JOIN tasks t ON t.id = COALESCE(s.task_id, o.task_id, s.initiative_id)
WHERE s.id = @id AND s.agent_type <> 'runner';

-- Runs of sessions, oldest first.
-- name: ListRunsOfSessions :many
SELECT id, session_id, attempt, state, outcome, failure, failure_detail, exit_code, cols, rows,
       recording_size, started_at, ended_at, created_at,
       usage_requests, usage_costed_requests, usage_input_tokens, usage_output_tokens,
       usage_cache_read_tokens, usage_cache_creation_tokens, usage_cost_micros, usage_estimated_requests, usage_models,
       skills_repository_url, skills_commit, workflow_id, workflow_revision, release, rules_hash,
       brief_bytes, plugins, skills, command_output_chars, run_warning_tokens, run_stop_tokens, task_limit_tokens, usage_enabled, warning_tokens_used, stopped_by_token_limit, (SELECT s.agent_type FROM sessions s WHERE s.id=runs.session_id) AS agent_type
FROM runs
WHERE session_id = ANY(@session_ids::uuid[])
ORDER BY session_id, attempt;

-- name: GetRun :one
SELECT id, session_id, attempt, state, outcome, failure, failure_detail, exit_code, cols, rows,
       recording_size, started_at, ended_at, created_at,
       usage_requests, usage_costed_requests, usage_input_tokens, usage_output_tokens,
       usage_cache_read_tokens, usage_cache_creation_tokens, usage_cost_micros, usage_estimated_requests, usage_models,
       skills_repository_url, skills_commit, workflow_id, workflow_revision, release, rules_hash,
       brief_bytes, plugins, skills, command_output_chars, run_warning_tokens, run_stop_tokens, task_limit_tokens, usage_enabled, warning_tokens_used, stopped_by_token_limit, (SELECT s.agent_type FROM sessions s WHERE s.id=runs.session_id) AS agent_type
FROM runs
WHERE runs.id = @id;

-- The projects of sessions. A session of a task has the project of the task, so
-- has a run of an opinion round and an old turn of a chat. A sorting has that of
-- the task its message led to.
-- name: ListProjectsOfSessions :many
SELECT s.id AS session_id, p.id AS project_id, p.name
FROM sessions s
LEFT JOIN messages m ON m.id = s.message_id
LEFT JOIN opinion_jobs oj ON oj.id = s.opinion_job_id
LEFT JOIN opinion_rounds o ON o.id = oj.round_id
JOIN tasks t ON t.id = COALESCE(s.task_id, m.task_id, m.initiative_id, o.task_id, s.initiative_id)
JOIN projects p ON p.id = t.project_id
WHERE s.id = ANY(@session_ids::uuid[])
ORDER BY p.name, p.id;
