-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertOpinionRound :one
INSERT INTO opinion_rounds (task_id, requested_by_user_id, by_orchestrator, text_sha256, subject)
VALUES (@task_id, sqlc.narg('requested_by_user_id'), @by_orchestrator, sqlc.narg('text_sha256'), @subject)
RETURNING id;

-- name: HasRunningOpinionRound :one
SELECT EXISTS (SELECT 1 FROM opinion_rounds WHERE task_id = @task_id AND state = 'running')::boolean;

-- name: GetRunningOpinionRound :one
SELECT id, text_sha256 FROM opinion_rounds WHERE task_id = @task_id AND state = 'running';

-- The hash of the text of the last round that started by itself.
-- name: LastApprovalRoundText :one
SELECT text_sha256 FROM opinion_rounds
WHERE task_id = @task_id AND text_sha256 IS NOT NULL
ORDER BY id DESC
LIMIT 1;

-- A rename of an account waits, so that a new round stores no old name.
-- name: GetOpinionRunsForShare :one
SELECT opinion_runs FROM settings WHERE singleton FOR SHARE;

-- name: GetOpinionRound :one
SELECT * FROM opinion_rounds WHERE id = @id;

-- name: GetOpinionRoundForUpdate :one
SELECT * FROM opinion_rounds WHERE id = @id FOR UPDATE;

-- The rounds of a task with who asked, newest first. A round of the
-- orchestrator and one that started by itself have no person.
-- name: ListOpinionRoundsOfTask :many
SELECT sqlc.embed(o), u.github_login, u.name, u.avatar_url
FROM opinion_rounds o
LEFT JOIN users u ON u.id = o.requested_by_user_id
WHERE o.task_id = @task_id AND (NOT @has_cursor::bool OR o.id < @after_id::uuid)
ORDER BY o.id DESC
LIMIT @page_size::int;

-- name: SetOpinionRoundStage :exec
UPDATE opinion_rounds SET stage = @stage, updated_at = now() WHERE id = @id;

-- name: SetOpinionRoundPoints :exec
UPDATE opinion_rounds SET agreed = @agreed, disputed = @disputed, updated_at = now() WHERE id = @id;

-- name: SetOpinionRoundRecommendation :exec
UPDATE opinion_rounds SET recommendation = @recommendation::text, decision = @decision::text, updated_at = now() WHERE id = @id;

-- name: FinishOpinionRound :exec
UPDATE opinion_rounds
SET state = @state, failure_detail = @failure_detail, finished_at = now(), updated_at = now()
WHERE id = @id;

-- name: ListOpinionJobsForUpdate :many
SELECT * FROM opinion_jobs WHERE round_id = @round_id ORDER BY kind, number FOR UPDATE;

-- name: CancelOpinionJobs :exec
UPDATE opinion_jobs SET state = 'canceled', updated_at = now()
WHERE round_id = @round_id AND state IN ('pending', 'running');

-- name: InsertOpinionJob :exec
INSERT INTO opinion_jobs (round_id, kind, number, choice, waiting_since)
VALUES (@round_id, @kind, @number, sqlc.narg('choice'), @waiting_since);

-- name: ListOpinionJobs :many
SELECT * FROM opinion_jobs WHERE round_id = @round_id ORDER BY kind, number;

-- The jobs of rounds with the session of their latest run.
-- name: ListOpinionJobsOfRounds :many
SELECT sqlc.embed(j), r.session_id
FROM opinion_jobs j
LEFT JOIN runs r ON r.id = j.run_id
WHERE j.round_id = ANY(@round_ids::uuid[])
ORDER BY j.round_id, j.kind, j.number;

-- What the runs of each job cost, repeats included. A job without a run that
-- reports a cost has costed_requests 0.
-- name: ListOpinionJobCosts :many
SELECT j.id AS job_id,
       COALESCE(sum(r.usage_costed_requests), 0)::bigint AS costed_requests,
       COALESCE(sum(r.usage_cost_micros), 0)::bigint AS cost_micros
FROM opinion_jobs j
JOIN sessions s ON s.opinion_job_id = j.id
JOIN runs r ON r.session_id = s.id
WHERE j.round_id = ANY(@round_ids::uuid[])
GROUP BY j.id;

-- The jobs that wait for a runner, oldest first, with the project of the task.
-- name: ListPendingOpinionJobs :many
SELECT sqlc.embed(j), o.task_id, t.project_id, p.repository_url
FROM opinion_jobs j
JOIN opinion_rounds o ON o.id = j.round_id
JOIN tasks t ON t.id = o.task_id
JOIN projects p ON p.id = t.project_id
WHERE j.state = 'pending' AND o.state = 'running' AND j.id > @after_id::uuid
ORDER BY j.id
LIMIT @page_size::int;

-- name: GetOpinionJob :one
SELECT * FROM opinion_jobs WHERE id = @id;

-- name: GetOpinionJobForUpdate :one
SELECT * FROM opinion_jobs WHERE id = @id FOR UPDATE;

-- name: GetOpinionJobOfRun :one
SELECT j.id, j.round_id
FROM opinion_jobs j
JOIN sessions s ON s.opinion_job_id = j.id
JOIN runs r ON r.session_id = s.id
WHERE r.id = @run_id;

-- name: StartOpinionJob :exec
UPDATE opinion_jobs SET state = 'running', run_id = @run_id, attempts = attempts + 1, updated_at = now() WHERE id = @id;

-- name: RequeueOpinionJob :exec
UPDATE opinion_jobs
SET state = 'pending', attempts = GREATEST(attempts - @refund::int, 0), failure_detail = @failure_detail,
    interruptions = @interruptions, waiting_since = @waiting_since, updated_at = now()
WHERE id = @id;

-- name: SucceedOpinionJob :exec
UPDATE opinion_jobs SET state = 'succeeded', result = @result, failure_detail = NULL, updated_at = now() WHERE id = @id;

-- Ends a job without a result: state is failed or left_out.
-- name: EndOpinionJob :exec
UPDATE opinion_jobs
SET state = @state, left_out = @left_out, failure_detail = @failure_detail, updated_at = now()
WHERE id = @id;

-- The time the scheduler is paused does not count as waiting.
-- name: TouchPendingOpinionJobs :exec
UPDATE opinion_jobs SET waiting_since = @waiting_since, updated_at = now() WHERE state = 'pending';

-- name: InsertOpinionSession :one
INSERT INTO sessions (opinion_job_id, step_key, step_name, runner_id, account, login, agent_type, model, thinking)
VALUES (@opinion_job_id, @step_key, @step_name, @runner_id, @account, @login, @agent_type, @model, @thinking)
RETURNING id;

-- name: GetAliveOpinionSession :one
SELECT id, runner_id, account, login, agent_type, model, thinking
FROM sessions
WHERE opinion_job_id = @opinion_job_id AND step_key = @step_key AND NOT ended;
