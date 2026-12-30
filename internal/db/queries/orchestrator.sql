-- SPDX-License-Identifier: Elastic-2.0

-- name: GetOrchestrator :one
SELECT singleton, mode, token_hash, token_created_at, token_created_by, token_last_used_at, created_at, updated_at,
       no_reaction_minutes, failed_turns, not_reacting_since, not_reacting_cause
FROM orchestrator WHERE singleton;

-- An action holds the row, so the mode and the authority cannot change under it.
-- name: GetOrchestratorForShare :one
SELECT singleton, mode, token_hash, token_created_at, token_created_by, token_last_used_at, created_at, updated_at,
       no_reaction_minutes, failed_turns, not_reacting_since, not_reacting_cause
FROM orchestrator WHERE singleton FOR SHARE;

-- name: EnsureOrchestrator :exec
INSERT INTO orchestrator (singleton) VALUES (true) ON CONFLICT DO NOTHING;

-- name: GetOrchestratorForUpdate :one
SELECT singleton, mode, token_hash, token_created_at, token_created_by, token_last_used_at, created_at, updated_at,
       no_reaction_minutes, failed_turns, not_reacting_since, not_reacting_cause
FROM orchestrator WHERE singleton FOR UPDATE;

-- name: SetOrchestratorMode :exec
UPDATE orchestrator SET mode = @mode, updated_at = now() WHERE singleton;

-- name: SetOrchestratorToken :exec
UPDATE orchestrator
SET token_hash = @token_hash, token_created_at = now(), token_created_by = @created_by, token_last_used_at = NULL,
    updated_at = now()
WHERE singleton;

-- name: DeleteOrchestratorToken :exec
UPDATE orchestrator
SET token_hash = NULL, token_created_at = NULL, token_created_by = NULL, token_last_used_at = NULL, updated_at = now()
WHERE singleton;

-- name: TouchOrchestratorToken :exec
UPDATE orchestrator SET token_last_used_at = now()
WHERE singleton AND (token_last_used_at IS NULL OR token_last_used_at < now() - interval '1 minute');

-- name: ListOrchestratorAuthority :many
SELECT key, mode FROM orchestrator_authority ORDER BY key LIMIT 100;

-- name: SetOrchestratorAuthority :exec
INSERT INTO orchestrator_authority (key, mode) VALUES (@key, @mode)
ON CONFLICT (key) DO UPDATE SET mode = @mode, updated_at = now();

-- name: DeleteOrchestratorAuthority :exec
DELETE FROM orchestrator_authority WHERE key = @key;

-- name: InsertOrchestratorEntry :one
INSERT INTO orchestrator_log (source, key, operation, task_id, workflow_id, run_id, request, dedupe, before, result,
                              reason, state, detail, decided_by, decided_at, rule_id, project_id, runner_id)
VALUES (@source, @key, @operation, @task_id, @workflow_id, @run_id, @request, @dedupe, @before, @result,
        @reason, @state, @detail, @decided_by, @decided_at, sqlc.narg('rule_id'), sqlc.narg('project_id'),
        sqlc.narg('runner_id'))
ON CONFLICT (dedupe) WHERE state = 'proposed' DO NOTHING
RETURNING id;

-- name: GetOpenProposalID :one
SELECT id FROM orchestrator_log WHERE dedupe = @dedupe AND state = 'proposed';

-- name: GetOrchestratorEntry :one
SELECT sqlc.embed(l), t.number AS task_number, t.title AS task_title, t.project_id AS task_project_id, t.state AS task_state,
       u.github_login AS decider_login, u.name AS decider_name, u.avatar_url AS decider_avatar_url
FROM orchestrator_log l
LEFT JOIN tasks t ON t.id = l.task_id
LEFT JOIN users u ON u.id = l.decided_by
WHERE l.id = @id;

-- name: ListOrchestratorEntriesByIDs :many
SELECT sqlc.embed(l), t.number AS task_number, t.title AS task_title, t.project_id AS task_project_id, t.state AS task_state,
       u.github_login AS decider_login, u.name AS decider_name, u.avatar_url AS decider_avatar_url
FROM orchestrator_log l
LEFT JOIN tasks t ON t.id = l.task_id
LEFT JOIN users u ON u.id = l.decided_by
WHERE l.id = ANY(@ids::uuid[]);

-- The task a proposal is about, for its notification.
-- name: GetProposalTask :one
SELECT t.id, t.project_id, t.number, t.title,
       COALESCE((t.state = 'needs_attention' OR (t.state = 'active' AND t.step_status = 'waiting_for_person'))
                AND t.attention_audience = 'person', false)::boolean AS waits_for_person
FROM tasks t WHERE t.id = @id;

-- name: LockOrchestratorEntry :one
SELECT id FROM orchestrator_log WHERE id = @id FOR UPDATE;

-- name: ListOrchestratorEntries :many
SELECT sqlc.embed(l), t.number AS task_number, t.title AS task_title, t.project_id AS task_project_id, t.state AS task_state,
       u.github_login AS decider_login, u.name AS decider_name, u.avatar_url AS decider_avatar_url
