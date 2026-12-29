-- SPDX-License-Identifier: Elastic-2.0

-- The runs that were live in a half open range: created before its end, and
-- ended after its start or still live. group_by is 'runner', 'account' or
-- 'step'. A run that is no step of a task, a turn of a chat, a sorting of a
-- message, a turn of the orchestrator, a run of an opinion round or a usage
-- review, counts too and has the step key '@chat', '@sort', '@orchestrator',
-- '@opinion' or '@usage_review'. The order is by creation,
-- so the newest label of a key comes last.
-- name: ListRunsLiveInRange :many
SELECT
    r.created_at,
    r.ended_at,
    CASE @group_by::text
        WHEN 'runner' THEN rn.id::text
        WHEN 'account' THEN COALESCE(r.account, '')
        ELSE CASE
            WHEN s.initiative_id IS NOT NULL THEN '@chat'
            WHEN s.message_id IS NOT NULL THEN '@sort'
            WHEN s.orchestrator_turn_id IS NOT NULL THEN '@orchestrator'
            WHEN s.opinion_job_id IS NOT NULL THEN '@opinion'
            WHEN s.usage_review_id IS NOT NULL THEN '@usage_review'
            ELSE s.step_key
        END
    END::text AS key,
    CASE @group_by::text
        WHEN 'runner' THEN rn.name
        WHEN 'account' THEN COALESCE(r.account, '')
        ELSE s.step_name
    END::text AS label
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN runners rn ON rn.id = s.runner_id
LEFT JOIN opinion_jobs oj ON oj.id = s.opinion_job_id
LEFT JOIN opinion_rounds o ON o.id = oj.round_id
LEFT JOIN tasks t ON t.id = COALESCE(s.task_id, o.task_id)
WHERE r.created_at < @range_end::timestamptz
  AND (r.ended_at > @range_start::timestamptz OR r.state IN ('starting', 'running'))
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('account')::text IS NULL OR r.account = sqlc.narg('account'))
  AND (sqlc.narg('runner_id')::uuid IS NULL OR s.runner_id = sqlc.narg('runner_id'))
ORDER BY r.created_at, r.id;

-- The runs that ended in a half open range, counted in fixed buckets that start
-- at @range_start by what decides their ending. revision_id is the revision of
-- the task, or the newest one of its own workflow or of the workflow of its
-- project while it has none.
-- It is null for a run without a task.
-- name: CountRunEndings :many
SELECT
    date_bin(@bucket::interval, r.ended_at, @range_start::timestamptz)::timestamptz AS bucket_start,
    COALESCE(t.workflow_revision_id, w.revision_id) AS revision_id,
    CASE
        WHEN s.opinion_job_id IS NOT NULL THEN '@opinion'
        WHEN s.usage_review_id IS NOT NULL THEN '@usage_review'
        ELSE COALESCE(s.step_key, '')
    END::text AS step_key,
    COALESCE(r.outcome, '')::text AS outcome,
    r.state,
    COALESCE(r.failure, '')::text AS failure,
    count(*)::bigint AS runs
FROM runs r
JOIN sessions s ON s.id = r.session_id
LEFT JOIN tasks t ON t.id = s.task_id
LEFT JOIN projects p ON p.id = t.project_id
LEFT JOIN workflows w ON w.id = COALESCE(t.workflow_id, p.workflow_id)
LEFT JOIN opinion_jobs oj ON oj.id = s.opinion_job_id
LEFT JOIN opinion_rounds o ON o.id = oj.round_id
LEFT JOIN tasks ot ON ot.id = o.task_id
WHERE r.ended_at >= @range_start::timestamptz AND r.ended_at < @range_end::timestamptz
  AND (sqlc.narg('project_id')::uuid IS NULL OR COALESCE(t.project_id, ot.project_id) = sqlc.narg('project_id'))
  AND (sqlc.narg('account')::text IS NULL OR r.account = sqlc.narg('account'))
  AND (sqlc.narg('runner_id')::uuid IS NULL OR s.runner_id = sqlc.narg('runner_id'))
GROUP BY 1, 2, 3, 4, 5, 6
ORDER BY 1, 3, 4, 5, 6;

