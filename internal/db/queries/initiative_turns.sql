-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertInitiativeMessage :one
INSERT INTO initiative_messages (initiative_id, body, created_by_user_id)
VALUES (@initiative_id, @body, @created_by_user_id)
RETURNING id, initiative_id, body, created_by_user_id, created_at, updated_at, write_order;

-- name: ListInitiativeMessages :many
-- The newest 200 messages for people, oldest first. The write order says which
-- is newer. Messages from before the upgrade all have 0 and go by their time.
SELECT id, body, created_by_user_id, created_at
FROM (
    SELECT m.id, m.body, m.created_by_user_id, m.created_at, m.write_order
    FROM initiative_messages m
    WHERE m.initiative_id = @initiative_id
    ORDER BY m.write_order DESC, m.created_at DESC, m.id DESC
    LIMIT 200
) newest
ORDER BY write_order, created_at, id;

-- name: ListInitiativeMessagesSince :many
-- The newest messages a turn has not read yet, newest first: those after the
-- input mark in the write order. While the mark is 0, a message from before the
-- upgrade is unread when it is newer than since.
SELECT m.id, m.body, m.created_by_user_id, u.github_login AS user_login, m.created_at
FROM initiative_messages m
JOIN users u ON u.id = m.created_by_user_id
WHERE m.initiative_id = @initiative_id
  AND (m.write_order > @input_order::bigint
       OR (m.write_order = 0 AND @input_order::bigint = 0 AND m.created_at > @since::timestamptz))
ORDER BY m.write_order DESC, m.created_at DESC, m.id DESC
LIMIT @page_size::int;

-- name: InsertPendingInitiativeTurn :execrows
-- A second trigger while a turn is pending merges into it.
INSERT INTO initiative_turns (initiative_id, trigger, state)
VALUES (@initiative_id, @trigger, 'pending')
ON CONFLICT (initiative_id) WHERE state = 'pending' DO NOTHING;

-- name: ListPendingInitiativeTurns :many
-- The pending turns whose initiative has no running turn, oldest first.
SELECT t.id, t.initiative_id, t.trigger, t.run_id, t.created_at
FROM initiative_turns t
WHERE t.state = 'pending'
  AND NOT EXISTS (SELECT 1 FROM initiative_turns r WHERE r.initiative_id = t.initiative_id AND r.state = 'running')
ORDER BY t.write_order, t.id
LIMIT @page_size::int;

-- name: GetInitiativeTurnForUpdate :one
SELECT id, initiative_id, trigger, state, run_id, input_until, brief_bytes, failure_detail, comment, attempts, created_at, updated_at, write_order, input_order
FROM initiative_turns
WHERE id = @id
FOR UPDATE;

-- name: GetInitiativeTurnOfRunForUpdate :one
SELECT id, initiative_id, trigger, state, run_id, input_until, brief_bytes, failure_detail, comment, attempts, created_at, updated_at, write_order, input_order
FROM initiative_turns
WHERE run_id = @run_id
FOR UPDATE;

-- name: GetLastInitiativeTurn :one
SELECT id, initiative_id, trigger, state, run_id, input_until, brief_bytes, failure_detail, comment, attempts, created_at, updated_at, write_order, input_order
FROM initiative_turns
WHERE initiative_id = @initiative_id
ORDER BY write_order DESC, id DESC
LIMIT 1;

-- name: GetInputMarkOfInitiative :one
-- What the successful turns have read: input_order in the write order, and
-- input_until for input from before the upgrade. 0 and the epoch without one.
SELECT COALESCE(max(input_order), 0)::bigint AS input_order,
       COALESCE(max(input_until), 'epoch'::timestamptz)::timestamptz AS input_until
FROM initiative_turns
WHERE initiative_id = @initiative_id AND state = 'succeeded';

-- name: StartInitiativeTurn :exec
UPDATE initiative_turns
SET state = 'running', run_id = @run_id, input_until = @input_until, input_order = nextval('write_order'),
    brief_bytes = @brief_bytes,
    failure_detail = NULL, attempts = attempts + 1, updated_at = now()
WHERE id = @id AND state = 'pending';

-- name: RequeueInitiativeTurn :exec
-- A turn whose run did not start or failed once waits for its next run.
UPDATE initiative_turns
SET state = 'pending', failure_detail = @failure_detail,
    attempts = GREATEST(attempts - @refund::int, 0), updated_at = now()
WHERE id = @id AND state = 'running';