FROM orchestrator_log l
LEFT JOIN tasks t ON t.id = l.task_id
LEFT JOIN users u ON u.id = l.decided_by
WHERE (sqlc.narg('state')::text IS NULL OR l.state = sqlc.narg('state')::text)
  AND (sqlc.narg('key')::text IS NULL OR l.key = sqlc.narg('key')::text)
  AND (sqlc.narg('task_id')::uuid IS NULL OR l.task_id = sqlc.narg('task_id')::uuid)
  AND (NOT @has_cursor::boolean OR l.id < @after_id::uuid)
ORDER BY l.id DESC
LIMIT @page_size::int;

-- name: CountOpenProposals :one
SELECT count(*) FROM orchestrator_log WHERE state = 'proposed';

-- name: SetOrchestratorEntryState :exec
UPDATE orchestrator_log
SET state = @state, detail = COALESCE(sqlc.narg('detail')::text, detail),
    before = COALESCE(sqlc.narg('before')::jsonb, before), result = COALESCE(sqlc.narg('result')::jsonb, result),
    run_id = COALESCE(sqlc.narg('run_id')::uuid, run_id), task_id = COALESCE(sqlc.narg('task_id')::uuid, task_id),
    decided_by = COALESCE(sqlc.narg('decided_by')::uuid, decided_by),
    decided_at = CASE WHEN sqlc.narg('decided_by')::uuid IS NULL THEN decided_at ELSE now() END,
    answered_at = CASE WHEN state = 'proposed' AND sqlc.narg('decided_by')::uuid IS NOT NULL THEN now() ELSE answered_at END,
    comment = COALESCE(sqlc.narg('comment')::text, comment), rule_id = COALESCE(sqlc.narg('rule_id')::uuid, rule_id),
    updated_at = now()
WHERE id = @id;

-- Whether a check merged the pull request of a task since a time.
-- name: MergedSince :one
SELECT EXISTS (
    SELECT 1 FROM checks
    WHERE task_id = @task_id AND action IN ('merge_pull_request', 'wait_for_merge') AND outcome = 'ok'
      AND finished_at >= @since::timestamptz
);

-- name: TaskHasRuns :one
SELECT EXISTS (
    SELECT 1 FROM sessions s JOIN runs r ON r.session_id = s.id WHERE s.task_id = @task_id
);

-- name: GetRunTask :one
SELECT s.task_id, r.state FROM runs r JOIN sessions s ON s.id = r.session_id WHERE r.id = @run_id;

-- name: GetUserLogin :one
SELECT github_login FROM users WHERE id = @id;

-- A task that takes the place of a canceled one points to it and keeps its limits.
-- name: LinkRestoredTask :exec
UPDATE tasks
SET parent_task_id = @parent_task_id, limit_cost_micros = @limit_cost_micros, limit_runs = @limit_runs,
    limit_run_seconds = @limit_run_seconds, limit_tokens = @limit_tokens, updated_at = now()
WHERE id = @id;

-- The names of what an entry mentions by ID.
-- name: OrchestratorNames :many
SELECT id, ('#' || number::text || ' ' || title)::text AS name FROM tasks WHERE tasks.id = ANY(@ids::uuid[])
UNION ALL SELECT id, name::text FROM projects WHERE projects.id = ANY(@ids::uuid[])
UNION ALL SELECT id, name::text FROM runners WHERE runners.id = ANY(@ids::uuid[])
UNION ALL SELECT id, name::text FROM workflows WHERE workflows.id = ANY(@ids::uuid[])
UNION ALL SELECT id, name::text FROM priority_groups WHERE priority_groups.id = ANY(@ids::uuid[]);

-- name: SetNoReactionMinutes :exec
UPDATE orchestrator SET no_reaction_minutes = @minutes, updated_at = now() WHERE singleton;

-- name: SetFailedTurns :exec
UPDATE orchestrator SET failed_turns = @failed_turns, updated_at = now() WHERE singleton;

-- name: SetNotReacting :exec
UPDATE orchestrator
SET not_reacting_cause = sqlc.narg('cause')::text, not_reacting_since = sqlc.narg('since')::timestamptz, updated_at = now()
WHERE singleton;

-- The open proposals of one operation, locked for a change of their request.
-- name: LockOpenProposalsOf :many
SELECT * FROM orchestrator_log WHERE state = 'proposed' AND operation = @operation ORDER BY id FOR UPDATE;

-- name: SetOrchestratorEntryRequest :exec
UPDATE orchestrator_log SET request = @request, dedupe = @dedupe, updated_at = now() WHERE id = @id;

-- What a person did with the orchestrator, per day of a time zone, for the
-- folded line of a day.
-- name: CountLogByDay :many
SELECT (date_trunc('day', created_at AT TIME ZONE @time_zone::text))::date AS day, key, operation,
       COALESCE(request ->> 'outcome', '')::text AS outcome, count(*) AS actions
FROM orchestrator_log
WHERE state IN ('done', 'taken_back')
  AND created_at >= @from_time::timestamptz AND created_at < @to_time::timestamptz
GROUP BY 1, 2, 3, 4
ORDER BY 1, 2, 3, 4;
