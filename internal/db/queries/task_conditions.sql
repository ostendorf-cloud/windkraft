-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertTaskCondition :one
INSERT INTO task_conditions (task_id, kind, depends_on_task_id, target, expect, json_field, deadline_at)
VALUES (@task_id, @kind, @depends_on_task_id, @target, @expect, @json_field, @deadline_at)
RETURNING id;

-- name: DeleteTaskCondition :execrows
DELETE FROM task_conditions WHERE task_id = @task_id AND id = @id;

-- name: ListConditionsOfTasks :many
-- The conditions of a page of tasks, with the task a task_done condition names.
SELECT c.id, c.task_id, c.kind, c.depends_on_task_id, c.target, c.expect, c.json_field, c.deadline_at,
       c.satisfied_at, c.failed_at, c.last_checked_at, c.last_detail,
       d.number AS depends_on_number, d.title AS depends_on_title, d.project_id AS depends_on_project_id,
       d.state AS depends_on_state
FROM task_conditions c
LEFT JOIN tasks d ON d.id = c.depends_on_task_id
WHERE c.task_id = ANY(@task_ids::uuid[])
ORDER BY c.task_id, c.id;

-- name: CountOpenConditionsOfTasks :many
SELECT task_id, count(*) AS open
FROM task_conditions
WHERE task_id = ANY(@task_ids::uuid[]) AND satisfied_at IS NULL
GROUP BY task_id;

-- name: ListOpenConditionsOfTask :many
-- A failed condition still holds the task: a person removes it.
SELECT id, kind, target, expect
FROM task_conditions
WHERE task_id = @task_id AND satisfied_at IS NULL
ORDER BY id;

-- name: ListSatisfiedConditionsOfTask :many
SELECT id, kind, depends_on_task_id, target, expect, json_field, satisfied_at
FROM task_conditions
WHERE task_id = @task_id AND satisfied_at IS NOT NULL
ORDER BY id;

-- name: SatisfyTaskDoneConditions :exec
-- A condition on a done task holds for good. One on a canceled task fails at once.
UPDATE task_conditions c
SET satisfied_at = CASE WHEN d.state = 'done' THEN now() END,
    failed_at = CASE WHEN d.state = 'canceled' THEN now() END,
    last_checked_at = now(),
    last_detail = CASE WHEN d.state = 'canceled' THEN 'Task #' || d.number || ' was canceled.' END,
    updated_at = now()
FROM tasks d
WHERE d.id = c.depends_on_task_id AND c.kind = 'task_done'
  AND c.satisfied_at IS NULL AND c.failed_at IS NULL
  AND d.state IN ('done', 'canceled');

-- name: ListConditionsToProbe :many
-- The open conditions a runner has to look at: not task_done, the task waits on
-- a queue step, and the last probe is older than the interval.
SELECT c.id, c.task_id, c.kind, c.target, c.expect, c.json_field, p.repository_url, t.project_id, t.runner_id
FROM task_conditions c
JOIN tasks t ON t.id = c.task_id
JOIN projects p ON p.id = t.project_id
JOIN workflows w ON w.id = p.workflow_id
WHERE c.satisfied_at IS NULL AND c.failed_at IS NULL AND c.kind <> 'task_done'
  AND t.state = 'active'
  AND EXISTS (SELECT 1 FROM jsonb_array_elements(w.document -> 'steps') s
              WHERE s ->> 'key' = t.step_key AND s ->> 'type' = 'queue')
  AND (c.probe_sent_at IS NULL OR c.probe_sent_at < now() - make_interval(secs => @interval_seconds::int))
ORDER BY c.id
LIMIT @page_size::int;

-- name: MarkProbeSent :exec
UPDATE task_conditions
SET probe_runner_id = @runner_id, probe_sent_at = now(), updated_at = now()
WHERE id = @id AND satisfied_at IS NULL AND failed_at IS NULL;

-- name: FinishProbe :execrows
-- The answer of a runner. An open condition only: a closed one stays as it is.
UPDATE task_conditions
SET satisfied_at = CASE WHEN @ok::boolean THEN now() END,
    last_checked_at = now(),
    last_detail = @detail,
    probe_runner_id = NULL,
    probe_sent_at = CASE WHEN @ok::boolean THEN probe_sent_at ELSE now() END,
    updated_at = now()
WHERE id = @id AND satisfied_at IS NULL AND failed_at IS NULL;

-- name: ClearProbesOfRunner :exec
-- A runner that left will not answer: its probes go out again.
UPDATE task_conditions
SET probe_runner_id = NULL, probe_sent_at = NULL, updated_at = now()
WHERE probe_runner_id = @runner_id AND satisfied_at IS NULL AND failed_at IS NULL;

