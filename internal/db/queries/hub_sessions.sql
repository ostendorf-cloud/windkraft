-- SPDX-License-Identifier: Elastic-2.0

-- A session with the number and title of its task or the number of its initiative. Most recently active first.
-- name: ListSessions :many
SELECT s.id, s.task_id, t.number AS task_number, t.title AS task_title, s.initiative_id, i.number AS initiative_number, s.message_id,
       s.step_key, s.step_name, s.runner_id, n.name AS runner_name, s.account, s.agent_type, s.model, s.thinking, s.ended, s.created_at, s.updated_at
FROM sessions s
JOIN runners n ON n.id = s.runner_id
LEFT JOIN tasks t ON t.id = s.task_id
LEFT JOIN initiatives i ON i.id = s.initiative_id
WHERE (NOT @has_cursor::bool OR (s.updated_at, s.id) < (@after_time::timestamptz, @after_id::uuid))
  AND (@task_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR s.task_id = @task_id::uuid)
  AND (@runner_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR s.runner_id = @runner_id::uuid)
  AND (NOT @only_running::bool OR EXISTS (
        SELECT 1 FROM runs r WHERE r.session_id = s.id AND r.state IN ('starting', 'running')))
ORDER BY s.updated_at DESC, s.id DESC
LIMIT @page_size::int;

-- name: GetSessionWithTask :one
SELECT s.id, s.task_id, t.number AS task_number, t.title AS task_title, s.initiative_id, i.number AS initiative_number, s.message_id,
       s.step_key, s.step_name, s.runner_id, n.name AS runner_name, s.account, s.agent_type, s.model, s.thinking, s.ended, s.created_at, s.updated_at
FROM sessions s
JOIN runners n ON n.id = s.runner_id
LEFT JOIN tasks t ON t.id = s.task_id
LEFT JOIN initiatives i ON i.id = s.initiative_id
WHERE s.id = @id;

-- Runs of sessions, oldest first.
-- name: ListRunsOfSessions :many
SELECT id, session_id, attempt, state, outcome, failure, failure_detail, exit_code, cols, rows,
       recording_size, started_at, ended_at, created_at,
       usage_requests, usage_costed_requests, usage_input_tokens, usage_output_tokens,
       usage_cache_read_tokens, usage_cache_creation_tokens, usage_cost_micros, usage_models,
       skills_repository_url, skills_commit, workflow_id, workflow_version, release, rules_hash
FROM runs
WHERE session_id = ANY(@session_ids::uuid[])
ORDER BY session_id, attempt;

-- name: GetRun :one
SELECT id, session_id, attempt, state, outcome, failure, failure_detail, exit_code, cols, rows,
       recording_size, started_at, ended_at, created_at,
       usage_requests, usage_costed_requests, usage_input_tokens, usage_output_tokens,
       usage_cache_read_tokens, usage_cache_creation_tokens, usage_cost_micros, usage_models,
       skills_repository_url, skills_commit, workflow_id, workflow_version, release, rules_hash
FROM runs
WHERE id = @id;
