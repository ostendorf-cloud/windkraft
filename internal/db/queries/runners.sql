-- SPDX-License-Identifier: Elastic-2.0

-- name: CreateRunner :one
-- A runner without a priority gets 0.
INSERT INTO runners (name, enabled, read_access, token_hash, priority)
VALUES (@name, @enabled, @read_access, @token_hash, COALESCE(sqlc.narg(priority)::int, 0))
RETURNING id;

-- name: GetRunner :one
SELECT id, name, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access, refused_reason, refused_until, not_ready_cause, not_ready_reason, not_ready_since, priority, boundary_state, boundary_reason, hours, outside_hours_until, takes_work, platform
FROM runners_public
WHERE id = @id;

-- name: ListRunners :many
SELECT id, name, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access, refused_reason, refused_until, not_ready_cause, not_ready_reason, not_ready_since, priority, boundary_state, boundary_reason, hours, outside_hours_until, takes_work, platform
FROM runners_public
WHERE (name, id) > (@after_name::text, @after_id::uuid)
ORDER BY name, id
LIMIT @page_size::int;

-- name: UpdateRunner :one
-- Without a priority the stored one stays. resumed_at changes only when a
-- paused runner is enabled again inside its hours.
UPDATE runners
SET name = @name, enabled = @enabled, read_access = @read_access, priority = COALESCE(sqlc.narg(priority)::int, priority), updated_at = now(),
    resumed_at = CASE WHEN @enabled AND NOT enabled AND outside_hours_until IS NULL THEN now() ELSE resumed_at END
WHERE id = @id AND deleted_at IS NULL
RETURNING id;

-- name: SetRunnerTokenHash :one
UPDATE runners
SET token_hash = @token_hash, updated_at = now()
WHERE id = @id AND deleted_at IS NULL
RETURNING id;

-- name: DeleteRunnerCapacities :exec
-- Removes the capacities that are not in the list of "agent type/account". A capacity that
-- stays keeps its sign-in state.
DELETE FROM runner_capacities WHERE runner_id = @runner_id AND NOT ((agent_type || '/' || COALESCE(account, '')) = ANY(@keep::text[]));

-- name: InsertRunnerCapacities :exec
-- A capacity that exists keeps its login and its sign-in state. An empty account is stored as none.
INSERT INTO runner_capacities (runner_id, agent_type, slots, account, login)
SELECT @runner_id::uuid, unnest(@agent_types::text[]), unnest(@slots::int[]), NULLIF(unnest(@accounts::text[]), ''), unnest(@logins::text[])
ON CONFLICT (runner_id, agent_type, account) DO UPDATE
SET slots = EXCLUDED.slots, updated_at = now();

-- name: SetDefaultCapacityAccount :exec
-- The account of the default login changes and the sign-in state stays. An empty account is none.
UPDATE runner_capacities
SET account = NULLIF(@account::text, ''), updated_at = now()
WHERE runner_id = @runner_id AND agent_type = @agent_type AND login = '';

-- name: ListRunnerCapacities :many
SELECT runner_id, agent_type, slots, account, login, sign_in_state, sign_in_kind, sign_in_ends_at, sign_in_reason, sign_in_checked_at
FROM runner_capacities
WHERE runner_id = ANY(@runner_ids::uuid[])
ORDER BY runner_id, agent_type, login, account;

-- name: ExistingRunnerIDs :many
SELECT id
FROM runners
WHERE id = ANY(@ids::uuid[]) AND deleted_at IS NULL;

-- The one query that reads the hash: the lookup by the token a runner presents.
-- name: GetRunnerByTokenHash :one
SELECT id, name, enabled, last_seen_at, version, agent_types, problems, created_at, updated_at, read_access
FROM runners
WHERE token_hash = @token_hash AND deleted_at IS NULL;

-- name: SetCapacitySignIn :exec
-- The sign-in state a runner reported for one login of an agent type. Nothing else is stored of it.
UPDATE runner_capacities
SET sign_in_state = @state, sign_in_kind = @kind, sign_in_ends_at = @ends_at, sign_in_reason = @reason, sign_in_checked_at = @checked_at
WHERE runner_id = @runner_id AND agent_type = @agent_type AND login = @login
  AND NOT (agent_type = 'codex' AND sign_in_state = 'signed_out' AND @state = 'unknown');

