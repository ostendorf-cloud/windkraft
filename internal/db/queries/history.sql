-- SPDX-License-Identifier: Elastic-2.0

-- Ends the open stay of a task when its state, step, step status or audience
-- are no longer the ones of the task.
-- name: CloseChangedStay :exec
UPDATE task_stays s
SET ended_at = GREATEST(now(), s.started_at), updated_at = now()
FROM tasks t
WHERE t.id = @task_id AND s.task_id = t.id AND s.ended_at IS NULL
  AND (s.state, s.step_key, s.step_status, s.audience) IS DISTINCT FROM
      (t.state, t.step_key, t.step_status,
       CASE WHEN t.state = 'needs_attention' OR t.step_status = 'waiting_for_person' THEN t.attention_audience ELSE '' END);

-- Opens a stay for a task that has none and is not done or canceled. It never
-- starts before the last one ended: now() is the start of the transaction, and
-- one that started earlier can get the task later.
-- name: OpenStay :exec
INSERT INTO task_stays (task_id, state, step_key, step_status, audience, started_at)
SELECT t.id, t.state, t.step_key, t.step_status,
       CASE WHEN t.state = 'needs_attention' OR t.step_status = 'waiting_for_person' THEN t.attention_audience ELSE '' END,
       GREATEST(now(), (SELECT max(p.ended_at) FROM task_stays p WHERE p.task_id = t.id))
FROM tasks t
WHERE t.id = @task_id AND t.state NOT IN ('done', 'canceled')
  AND NOT EXISTS (SELECT 1 FROM task_stays s WHERE s.task_id = t.id AND s.ended_at IS NULL);

-- The waiting tasks, locked for the writing of their reasons. A task that is
-- being changed right now is left out: its change ends the stay. With
-- not_reason only the tasks whose open stay names another reason are locked.
-- name: LockWaitingTasks :many
SELECT id, COALESCE(step_key, '')::text AS step_key
FROM tasks
WHERE state = 'active' AND step_status = 'waiting'
  AND (sqlc.narg('ids')::uuid[] IS NULL OR id = ANY(sqlc.narg('ids')::uuid[]))
  AND (sqlc.narg('not_reason')::text IS NULL OR EXISTS (
      SELECT 1 FROM task_stays s
      WHERE s.task_id = tasks.id AND s.ended_at IS NULL AND s.reason <> sqlc.narg('not_reason')::text))
FOR NO KEY UPDATE SKIP LOCKED;

-- Ends the open waiting stays that name another reason and opens stays with the
-- new one. task_ids and reasons belong together by position.
-- name: ChangeStayReasons :execrows
WITH wanted AS (
    SELECT unnest(@task_ids::uuid[]) AS task_id, unnest(@reasons::text[]) AS reason
), closed AS (
    UPDATE task_stays s
    SET ended_at = GREATEST(now(), s.started_at), updated_at = now()
    FROM wanted w
    WHERE s.task_id = w.task_id AND s.ended_at IS NULL AND s.step_status = 'waiting'
      AND s.reason <> '' AND s.reason <> w.reason
    RETURNING s.task_id, s.state, s.step_key, s.step_status, s.audience, w.reason AS new_reason, s.ended_at
)
INSERT INTO task_stays (task_id, state, step_key, step_status, audience, reason, started_at)
SELECT task_id, state, step_key, step_status, audience, new_reason, ended_at FROM closed;

-- Names the reason of the open waiting stays that have none.
-- name: FillStayReasons :execrows
UPDATE task_stays s
SET reason = w.reason, updated_at = now()
FROM (SELECT unnest(@task_ids::uuid[]) AS task_id, unnest(@reasons::text[]) AS reason) w
WHERE s.task_id = w.task_id AND s.ended_at IS NULL AND s.step_status = 'waiting' AND s.reason = '';

-- Ends the open waiting stays that still name a reason that is over and opens
-- stays without one.
-- name: ClearStayReason :execrows
WITH closed AS (
    UPDATE task_stays s
    SET ended_at = GREATEST(now(), s.started_at), updated_at = now()
    WHERE s.ended_at IS NULL AND s.step_status = 'waiting' AND s.reason = @reason::text
    RETURNING s.task_id, s.state, s.step_key, s.step_status, s.audience, s.ended_at
)
INSERT INTO task_stays (task_id, state, step_key, step_status, audience, started_at)
SELECT task_id, state, step_key, step_status, audience, ended_at FROM closed;