-- The newest runs of a range that hit their time limit.
-- name: ListTimedOutRuns :many
SELECT
    r.id AS run_id,
    s.id AS session_id,
    t.number AS task_number,
    t.title AS task_title,
    CASE
        WHEN s.initiative_id IS NOT NULL THEN '@chat'
        WHEN s.message_id IS NOT NULL THEN '@sort'
        WHEN s.orchestrator_turn_id IS NOT NULL THEN '@orchestrator'
        WHEN s.opinion_job_id IS NOT NULL THEN '@opinion'
        WHEN s.usage_review_id IS NOT NULL THEN '@usage_review'
        ELSE s.step_key
    END::text AS step_key,
    s.step_name,
    rn.id AS runner_id,
    rn.name AS runner_name,
    r.created_at,
    r.ended_at::timestamptz AS ended_at
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN runners rn ON rn.id = s.runner_id
LEFT JOIN opinion_jobs oj ON oj.id = s.opinion_job_id
LEFT JOIN opinion_rounds o ON o.id = oj.round_id
LEFT JOIN tasks t ON t.id = COALESCE(s.task_id, o.task_id)
WHERE r.failure = 'timeout'
  AND r.ended_at >= @range_start::timestamptz AND r.ended_at < @range_end::timestamptz
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('account')::text IS NULL OR r.account = sqlc.narg('account'))
  AND (sqlc.narg('runner_id')::uuid IS NULL OR s.runner_id = sqlc.narg('runner_id'))
ORDER BY r.ended_at DESC, r.id DESC
LIMIT @page_size::int;

-- The open and backlog tasks as they are now, counted by what decides their
-- kind. reason is the one of the open stay.
-- name: CountOpenTasks :many
SELECT t.state, COALESCE(t.step_status, '')::text AS step_status, t.attention_audience AS audience,
       COALESCE(s.reason, '')::text AS reason, count(*)::bigint AS tasks
FROM tasks t
LEFT JOIN task_stays s ON s.task_id = t.id AND s.ended_at IS NULL
WHERE t.state NOT IN ('done', 'canceled')
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
GROUP BY 1, 2, 3, 4;

-- name: TimeZoneExists :one
SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_timezone_names WHERE name = @name::text)::boolean;

-- The day of a moment in a time zone, and the moments the day begins and ends.
-- name: DayOf :one
WITH wanted AS (
    SELECT sqlc.arg('moment')::timestamptz AS moment, sqlc.arg('time_zone')::text AS zone
), local AS (
    SELECT (moment AT TIME ZONE zone)::date AS day, zone FROM wanted
)
SELECT day::date AS day,
       (day::timestamp AT TIME ZONE zone)::timestamptz AS day_start,
       ((day + 1)::timestamp AT TIME ZONE zone)::timestamptz AS day_end
FROM local;

-- Every day from first_day to last_day in a time zone with the tasks opened,
-- done and canceled on it.
-- name: CountTasksByDay :many
WITH wanted AS (
    SELECT sqlc.arg('first_day')::date AS first_day, sqlc.arg('last_day')::date AS last_day,
           sqlc.arg('time_zone')::text AS zone
), bounds AS (
    SELECT first_day, last_day, zone,
           (first_day::timestamp AT TIME ZONE zone) AS lo, ((last_day + 1)::timestamp AT TIME ZONE zone) AS hi
    FROM wanted
), days AS (
    SELECT g::date AS day
    FROM bounds b, generate_series(b.first_day::timestamp, b.last_day::timestamp, interval '1 day') g
), opened AS (
    SELECT (t.created_at AT TIME ZONE b.zone)::date AS day, count(*) AS tasks
    FROM tasks t, bounds b
    WHERE t.created_at >= b.lo AND t.created_at < b.hi
      AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
    GROUP BY 1
), closed AS (
    SELECT (t.state_changed_at AT TIME ZONE b.zone)::date AS day,
           count(*) FILTER (WHERE t.state = 'done') AS done,
           count(*) FILTER (WHERE t.state = 'canceled') AS canceled
    FROM tasks t, bounds b
    WHERE t.state IN ('done', 'canceled') AND t.state_changed_at >= b.lo AND t.state_changed_at < b.hi
      AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
    GROUP BY 1
)
SELECT d.day::date AS day, COALESCE(o.tasks, 0)::bigint AS opened,
       COALESCE(c.done, 0)::bigint AS done, COALESCE(c.canceled, 0)::bigint AS canceled
FROM days d
LEFT JOIN opened o ON o.day = d.day
LEFT JOIN closed c ON c.day = d.day
ORDER BY 1;

-- The oldest stay: the history begins with it.
-- name: OldestStay :one
SELECT created_at FROM task_stays ORDER BY id LIMIT 1;