-- name: ResetCapacitySignIn :exec
-- Only a positive sign-in clears a known Codex sign-out.
UPDATE runner_capacities
SET sign_in_state = 'unknown', sign_in_kind = NULL, sign_in_ends_at = NULL, sign_in_reason = NULL, sign_in_checked_at = NULL
WHERE runner_id = @runner_id AND NOT ((agent_type || '/' || login) = ANY(@reported::text[]))
  AND NOT (agent_type = 'codex' AND sign_in_state = 'signed_out');

-- name: MarkCapacitiesOutdated :execrows
-- A runner that cannot use a further login says nothing about it: the state names why.
UPDATE runner_capacities
SET sign_in_state = 'unknown', sign_in_kind = NULL, sign_in_ends_at = NULL, sign_in_reason = 'runner_outdated', sign_in_checked_at = @checked_at
WHERE runner_id = @runner_id AND login <> '' AND sign_in_reason IS DISTINCT FROM 'runner_outdated'
  AND NOT (agent_type = 'codex' AND sign_in_state = 'signed_out');

-- name: ListFurtherAccounts :many
-- The accounts of a runner that have a login of their own.
SELECT agent_type, login FROM runner_capacities
WHERE runner_id = @runner_id AND login <> ''
ORDER BY agent_type, login;

-- name: GetRunnerEnabled :one
SELECT enabled FROM runners WHERE id = @id AND deleted_at IS NULL FOR UPDATE;

-- name: SetRunnerEnabled :one
UPDATE runners SET enabled = @enabled, updated_at = now(),
    resumed_at = CASE WHEN @enabled AND NOT enabled AND outside_hours_until IS NULL THEN now() ELSE resumed_at END
WHERE id = @id AND deleted_at IS NULL RETURNING id;

-- name: SetRunnerSlots :execrows
-- The slots of one capacity the runner has. It adds none and keeps the account.
UPDATE runner_capacities
SET slots = @slots, updated_at = now()
WHERE runner_id = @runner_id AND agent_type = @agent_type AND account IS NOT DISTINCT FROM sqlc.narg('account')::text;

-- name: RunnerHostBusy :one
-- Whether an operation of the host of the runner runs.
SELECT EXISTS (SELECT 1 FROM hosts h JOIN host_operations o ON o.host_id = h.id AND o.state = 'running'
               WHERE h.runner_id = @runner_id::uuid);

-- name: ListBriefRunners :many
-- The runners as the brief of the orchestrator lists them.
SELECT r.id, r.name, r.enabled, r.version,
       EXISTS (SELECT 1 FROM hosts h WHERE h.runner_id = r.id) AS managed,
       EXISTS (SELECT 1 FROM hosts h JOIN host_operations o ON o.host_id = h.id AND o.state = 'running'
               WHERE h.runner_id = r.id) AS operation_runs
FROM runners r
WHERE r.deleted_at IS NULL
ORDER BY r.name, r.id
LIMIT @page_size::int;

-- name: GetRunnerHours :one
SELECT hours FROM runners WHERE id = @id AND deleted_at IS NULL;

-- name: SetRunnerHours :execrows
-- Writes the hours and until when the runner is outside them, only while the stored hours are
-- still the ones that were read. An enabled runner that comes back into its hours is resumed at
-- the time of the server.
UPDATE runners
SET hours = sqlc.narg(hours)::jsonb, outside_hours_until = sqlc.narg(outside_hours_until)::timestamptz,
    resumed_at = CASE WHEN enabled AND outside_hours_until IS NOT NULL AND sqlc.narg(outside_hours_until)::timestamptz IS NULL
                      THEN @now::timestamptz ELSE resumed_at END
WHERE id = @id AND deleted_at IS NULL AND hours IS NOT DISTINCT FROM sqlc.narg(read_hours)::jsonb;

-- name: ListTaskNumbers :many
SELECT id, number FROM tasks WHERE id = ANY(@ids::uuid[]);