-- name: MergeInitiativeTurnIntoPending :execrows
-- A running turn that must wait again, while a newer turn is pending, hands its
-- attempts to the pending turn, because one pending turn is the most there is.
UPDATE initiative_turns p
SET attempts = GREATEST(r.attempts - @refund::int, 0), failure_detail = @failure_detail, updated_at = now()
FROM initiative_turns r
WHERE r.id = @id AND r.state = 'running' AND p.initiative_id = r.initiative_id AND p.state = 'pending';

-- name: DeleteInitiativeTurn :exec
DELETE FROM initiative_turns WHERE id = @id;

-- name: FinishInitiativeTurn :exec
UPDATE initiative_turns
SET state = @state, failure_detail = @failure_detail, comment = @comment, updated_at = now()
WHERE id = @id AND state IN ('pending', 'running');

-- name: ListInitiativeTurns :many
-- The newest turns, with the tokens of every run of the session of the turn.
SELECT t.id, t.trigger, t.state, t.run_id, t.brief_bytes, t.failure_detail, t.comment, t.created_at,
       u.has_usage, u.input_tokens, u.output_tokens, u.cache_read_tokens, u.cost_micros
FROM initiative_turns t
LEFT JOIN runs r ON r.id = t.run_id
LEFT JOIN LATERAL (
    SELECT (count(x.usage_requests) > 0)::boolean AS has_usage,
           COALESCE(sum(x.usage_input_tokens), 0)::bigint AS input_tokens,
           COALESCE(sum(x.usage_output_tokens), 0)::bigint AS output_tokens,
           COALESCE(sum(x.usage_cache_read_tokens), 0)::bigint AS cache_read_tokens,
           COALESCE(sum(x.usage_cost_micros), 0)::bigint AS cost_micros
    FROM runs x
    WHERE x.session_id = r.session_id
) u ON true
WHERE t.initiative_id = @initiative_id
ORDER BY t.write_order DESC, t.id DESC
LIMIT 20;


-- name: ListInitiativeLookup :many
-- Other initiatives that are not canceled, for the lookup of a turn.
SELECT number, title, state
FROM initiatives
WHERE id <> @initiative_id AND state <> 'canceled'
ORDER BY id DESC
LIMIT 10;

-- name: ListProjectsForLookup :many
SELECT id, name, repository_url
FROM projects
WHERE NOT archived
ORDER BY name
LIMIT 50;

-- name: AnyPublicProjectForLookup :one
-- Whether a project the brief of a turn may list is not marked private.
SELECT EXISTS (SELECT 1 FROM projects WHERE NOT archived AND NOT private) AS found;

-- name: GetLastAnsweredInitiativeRound :one
-- The newest round that carries input for a turn: answered questions, or a change request.
SELECT r.id, r.number, r.version_id, v.version AS concept_version, r.change_request, r.change_requested_at,
       r.decide_all_open, r.answered_at, r.input_order
FROM initiative_rounds r
LEFT JOIN initiative_versions v ON v.id = r.version_id
WHERE r.initiative_id = @initiative_id
  AND ((r.version_id IS NULL AND r.answered_at IS NOT NULL) OR r.change_requested_at IS NOT NULL)
ORDER BY r.number DESC
LIMIT 1;

-- name: ListQuestionsAndAnswersOfRound :many
SELECT question_id, title, body, recommended, kind, options, answer, selected, decide_yourself
FROM initiative_questions
WHERE round_id = @round_id
ORDER BY position;

-- name: InsertInitiativeSession :one
INSERT INTO sessions (initiative_id, step_key, step_name, runner_id, account, login, agent_type, model, thinking)
VALUES (@initiative_id, @step_key, @step_name, @runner_id, @account, @login, @agent_type, @model, @thinking)
RETURNING id;

-- name: GetAliveInitiativeSession :one
SELECT id, runner_id, account, login, agent_type, model, thinking
FROM sessions
WHERE initiative_id = @initiative_id AND step_key = @step_key AND NOT ended;

-- name: GetSessionOfRun :one
SELECT s.id, s.initiative_id, s.task_id, s.runner_id, s.agent_type
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE r.id = @run_id;

-- name: CountRunsOfSession :one
SELECT count(*) FROM runs WHERE session_id = @session_id;


-- name: GetClockTimestamp :one
SELECT clock_timestamp()::timestamptz AS now;

-- name: GetInitiativeTurn :one
SELECT id, initiative_id, trigger, state, run_id, input_until, brief_bytes, failure_detail, comment, attempts, created_at, updated_at, write_order, input_order
FROM initiative_turns
WHERE id = @id;
