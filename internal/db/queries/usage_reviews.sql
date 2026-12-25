-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertUsageReview :one
INSERT INTO usage_reviews (requested_by_user_id, scheduled_for, range_start, range_end, waiting_since, created_at)
VALUES (sqlc.narg('requested_by_user_id'), sqlc.narg('scheduled_for'), @range_start, @range_end, @waiting_since, @waiting_since)
ON CONFLICT DO NOTHING
RETURNING id;

-- The review that waits or runs. There is at most one.
-- name: GetOpenUsageReview :one
SELECT id, state, requested_by_user_id, scheduled_for, range_start, range_end, numbers, comment, run_id, attempts,
       interruptions, waiting_since, failure_detail, finished_at, created_at, updated_at
FROM usage_reviews
WHERE state IN ('waiting', 'running');

-- name: GetUsageReview :one
SELECT id, state, requested_by_user_id, scheduled_for, range_start, range_end, numbers, comment, run_id, attempts,
       interruptions, waiting_since, failure_detail, finished_at, created_at, updated_at
FROM usage_reviews
WHERE id = @id;

-- name: GetUsageReviewForUpdate :one
SELECT id, state, requested_by_user_id, scheduled_for, range_start, range_end, numbers, comment, run_id, attempts,
       interruptions, waiting_since, failure_detail, finished_at, created_at, updated_at
FROM usage_reviews
WHERE id = @id
FOR UPDATE;

-- name: HasUsageReviewFor :one
SELECT EXISTS (SELECT 1 FROM usage_reviews WHERE scheduled_for = @scheduled_for::timestamptz);

-- Newest first.
-- name: ListUsageReviews :many
SELECT id, state, requested_by_user_id, scheduled_for, range_start, range_end, numbers, comment, run_id, attempts,
       interruptions, waiting_since, failure_detail, finished_at, created_at, updated_at
FROM usage_reviews
WHERE (NOT @has_cursor::bool OR id < @after_id::uuid)
ORDER BY id DESC
LIMIT @page_size::int;

-- name: SetUsageReviewNumbers :exec
UPDATE usage_reviews SET numbers = @numbers, updated_at = now() WHERE id = @id AND numbers IS NULL;

-- name: StartUsageReview :exec
UPDATE usage_reviews SET state = 'running', run_id = @run_id, attempts = attempts + 1, updated_at = now() WHERE id = @id;

-- name: RequeueUsageReview :exec
UPDATE usage_reviews
SET state = 'waiting', attempts = GREATEST(attempts - @refund::int, 0), failure_detail = @failure_detail,
    interruptions = @interruptions, waiting_since = @waiting_since, updated_at = now()
WHERE id = @id;

-- name: FinishUsageReview :exec
UPDATE usage_reviews
SET state = @state, comment = sqlc.narg('comment'), failure_detail = sqlc.narg('failure_detail'),
    finished_at = @finished_at, updated_at = now()
WHERE id = @id;

-- The time while the scheduler is paused does not count as waiting.
-- name: TouchWaitingUsageReview :exec
UPDATE usage_reviews SET waiting_since = @waiting_since, updated_at = now() WHERE state = 'waiting';

-- name: InsertUsageReviewFinding :exec
INSERT INTO usage_review_findings (review_id, number, refs, title, cause, proposal_kind, proposal_title, proposal_text)
VALUES (@review_id, @number, @refs, @title, @cause, @proposal_kind, @proposal_title, @proposal_text);

-- The findings of reviews with the task a person made of each.
-- name: ListUsageReviewFindings :many
SELECT f.review_id, f.number, f.refs, f.title, f.cause, f.proposal_kind, f.proposal_title, f.proposal_text,
       f.task_id, t.number AS task_number, t.title AS task_title, t.state AS task_state
FROM usage_review_findings f
LEFT JOIN tasks t ON t.id = f.task_id
WHERE f.review_id = ANY(@review_ids::uuid[])
ORDER BY f.review_id, f.number;

-- name: GetUsageReviewFindingForUpdate :one
SELECT id, review_id, number, refs, title, cause, proposal_kind, proposal_title, proposal_text, task_id, created_at, updated_at
FROM usage_review_findings
WHERE review_id = @review_id AND number = @number
FOR UPDATE;

-- name: SetUsageReviewFindingTask :exec
UPDATE usage_review_findings SET task_id = @task_id, updated_at = now() WHERE id = @id;

-- What the runs of reviews used, repeats included.
-- name: SumUsageOfReviews :many
SELECT
    s.usage_review_id::uuid AS review_id,
    count(*)::bigint AS runs,
    count(*) FILTER (WHERE r.ended_at IS NOT NULL AND r.usage_requests IS NULL)::bigint AS runs_without_usage,
    COALESCE(sum(r.usage_requests), 0)::bigint AS requests,
    COALESCE(sum(r.usage_costed_requests), 0)::bigint AS costed_requests,
    COALESCE(sum(r.usage_input_tokens), 0)::bigint AS input_tokens,
    COALESCE(sum(r.usage_output_tokens), 0)::bigint AS output_tokens,
    COALESCE(sum(r.usage_cache_read_tokens), 0)::bigint AS cache_read_tokens,
    COALESCE(sum(r.usage_cache_creation_tokens), 0)::bigint AS cache_creation_tokens,
    COALESCE(sum(r.usage_cost_micros), 0)::bigint AS cost_micros
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE s.usage_review_id = ANY(@review_ids::uuid[])
GROUP BY s.usage_review_id;

-- The newest session of each review.
-- name: ListSessionsOfReviews :many
SELECT DISTINCT ON (usage_review_id) usage_review_id::uuid AS review_id, id AS session_id
FROM sessions
WHERE usage_review_id = ANY(@review_ids::uuid[])
ORDER BY usage_review_id, created_at DESC, id DESC;

-- name: GetUsageReviewOfRun :one
SELECT s.usage_review_id::uuid AS review_id
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE r.id = @run_id AND s.usage_review_id IS NOT NULL;

-- name: InsertUsageReviewSession :one
INSERT INTO sessions (usage_review_id, step_key, step_name, runner_id, account, login, agent_type, model, thinking)
VALUES (@usage_review_id, @step_key, @step_name, @runner_id, @account, @login, @agent_type, @model, @thinking)
RETURNING id;

-- name: GetAliveUsageReviewSession :one
SELECT id, runner_id, account, login, agent_type, model, thinking
FROM sessions
WHERE usage_review_id = @usage_review_id AND step_key = @step_key AND NOT ended;

-- name: GetUsageReviewSettings :one
SELECT usage_review_since, usage_review_run FROM settings WHERE singleton;

-- name: SetUsageReviewSettings :exec
UPDATE settings SET usage_review_since = sqlc.narg('since'), usage_review_run = sqlc.narg('run'), updated_at = now() WHERE singleton;

-- The ended runs of a range that reported no usage.
-- name: CountRunsWithoutUsage :one
SELECT count(*)::bigint FROM runs
WHERE ended_at >= @range_start::timestamptz AND ended_at < @range_end::timestamptz AND usage_requests IS NULL;

-- The tasks that stopped at the visit limit in a half open range. @code is the
-- code of the system comment the engine writes then.
-- name: ListTasksStoppedAtVisitLimit :many
SELECT DISTINCT task_id FROM comments
WHERE kind = 'system' AND code = @code::text
  AND created_at >= @range_start::timestamptz AND created_at < @range_end::timestamptz;

-- name: ListLoginsOfUsers :many
SELECT id, github_login FROM users WHERE id = ANY(@ids::uuid[]);
