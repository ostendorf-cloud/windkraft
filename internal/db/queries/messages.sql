-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertMessage :one
INSERT INTO messages (body, created_by_user_id)
VALUES (@body, @created_by_user_id)
RETURNING id;

-- name: GetMessage :one
SELECT m.id, m.body, m.created_by_user_id, m.state, m.run_id, m.attempts, m.action, m.task_id, t.number AS task_number,
       m.initiative_id, i.number AS initiative_number, m.comment, m.failure_detail, m.created_at, m.updated_at
FROM messages m
LEFT JOIN tasks t ON t.id = m.task_id
LEFT JOIN initiatives i ON i.id = m.initiative_id
WHERE m.id = @id;

-- name: ListMessagesOfUser :many
-- The messages of one person, newest first.
SELECT m.id, m.body, m.created_by_user_id, m.state, m.run_id, m.attempts, m.action, m.task_id, t.number AS task_number,
       m.initiative_id, i.number AS initiative_number, m.comment, m.failure_detail, m.created_at, m.updated_at
FROM messages m
LEFT JOIN tasks t ON t.id = m.task_id
LEFT JOIN initiatives i ON i.id = m.initiative_id
WHERE m.created_by_user_id = @user_id
  AND (NOT @has_cursor::boolean OR m.id < @after_id::uuid)
ORDER BY m.id DESC
LIMIT @page_size::int;

-- name: GetMessageForUpdate :one
SELECT id, body, created_by_user_id, state, run_id, attempts, action, task_id, initiative_id, comment, failure_detail, created_at, updated_at
FROM messages
WHERE id = @id
FOR UPDATE;

-- name: GetMessageOfRunForUpdate :one
SELECT id, body, created_by_user_id, state, run_id, attempts, action, task_id, initiative_id, comment, failure_detail, created_at, updated_at
FROM messages
WHERE run_id = @run_id
FOR UPDATE;

-- name: ListPendingMessages :many
-- The pending messages, oldest first.
SELECT id, body, created_by_user_id, created_at
FROM messages
WHERE state = 'pending'
ORDER BY id
LIMIT @page_size::int;

-- name: StartMessage :exec
UPDATE messages
SET state = 'running', run_id = @run_id, failure_detail = NULL, attempts = attempts + 1, updated_at = now()
WHERE id = @id AND state = 'pending';

-- name: RequeueMessage :exec
-- A message whose run did not start or failed once waits for its next run.
UPDATE messages
SET state = 'pending', failure_detail = @failure_detail,
    attempts = GREATEST(attempts - @refund::int, 0), updated_at = now()
WHERE id = @id AND state = 'running';

-- name: FailMessage :exec
UPDATE messages
SET state = 'failed', failure_detail = @failure_detail, comment = @comment, updated_at = now()
WHERE id = @id AND state IN ('pending', 'running');

-- name: SortMessage :exec
UPDATE messages
SET state = 'sorted', action = @action, task_id = @task_id, initiative_id = @initiative_id,
    comment = @comment, failure_detail = NULL, updated_at = now()
WHERE id = @id AND state = 'running';

-- name: RetryMessage :execrows
-- A failed message waits for a new run, which counts its attempts again.
UPDATE messages
SET state = 'pending', failure_detail = NULL, comment = NULL, attempts = 0, updated_at = now()
WHERE id = @id AND state = 'failed';

-- name: InsertMessageSession :one
INSERT INTO sessions (message_id, step_key, step_name, runner_id, account, login, agent_type, model, thinking)
VALUES (@message_id, @step_key, @step_name, @runner_id, @account, @login, @agent_type, @model, @thinking)
RETURNING id;

-- name: GetAliveMessageSession :one
SELECT id, runner_id, account, login, agent_type, model, thinking
FROM sessions
WHERE message_id = @message_id AND step_key = @step_key AND NOT ended;

-- name: ListOpenInitiativesForSort :many
-- The newest open chats, for the brief of a sorting.
SELECT id, number, title, idea, state
FROM initiatives
WHERE state NOT IN ('live', 'failed', 'canceled')
ORDER BY id DESC
LIMIT 50;

-- name: GetInitiativeIDByNumber :one
SELECT id FROM initiatives WHERE number = @number;