-- name: ListExpiredConditions :many
SELECT c.id, c.task_id, c.kind, c.target, c.last_detail, c.deadline_at, c.failed_at
FROM task_conditions c
WHERE c.satisfied_at IS NULL AND c.deadline_at < now()
ORDER BY c.id
LIMIT @page_size::int;

-- name: ListFailedConditionTasks :many
-- The active tasks with a condition that failed, with what to tell the person.
SELECT DISTINCT ON (c.task_id) c.task_id, c.id, c.kind, c.target, c.last_detail, c.depends_on_task_id
FROM task_conditions c
JOIN tasks t ON t.id = c.task_id
WHERE c.failed_at IS NOT NULL AND t.state = 'active'
ORDER BY c.task_id, c.failed_at
LIMIT @page_size::int;

-- name: FailCondition :exec
UPDATE task_conditions
SET failed_at = now(), last_detail = @detail, updated_at = now()
WHERE id = @id AND satisfied_at IS NULL AND failed_at IS NULL;

-- name: GetOpenTaskByAimKey :one
SELECT id, number, project_id, title, state, initiative_id
FROM tasks
WHERE project_id = @project_id AND aim_key = @aim_key AND state NOT IN ('done', 'canceled')
FOR UPDATE;

-- name: SetTaskInitiativeIfNone :exec
UPDATE tasks SET initiative_id = @initiative_id, updated_at = now() WHERE id = @id AND initiative_id IS NULL;

-- name: ListConditionEdges :many
-- Every task_done edge that starts at one of the tasks or at a task they wait
-- on, transitively. The cycle check reads them.
WITH RECURSIVE walk (task_id, depends_on_task_id) AS (
    SELECT c.task_id, c.depends_on_task_id
    FROM task_conditions c
    WHERE c.task_id = ANY(@task_ids::uuid[]) AND c.kind = 'task_done'
    UNION
    SELECT c.task_id, c.depends_on_task_id
    FROM task_conditions c
    JOIN walk w ON c.task_id = w.depends_on_task_id
    WHERE c.kind = 'task_done'
)
SELECT a.number AS task_number, b.number AS depends_on_number
FROM walk w
JOIN tasks a ON a.id = w.task_id
JOIN tasks b ON b.id = w.depends_on_task_id;

-- name: ListApprovedVersionProjectIDs :many
SELECT vp.project_id
FROM initiatives i
JOIN initiative_versions v ON v.initiative_id = i.id AND v.version = i.approved_version
JOIN initiative_version_projects vp ON vp.version_id = v.id
WHERE i.id = @initiative_id
ORDER BY vp.project_id;

-- name: GetTaskByNumber :one
SELECT id, number, project_id, title, state FROM tasks WHERE number = @number;

-- name: ListInitiativeTaskStates :many
-- Per initiative: whether a task needs attention and whether a task waits for a person.
SELECT t.initiative_id,
       bool_or(t.state = 'needs_attention') AS needs_attention,
       bool_or(t.state = 'active' AND t.step_status = 'waiting_for_person') AS waiting_for_person
FROM tasks t
WHERE t.initiative_id = ANY(@initiative_ids::uuid[])
GROUP BY t.initiative_id;

-- name: ListInitiativesToSync :many
SELECT i.id, i.state,
       EXISTS (SELECT 1 FROM tasks t WHERE t.initiative_id = i.id
               AND (t.state = 'needs_attention' OR (t.state = 'active' AND t.step_status = 'waiting_for_person'))) AS has_waiting
FROM initiatives i
WHERE i.state IN ('building', 'waiting_for_owner');

-- name: ListWaitingTasksOfInitiative :many
SELECT t.id, t.number, t.title, t.project_id, t.state, t.step_status, t.attention_reason
FROM tasks t
WHERE t.initiative_id = @initiative_id
  AND (t.state = 'needs_attention' OR (t.state = 'active' AND t.step_status = 'waiting_for_person'))
ORDER BY t.number;

-- name: ListOpenQuestionsOfTasks :many
-- The questions of the open human request of each task. They keep their link to
-- the task, whatever the rounds of the initiative do.
SELECT r.task_id, q.question_id, q.title, q.body, q.recommended, q.kind, q.options, q.recommended_options
FROM human_request_questions q
JOIN human_requests r ON r.id = q.request_id
WHERE r.task_id = ANY(@task_ids::uuid[]) AND r.closed_at IS NULL
ORDER BY r.task_id, q.position;