-- Writes the slots of every program of a runner that differ from the newest row.
-- The slots of the accounts of a program are added up. A program that the runner
-- no longer has gets a row with 0 slots. A new row never stands before the
-- newest one, because the clock can step back. enabled of a row says whether
-- the runner took work, so it is false outside its hours too.
-- name: RecordSlotChanges :exec
WITH newest AS (
    SELECT DISTINCT ON (runner_id, agent_type) runner_id, agent_type, slots, enabled, changed_at
    FROM runner_slot_changes
    ORDER BY runner_id, agent_type, changed_at DESC, id DESC
), present AS (
    SELECT c.runner_id, c.agent_type, SUM(c.slots)::integer AS slots, r.takes_work AS enabled
    FROM runner_capacities c
    JOIN runners r ON r.id = c.runner_id
    GROUP BY c.runner_id, c.agent_type, r.takes_work
), wanted AS (
    SELECT runner_id, agent_type, slots, enabled FROM present
    UNION ALL
    SELECT n.runner_id, n.agent_type, 0, r.takes_work
    FROM newest n
    JOIN runners r ON r.id = n.runner_id
    WHERE NOT EXISTS (SELECT 1 FROM present p WHERE p.runner_id = n.runner_id AND p.agent_type = n.agent_type)
)
INSERT INTO runner_slot_changes (runner_id, agent_type, slots, enabled, changed_at)
SELECT w.runner_id, w.agent_type, w.slots, w.enabled, GREATEST(now(), n.changed_at + interval '1 microsecond')
FROM wanted w
LEFT JOIN newest n ON n.runner_id = w.runner_id AND n.agent_type = w.agent_type
WHERE n.runner_id IS NULL OR (n.slots, n.enabled) IS DISTINCT FROM (w.slots, w.enabled);

-- One writer at a time for the readings of an account.
-- name: LockAccountForReadings :exec
SELECT id FROM provider_accounts WHERE name = @name FOR NO KEY UPDATE;

-- Moves the newest reading of each window to the stored observation while the
-- value holds: the same share left, a reset time within five minutes and no gap
-- longer than max_age.
-- name: ExtendLimitReadings :exec
UPDATE provider_limit_readings r
SET last_observed_at = l.observed_at, updated_at = now()
FROM provider_account_limits l
JOIN provider_accounts a ON a.id = l.account_id
WHERE a.name = @name AND r.account_id = l.account_id AND r."window" = l."window"
  AND r.id = (SELECT n.id FROM provider_limit_readings n
              WHERE n.account_id = l.account_id AND n."window" = l."window"
              ORDER BY n.first_observed_at DESC, n.id DESC LIMIT 1)
  AND l.left_percent = r.left_percent
  AND (l.resets_at IS NOT DISTINCT FROM r.resets_at
       OR abs(EXTRACT(EPOCH FROM (l.resets_at - r.resets_at))) <= 300)
  AND l.observed_at > r.last_observed_at
  AND l.observed_at <= r.last_observed_at + make_interval(secs => @max_age_seconds::int);

-- Adds a reading for each window with a value that the newest reading does not
-- hold. It runs after ExtendLimitReadings.
-- name: InsertLimitReadings :exec
INSERT INTO provider_limit_readings (account_id, "window", left_percent, resets_at, first_observed_at, last_observed_at)
SELECT l.account_id, l."window", l.left_percent, l.resets_at, l.observed_at, l.observed_at
FROM provider_account_limits l
JOIN provider_accounts a ON a.id = l.account_id
LEFT JOIN LATERAL (
    SELECT n.left_percent, n.resets_at, n.last_observed_at FROM provider_limit_readings n
    WHERE n.account_id = l.account_id AND n."window" = l."window"
    ORDER BY n.first_observed_at DESC, n.id DESC LIMIT 1
) r ON true
WHERE a.name = @name AND l.left_percent IS NOT NULL
  AND (r.last_observed_at IS NULL
       OR (l.observed_at > r.last_observed_at
           AND NOT (l.left_percent = r.left_percent
                    AND (l.resets_at IS NOT DISTINCT FROM r.resets_at
                         OR COALESCE(abs(EXTRACT(EPOCH FROM (l.resets_at - r.resets_at))) <= 300, false))
                    AND l.observed_at <= r.last_observed_at + make_interval(secs => @max_age_seconds::int))));

-- The newest stay of a task in the backlog. The way back of a park or a start of
-- the orchestrator holds while it is the one the action left.
-- name: GetNewestBacklogStay :one
SELECT id, ended_at FROM task_stays
WHERE task_id = @task_id AND state = 'backlog'
ORDER BY started_at DESC, id DESC
LIMIT 1;

-- name: ExpireTaskStays :execrows
DELETE FROM task_stays
WHERE id IN (
    SELECT s.id FROM task_stays s
    WHERE s.ended_at < @before::timestamptz
    ORDER BY s.ended_at
    LIMIT @page_size::int
);

-- The newest row of each runner and program stays: it is the current value.
-- name: ExpireSlotChanges :execrows
DELETE FROM runner_slot_changes
WHERE id IN (
    SELECT c.id FROM runner_slot_changes c
    WHERE c.changed_at < @before::timestamptz
      AND EXISTS (SELECT 1 FROM runner_slot_changes n
                  WHERE n.runner_id = c.runner_id AND n.agent_type = c.agent_type
                    AND (n.changed_at, n.id) > (c.changed_at, c.id))
    ORDER BY c.changed_at
    LIMIT @page_size::int
);

-- name: ExpireLimitReadings :execrows
DELETE FROM provider_limit_readings
WHERE id IN (
    SELECT r.id FROM provider_limit_readings r
    WHERE r.last_observed_at < @before::timestamptz
    ORDER BY r.last_observed_at
    LIMIT @page_size::int
);
