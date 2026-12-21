-- SPDX-License-Identifier: Elastic-2.0

-- name: ListProviderAccounts :many
SELECT name, family, billing, extra_usage, reserve_percent, public_projects, quota_left_percent, quota_observed_at
FROM provider_accounts
ORDER BY name;

-- name: DeleteProviderAccountsNotIn :exec
DELETE FROM provider_accounts WHERE NOT (name = ANY(@names::text[]));

-- name: UpsertProviderAccount :exec
INSERT INTO provider_accounts (name, family, billing, extra_usage, reserve_percent, public_projects)
VALUES (@name, @family, @billing, @extra_usage, @reserve_percent, @public_projects)
ON CONFLICT (name) DO UPDATE
SET family = EXCLUDED.family, billing = EXCLUDED.billing, extra_usage = EXCLUDED.extra_usage,
    reserve_percent = EXCLUDED.reserve_percent, public_projects = EXCLUDED.public_projects, updated_at = now();

-- name: SetProviderQuota :exec
UPDATE provider_accounts
SET quota_left_percent = @quota_left_percent, quota_observed_at = @observed_at, updated_at = now()
WHERE name = @name;

-- name: ListCapacityAccountTypes :many
-- Which agent types use which account, to check the family of an account. Only
-- capacities with slots count: one with 0 slots is off.
SELECT DISTINCT account, agent_type FROM runner_capacities WHERE slots > 0;

-- name: ListAccountNamesInUse :many
SELECT DISTINCT account FROM runner_capacities;

-- name: EnsureProviderAccount :exec
-- A runner that names an account no admin made yet gets a row with unknown billing.
INSERT INTO provider_accounts (name, family) VALUES (@name, @family) ON CONFLICT (name) DO NOTHING;

-- name: GetProviderAccountFamily :one
SELECT family FROM provider_accounts WHERE name = @name;

-- name: LockProviderAccounts :exec
SELECT pg_advisory_xact_lock(hashtext('provider_accounts'));