-- Every stay of the tasks that have an open stay or one that ended after
-- range_start, so that a visit that began before the range is read whole.
-- After a step back of the clock, stays of a task can start at the same time,
-- and the open one is the last.
-- name: ListStaysSince :many
SELECT s.task_id, s.state, COALESCE(s.step_status, '')::text AS step_status, s.audience, s.reason,
       s.started_at, s.ended_at
FROM task_stays s
JOIN tasks t ON t.id = s.task_id
WHERE s.task_id IN (
        SELECT w.task_id FROM task_stays w WHERE w.ended_at IS NULL
        UNION
        SELECT w.task_id FROM task_stays w WHERE w.ended_at > @range_start::timestamptz
    )
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
ORDER BY s.task_id, s.started_at, s.ended_at NULLS LAST, s.id;

-- The tasks done in a half open range with the start of their first run. A
-- task without a run is left out.
-- name: ListStartToDone :many
SELECT t.state_changed_at AS done_at, min(r.created_at)::timestamptz AS started_at
FROM tasks t
JOIN sessions s ON s.task_id = t.id
JOIN runs r ON r.session_id = s.id
WHERE t.state = 'done'
  AND t.state_changed_at >= @range_start::timestamptz AND t.state_changed_at < @range_end::timestamptz
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
GROUP BY t.id;

-- The tasks done in a half open range with all their waits for a person, also
-- those before the range. A wait is not known in full when a request of the
-- task is older than the recorded history, which starts at recorded_from, or
-- when a stay at a person step does not say who it waited for.
-- name: ListDoneTaskWaits :many
SELECT t.id, t.number, t.title,
       COALESCE((SELECT sum(extract(epoch FROM s.ended_at - s.started_at)) FROM task_stays s
                 WHERE s.task_id = t.id AND s.state = 'active' AND s.step_status = 'waiting_for_person'
                   AND s.audience = 'person'), 0)::float8 AS seconds,
       (NOT EXISTS (SELECT 1 FROM human_requests h
                    WHERE h.task_id = t.id
                      AND (sqlc.narg('recorded_from')::timestamptz IS NULL OR h.created_at < sqlc.narg('recorded_from')::timestamptz))
        AND NOT EXISTS (SELECT 1 FROM task_stays e
                        WHERE e.task_id = t.id AND e.step_status = 'waiting_for_person' AND e.audience = ''))::boolean AS known
FROM tasks t
WHERE t.state = 'done'
  AND t.state_changed_at >= @range_start::timestamptz AND t.state_changed_at < @range_end::timestamptz
ORDER BY t.number;

-- The averages of the samples of each runner in fixed buckets that start at
-- range_start, -1 where no sample had the value.
-- name: AverageRunnerSamples :many
SELECT runner_id,
       date_bin(@bucket::interval, sampled_at, @range_start::timestamptz)::timestamptz AS bucket_start,
       COALESCE(avg(cpu_percent), -1)::float8 AS cpu_percent,
       COALESCE(avg(memory_used_bytes::float8 / NULLIF(memory_total_bytes, 0) * 100), -1)::float8 AS memory_percent
FROM runner_samples
WHERE sampled_at >= @range_start::timestamptz AND sampled_at < @range_end::timestamptz
  AND (sqlc.narg('runner_id')::uuid IS NULL OR runner_id = sqlc.narg('runner_id'))
GROUP BY 1, 2
ORDER BY 1, 2;

-- The averages of the samples of each runner within the stretches of time that
-- starts and ends give by position, -1 where no sample had the value.
-- name: AverageRunnerSamplesWithin :many
SELECT s.runner_id,
       COALESCE(avg(s.cpu_percent), -1)::float8 AS cpu_percent,
       COALESCE(avg(s.memory_used_bytes::float8 / NULLIF(s.memory_total_bytes, 0) * 100), -1)::float8 AS memory_percent
FROM (SELECT unnest(@starts::timestamptz[]) AS lo, unnest(@ends::timestamptz[]) AS hi) f
JOIN runner_samples s ON s.sampled_at >= f.lo AND s.sampled_at < f.hi
GROUP BY s.runner_id;

-- name: ListRunnersForActivity :many
SELECT id, name, deleted_at FROM runners ORDER BY name, id;

-- name: ListSlotChanges :many
SELECT runner_id, agent_type, slots, enabled, changed_at
FROM runner_slot_changes
WHERE changed_at < @range_end::timestamptz
ORDER BY changed_at, id;

