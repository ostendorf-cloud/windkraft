-- SPDX-License-Identifier: Elastic-2.0

-- name: CreateRental :one
INSERT INTO rentals (name, server_type, location, hours, priority, slots, host_id, created_by, price_hourly, price_monthly, currency, created_at)
VALUES (@name, @server_type, @location, @hours, @priority, @slots, @host_id::uuid, sqlc.narg('created_by'), CAST(@price_hourly::text AS numeric), CAST(@price_monthly::text AS numeric), @currency, @created_at)
RETURNING id;

-- name: GetRental :one
SELECT r.id, r.name, r.server_type, r.location, r.hours, r.priority, r.slots, r.state, r.stop_runs, r.host_id,
       h.runner_id, r.price_hourly::float8 AS price_hourly, r.price_monthly::float8 AS price_monthly, r.currency,
       r.firewall_id, r.server_id, r.resource_ids, r.ends_at, r.server_created_at, r.server_deleted_at,
       r.firewall_delete_started_at, r.message_reason, r.message_sent_at, r.ended_at, r.waiting_for, r.created_at
FROM rentals r
LEFT JOIN hosts h ON h.id = r.host_id
WHERE r.id = @id;

-- name: LockRental :one
SELECT state FROM rentals WHERE id = @id FOR UPDATE;

-- name: ListRentals :many
-- The newest first. Without a state the ones that did not end. The columns are those of GetRental.
SELECT r.id, r.name, r.server_type, r.location, r.hours, r.priority, r.slots, r.state, r.stop_runs, r.host_id,
       h.runner_id, r.price_hourly::float8 AS price_hourly, r.price_monthly::float8 AS price_monthly, r.currency,
       r.firewall_id, r.server_id, r.resource_ids, r.ends_at, r.server_created_at, r.server_deleted_at,
       r.firewall_delete_started_at, r.message_reason, r.message_sent_at, r.ended_at, r.waiting_for, r.created_at
FROM rentals r
LEFT JOIN hosts h ON h.id = r.host_id
WHERE (CASE WHEN sqlc.narg('state')::text IS NULL THEN r.state <> 'ended' ELSE r.state = sqlc.narg('state')::text END)
  AND (sqlc.narg('before_id')::uuid IS NULL OR r.id < sqlc.narg('before_id')::uuid)
ORDER BY r.id DESC
LIMIT @page_size::int;

-- name: ListLiveRentals :many
SELECT id FROM rentals WHERE state <> 'ended' ORDER BY id LIMIT 1000;

-- name: GetLiveRentalOfHost :one
SELECT id, name, priority, state, slots FROM rentals WHERE host_id = @host_id::uuid AND state <> 'ended' LIMIT 1;

-- name: ActivateRental :execrows
UPDATE rentals SET state = 'active', firewall_id = @firewall_id::bigint, ends_at = @ends_at::timestamptz, updated_at = now()
WHERE id = @id AND state = 'preparing';

-- name: EndRental :execrows
-- Starts the end. stop_runs stays set once somebody asked for it.
UPDATE rentals SET state = 'ending', stop_runs = stop_runs OR @stop_runs, updated_at = now()
WHERE id = @id AND state <> 'ended';

-- name: SetRentalServer :exec
UPDATE rentals SET server_id = @server_id::bigint, server_created_at = @server_created_at::timestamptz, updated_at = now() WHERE id = @id;

-- name: SetRentalResources :exec
UPDATE rentals SET resource_ids = @resource_ids, updated_at = now() WHERE id = @id;

-- name: SetRentalServerDeleted :exec
UPDATE rentals SET server_deleted_at = @at::timestamptz, updated_at = now() WHERE id = @id AND server_deleted_at IS NULL;

-- name: SetRentalFirewallDeleteStarted :exec
UPDATE rentals SET firewall_delete_started_at = @at::timestamptz, updated_at = now() WHERE id = @id AND firewall_delete_started_at IS NULL;

-- name: SetRentalWaiting :execrows
UPDATE rentals SET waiting_for = sqlc.narg('waiting_for'), updated_at = now()
WHERE id = @id AND waiting_for IS DISTINCT FROM sqlc.narg('waiting_for');

-- name: SetRentalMessage :exec
UPDATE rentals SET message_reason = sqlc.narg('reason'), message_sent_at = sqlc.narg('sent_at'), updated_at = now() WHERE id = @id;

-- name: FinishRental :exec
UPDATE rentals SET state = 'ended', ended_at = @ended_at::timestamptz, waiting_for = NULL, updated_at = now() WHERE id = @id;

-- name: ListRunningTasksOfRunners :many
-- At most 200 tasks for each runner.
SELECT w.runner_id::uuid AS runner_id, l.id, l.number, l.title
FROM unnest(@runner_ids::uuid[]) AS w(runner_id)
CROSS JOIN LATERAL (
    SELECT DISTINCT t.id, t.number, t.title
    FROM runs r
    JOIN sessions s ON s.id = r.session_id
    JOIN tasks t ON t.id = s.task_id
    WHERE s.runner_id = w.runner_id AND r.state IN ('starting', 'running')
    ORDER BY t.number
    LIMIT 200
) l
ORDER BY w.runner_id, l.number;

-- name: CountCheckingTasksOfRunner :one
SELECT count(*) FROM tasks WHERE runner_id = @runner_id::uuid AND state = 'active' AND step_status = 'checking';

-- name: RunnerEverHadWork :one
-- Whether anything of a task may be on the machine of the runner.
SELECT (EXISTS (SELECT 1 FROM sessions s WHERE s.runner_id = @runner_id::uuid)
    OR EXISTS (SELECT 1 FROM tasks t WHERE t.runner_id = @runner_id::uuid)
    OR EXISTS (SELECT 1 FROM kept_workspaces k WHERE k.runner_id = @runner_id::uuid))::boolean AS had_work;