-- name: ShareRunnerIDs :many
-- The runners of the list that exist, held until the transaction ends, so none
-- of them is deleted while a project or an account is written for it.
SELECT id
FROM runners
WHERE id = ANY(@ids::uuid[]) AND deleted_at IS NULL
ORDER BY id
FOR SHARE;

-- name: ShareRunner :one
-- Held by everything that starts work on a runner, before it locks the task.
-- The lock waits for a refusal that is committing, so the row is the newest one.
SELECT takes_work, not_ready_since, refused_until FROM runners WHERE id = @id AND deleted_at IS NULL FOR SHARE;

-- name: ShareRunnerCapacity :one
SELECT c.slots, c.sign_in_state, c.sign_in_kind, a.billing
FROM runner_capacities c
JOIN provider_accounts a ON a.name = c.account
WHERE c.runner_id = @runner_id AND c.agent_type = @agent_type
  AND c.account = @account::text AND c.login = @login
FOR SHARE OF c;

-- name: LockRunnerDeletes :exec
-- One delete at a time, so two of them cannot empty the list of a project together.
SELECT pg_advisory_xact_lock(hashtext('runner_deletes'));

-- name: LockRunnerForDelete :one
SELECT name, enabled, read_access FROM runners WHERE id = @id AND deleted_at IS NULL FOR NO KEY UPDATE;

-- name: CountHostsOfRunner :one
SELECT count(*) FROM hosts WHERE runner_id = @runner_id::uuid;

-- name: ListUnfinishedTasksOfRunner :many
-- The tasks bound to a runner that are not finished, with the state of their
-- newest run that was sent, empty when they have none.
SELECT t.id, t.number, t.title,
       COALESCE((SELECT r.state FROM runs r JOIN sessions s ON s.id = r.session_id
                 WHERE s.task_id = t.id AND NOT r.not_sent ORDER BY r.write_order DESC, r.created_at DESC, r.id DESC LIMIT 1), '')::text AS last_run_state
FROM tasks t
WHERE t.runner_id = @runner_id::uuid AND t.state NOT IN ('done', 'canceled')
ORDER BY t.number;

-- name: ListTasksOfDeletedRunners :many
SELECT t.id, r.id AS runner_id, r.read_access,
       COALESCE((SELECT ru.state FROM runs ru JOIN sessions s ON s.id = ru.session_id
                 WHERE s.task_id = t.id AND NOT ru.not_sent ORDER BY ru.write_order DESC, ru.created_at DESC, ru.id DESC LIMIT 1), '')::text AS last_run_state
FROM tasks t
JOIN runners r ON r.id = t.runner_id
WHERE r.deleted_at IS NOT NULL AND t.state NOT IN ('done', 'canceled')
LIMIT @page_size::int;

-- name: ListProjectsOnlyOnRunner :many
-- The projects, archived ones too, whose list of runners holds only this one.
SELECT p.name
FROM projects p
JOIN project_runners pr ON pr.project_id = p.id AND pr.runner_id = @runner_id::uuid
WHERE NOT EXISTS (SELECT 1 FROM project_runners o WHERE o.project_id = p.id AND o.runner_id <> @runner_id::uuid)
ORDER BY p.name;

-- name: EndSessionsOfRunner :many
UPDATE sessions SET ended = true, updated_at = now()
WHERE runner_id = @runner_id AND NOT ended
RETURNING id, task_id;

-- name: DeleteRunnerFromProjects :many
DELETE FROM project_runners WHERE runner_id = @runner_id RETURNING project_id;

-- name: MarkRunnerDeleted :exec
-- The new hash is of a token nobody knows.
UPDATE runners
SET deleted_at = now(), enabled = false, token_hash = @token_hash, updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: GetRunnerName :one
-- Also of a deleted runner: the history keeps the name.
SELECT name FROM runners WHERE id = @id;

-- The projects the runners get no run of at the given time, with their names.
-- name: ListRunnerRefusedProjects :many
SELECT f.runner_id, f.project_id, p.name AS project_name, f.reason, f.refused_until
FROM runner_project_refusals f
JOIN projects p ON p.id = f.project_id
WHERE f.runner_id = ANY(@runner_ids::uuid[]) AND f.refused_until > @now::timestamptz
ORDER BY p.name, p.id;