-- The quota readings that can hold in a range, each window of an account in
-- the order of time.
-- name: ListLimitReadings :many
SELECT a.name AS account, r."window", r.left_percent, r.resets_at, r.first_observed_at, r.last_observed_at
FROM provider_limit_readings r
JOIN provider_accounts a ON a.id = r.account_id
WHERE r.first_observed_at < @range_end::timestamptz
  AND r.last_observed_at > @observed_after::timestamptz
  AND (sqlc.narg('account')::text IS NULL OR a.name = sqlc.narg('account'))
  AND (sqlc.narg('window')::text IS NULL OR r."window" = sqlc.narg('window'))
ORDER BY a.name, r."window", r.first_observed_at, r.id;

-- The tasks the statistics of a half open range look at: those with a result, a
-- finished check or an ended run in it, and those that became done in it.
-- name: ListStatisticsTaskIDs :many
SELECT t.id
FROM tasks t
WHERE (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
  AND t.id IN (
    SELECT c.task_id FROM comments c
    WHERE (c.kind = 'result' OR (c.kind = 'system' AND c.code = 'pre_review_return')) AND c.created_at >= @range_start::timestamptz AND c.created_at < @range_end::timestamptz
    UNION
    SELECT k.task_id FROM checks k
    WHERE k.state = 'finished' AND k.finished_at >= @range_start::timestamptz AND k.finished_at < @range_end::timestamptz
    UNION
    SELECT s.task_id FROM runs r JOIN sessions s ON s.id = r.session_id
    WHERE r.ended_at >= @range_start::timestamptz AND r.ended_at < @range_end::timestamptz AND s.task_id IS NOT NULL
    UNION
    SELECT d.id FROM tasks d
    WHERE d.state = 'done' AND d.state_changed_at >= @range_start::timestamptz AND d.state_changed_at < @range_end::timestamptz
  );

-- What the statistics need of tasks. revision_id is the revision of the task, or
-- the newest one of the workflow it names, or else of the workflow of its
-- project, while it has none.
-- name: ListStatisticsTaskFacts :many
SELECT t.id, t.number, t.title, t.state, t.created_by, t.cancel_reason, t.project_id, p.name AS project_name,
       COALESCE(t.workflow_revision_id, w.revision_id) AS revision_id, t.created_at, t.state_changed_at
FROM tasks t
JOIN projects p ON p.id = t.project_id
JOIN workflows w ON w.id = COALESCE(t.workflow_id, p.workflow_id)
WHERE t.id = ANY(@task_ids::uuid[]);

-- The whole history of results of tasks, oldest first. The body only of a
-- result without a run, which is what a check wrote.
-- name: ListStatisticsResults :many
SELECT c.id, c.task_id, COALESCE(c.step_key, '')::text AS step_key, COALESCE(c.step_name, '')::text AS step_name,
       (c.kind = 'system') AS automatic, COALESCE(c.outcome, '')::text AS outcome, COALESCE(c.return_reason, '')::text AS return_reason, c.created_at,
       (CASE WHEN c.run_id IS NULL THEN c.body ELSE '' END)::text AS body
FROM comments c
WHERE (c.kind = 'result' OR (c.kind = 'system' AND c.code = 'pre_review_return')) AND c.task_id = ANY(@task_ids::uuid[])
ORDER BY c.task_id, c.created_at, c.id;

-- All runs of tasks, oldest first.
-- name: ListStatisticsRuns :many
SELECT s.task_id::uuid AS task_id, s.step_key, s.step_name, s.agent_type, s.model, s.runner_id, rn.name AS runner_name,
       r.state, COALESCE(r.outcome, '')::text AS outcome, COALESCE(r.failure, '')::text AS failure,
       COALESCE(r.account, '')::text AS account, r.created_at, r.started_at, r.ended_at,
       (r.usage_requests IS NOT NULL)::boolean AS has_usage, COALESCE(r.usage_cost_micros, 0)::bigint AS cost_micros,
       COALESCE(r.usage_input_tokens, 0)::bigint AS input_tokens, COALESCE(r.usage_output_tokens, 0)::bigint AS output_tokens,
       COALESCE(r.usage_cache_read_tokens, 0)::bigint AS cache_read_tokens,
       COALESCE(r.usage_cache_creation_tokens, 0)::bigint AS cache_creation_tokens
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN runners rn ON rn.id = s.runner_id
WHERE s.task_id = ANY(@task_ids::uuid[])
ORDER BY s.task_id, r.created_at, r.id;

-- The finished checks of a half open range with what they said.
-- name: ListStatisticsChecks :many
SELECT k.task_id, k.step_key, k.finished_at::timestamptz AS finished_at, COALESCE(k.detail, '')::text AS detail
FROM checks k
JOIN tasks t ON t.id = k.task_id
WHERE k.state = 'finished' AND k.finished_at >= @range_start::timestamptz AND k.finished_at < @range_end::timestamptz
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
ORDER BY k.finished_at, k.id;

-- The tasks that agents filed in a half open range.
-- name: ListStatisticsFindings :many
SELECT t.id, t.number, t.title, t.state, t.cancel_reason, t.project_id, p.name AS project_name, t.created_at
FROM tasks t
JOIN projects p ON p.id = t.project_id
WHERE t.created_by = 'agent' AND t.created_at >= @range_start::timestamptz AND t.created_at < @range_end::timestamptz
  AND (sqlc.narg('project_id')::uuid IS NULL OR t.project_id = sqlc.narg('project_id'))
ORDER BY t.created_at, t.id;

-- The turns of the orchestrator created in a half open range, by source and
-- stage, with the sums of all their runs, also of a run that ended later.
-- name: CountOrchestratorTurnUsage :many
SELECT t.source, t.stage, count(DISTINCT t.id) AS turns, count(r.id) AS runs,
       count(r.usage_requests) AS runs_with_usage, count(r.usage_cost_micros) AS runs_with_cost,
       COALESCE(sum(r.usage_input_tokens), 0)::bigint AS input_tokens,
       COALESCE(sum(r.usage_output_tokens), 0)::bigint AS output_tokens,
       COALESCE(sum(r.usage_cache_read_tokens), 0)::bigint AS cache_read_tokens,
       COALESCE(sum(r.usage_cache_creation_tokens), 0)::bigint AS cache_creation_tokens,
       COALESCE(sum(r.usage_cost_micros), 0)::bigint AS cost_micros
FROM orchestrator_turns t
LEFT JOIN sessions s ON s.orchestrator_turn_id = t.id
LEFT JOIN runs r ON r.session_id = s.id
WHERE t.created_at >= @range_start::timestamptz AND t.created_at < @range_end::timestamptz
GROUP BY t.source, t.stage
ORDER BY t.source, t.stage
LIMIT 10;

-- The decisions on the entries of the log created in a half open range, by row
-- of the authority. An entry with answered_at was a proposal. An open proposal,
-- a refused and a failed entry count nowhere.
-- name: CountOrchestratorDecisions :many
SELECT key,
       count(*) FILTER (WHERE state IN ('done', 'taken_back') AND answered_at IS NULL AND operation <> 'passOnTask') AS alone,
       count(*) FILTER (WHERE state IN ('done', 'taken_back') AND answered_at IS NOT NULL) AS accepted,
       count(*) FILTER (WHERE state = 'done' AND operation = 'passOnTask') AS passed_on,
       count(*) FILTER (WHERE state = 'declined') AS declined,
       count(*) FILTER (WHERE state = 'taken_back') AS taken_back
FROM orchestrator_log
WHERE created_at >= @range_start::timestamptz AND created_at < @range_end::timestamptz
GROUP BY key
ORDER BY key
LIMIT 100;

-- The answers a person gave in a half open range, with how long each took. A
-- task passed on is the stay its entry opened, both written in one transaction.
-- When a picked option of a question answered the task, the answer to the
-- question is the one case. Shortest first.
-- name: ListOrchestratorAnswerTimes :many
SELECT a.kind::text AS kind, a.seconds::double precision AS seconds
FROM (
    SELECT 'proposal' AS kind, extract(epoch FROM l.answered_at - l.created_at) AS seconds
    FROM orchestrator_log l
    WHERE l.answered_at >= @range_start::timestamptz AND l.answered_at < @range_end::timestamptz
    UNION ALL
    SELECT 'question', extract(epoch FROM q.updated_at - q.created_at)
    FROM orchestrator_questions q
    WHERE q.state = 'answered'
      AND q.updated_at >= @range_start::timestamptz AND q.updated_at < @range_end::timestamptz
    UNION ALL
    SELECT 'passed_on', extract(epoch FROM s.ended_at - s.started_at)
    FROM task_stays s
    WHERE s.audience = 'person'
      AND s.ended_at >= @range_start::timestamptz AND s.ended_at < @range_end::timestamptz
      AND EXISTS (
          SELECT 1 FROM orchestrator_log l
          WHERE l.task_id = s.task_id AND l.created_at = s.started_at
            AND l.operation = 'passOnTask' AND l.state = 'done')
      AND NOT EXISTS (
          SELECT 1 FROM orchestrator_question_effects f
          WHERE f.task_id = s.task_id AND f.state = 'applied' AND f.updated_at = s.ended_at)
) a
ORDER BY a.seconds, a.kind;
