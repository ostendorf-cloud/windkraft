-- SPDX-License-Identifier: Elastic-2.0

-- name: ListProviderAccounts :many
SELECT id, name, family, billing, extra_usage, reserve_percent, public_projects
FROM provider_accounts
ORDER BY name;

-- name: GetProviderAccount :one
SELECT id, name, family, billing, extra_usage, reserve_percent, public_projects, login_name
FROM provider_accounts
WHERE name = @name;

-- name: CreateProviderAccount :exec
INSERT INTO provider_accounts (name, family, billing, reserve_percent, public_projects)
VALUES (@name, @family, @billing, @reserve_percent, @public_projects);

-- name: UpdateProviderAccount :exec
UPDATE provider_accounts
SET family = @family, billing = @billing, reserve_percent = @reserve_percent, public_projects = @public_projects, updated_at = now()
WHERE name = @name;

-- name: DeleteProviderAccount :exec
DELETE FROM provider_accounts WHERE name = @name;

-- name: CountCapacitiesOfAccount :one
SELECT count(*)::bigint FROM runner_capacities WHERE account = @name::text;

-- name: ListProviderLimits :many
SELECT a.name AS account, l."window", l.left_percent, l.resets_at, l.observed_at, l.unavailable
FROM provider_account_limits l
JOIN provider_accounts a ON a.id = l.account_id
ORDER BY a.name, l."window";

-- name: DeleteStaleProviderLimits :exec
-- Drops the windows an account no longer reports, once their reading is too old to count anyway.
-- Another runner of the same account may still report a window this runner does not.
DELETE FROM provider_account_limits
WHERE account_id = (SELECT id FROM provider_accounts WHERE name = @name)
  AND NOT ("window" = ANY(@windows::text[])) AND observed_at < @older_than::timestamptz;

-- name: LimitWindowAtReset :one
-- A finish only reports the reset minute. Shared minutes leave the pause on its timer.
SELECT min(l."window")::text AS limit_window
FROM provider_account_limits l JOIN provider_accounts a ON a.id = l.account_id
WHERE a.name = @name AND l.left_percent IS NOT NULL AND l.unavailable IS NULL
  AND l.observed_at BETWEEN @oldest::timestamptz AND @hit_at::timestamptz
  AND l.resets_at > @hit_at::timestamptz
  AND l.resets_at >= @minute_start::timestamptz
  AND l.resets_at < @minute_end::timestamptz
HAVING count(*) = 1;

-- name: UpsertProviderLimits :many
-- The readings of one account. An account can sit on several runners, so a reading is not
-- replaced by one that has no value, nor by an older one. A reading that is too old to count is.
INSERT INTO provider_account_limits (account_id, "window", left_percent, resets_at, observed_at, unavailable)
SELECT a.id, l."window", l.left_percent, l.resets_at, l.observed_at, l.unavailable
FROM provider_accounts a,
     jsonb_to_recordset(@limits::jsonb) AS l("window" text, left_percent int, resets_at timestamptz, observed_at timestamptz, unavailable text)
WHERE a.name = @name
ON CONFLICT (account_id, "window") DO UPDATE
SET left_percent = EXCLUDED.left_percent, resets_at = EXCLUDED.resets_at,
    observed_at = EXCLUDED.observed_at, unavailable = EXCLUDED.unavailable, updated_at = now()
WHERE provider_account_limits.left_percent IS NULL
   OR provider_account_limits.observed_at < EXCLUDED.observed_at - make_interval(secs => @max_age_seconds::int)
   OR (EXCLUDED.left_percent IS NOT NULL AND EXCLUDED.observed_at >= provider_account_limits.observed_at)
RETURNING "window";

-- name: ListAccountRunners :many
-- The runners an account is on, with the sign-in state the runner reported.
SELECT c.account::text AS account, c.login, c.runner_id, r.name AS runner_name, r.last_seen_at, r.agent_types, c.agent_type, c.slots,
       c.sign_in_state, c.sign_in_kind, c.sign_in_ends_at, c.sign_in_reason, c.sign_in_checked_at
FROM runner_capacities c
JOIN runners r ON r.id = c.runner_id
WHERE r.deleted_at IS NULL AND c.account IS NOT NULL
ORDER BY c.account, r.name, c.agent_type;

-- name: AccountTokensSince :many
-- The tokens of all four kinds per account of the runs that ended since a time.
SELECT account::text AS account,
       COALESCE(sum(COALESCE(usage_input_tokens, 0) + COALESCE(usage_output_tokens, 0)
           + COALESCE(usage_cache_read_tokens, 0) + COALESCE(usage_cache_creation_tokens, 0)), 0)::bigint AS tokens
FROM runs
WHERE ended_at >= @since::timestamptz AND account IS NOT NULL
GROUP BY account;

-- name: ListTypeCapacities :many
-- The accounts of one agent type on a runner, the default login first.
SELECT account, login, slots FROM runner_capacities
WHERE runner_id = @runner_id AND agent_type = @agent_type
ORDER BY login, account;

-- name: InsertCapacity :exec
INSERT INTO runner_capacities (runner_id, agent_type, slots, account, login)
VALUES (@runner_id, @agent_type, @slots, @account::text, @login);

-- name: ReplaceDefaultCapacityAccount :exec
-- Another account takes the default login. A capacity without an account keeps its sign-in state:
-- the login on the host is the same.
UPDATE runner_capacities
SET account = @account::text, slots = GREATEST(slots, 1),
    sign_in_state = CASE WHEN COALESCE(account, @account::text) = @account::text THEN sign_in_state ELSE 'unknown' END,
    updated_at = now()
WHERE runner_id = @runner_id AND agent_type = @agent_type AND login = '';

-- name: EnsureCapacitySlot :exec
UPDATE runner_capacities
SET slots = GREATEST(slots, 1), updated_at = now()
WHERE runner_id = @runner_id AND agent_type = @agent_type AND account = @account::text;

-- name: SetCapacitySlots :exec
UPDATE runner_capacities
SET slots = @slots, updated_at = now()
WHERE runner_id = @runner_id AND agent_type = @agent_type AND account = @account::text;

-- name: DeleteCapacity :exec
DELETE FROM runner_capacities WHERE runner_id = @runner_id AND agent_type = @agent_type AND account = @account::text;

-- name: DeleteCapacitiesOfAccount :many
-- Takes the account off every runner and returns these runners.
DELETE FROM runner_capacities WHERE account = @account::text RETURNING runner_id;

-- name: ListCapacityAccountTypes :many
-- Which agent types use which account, to check the family of an account. A capacity
-- with 0 slots counts too: it is listed under the account.
SELECT DISTINCT account::text AS account, agent_type FROM runner_capacities WHERE account IS NOT NULL;

-- name: ListAccountNamesOfFamily :many
-- At most two names: a new capacity takes an account only when it is the one of its family.
SELECT name FROM provider_accounts WHERE family = @family ORDER BY name LIMIT 2;

-- name: GetProviderAccountFamily :one
SELECT family FROM provider_accounts WHERE name = @name;

-- name: GetProviderAccountLogin :one
SELECT login_name FROM provider_accounts WHERE name = @name;

-- name: LockProviderAccounts :exec
SELECT pg_advisory_xact_lock(hashtext('provider_accounts'));

-- name: ListAccountFamilies :many
SELECT name, family FROM provider_accounts WHERE name = ANY(@names::text[]);

-- name: ListWorkflowsNamingAccount :many
-- The workflows whose run settings name the account on a step of the newest
-- revision, or of a revision an open task is pinned to.
SELECT w.name
FROM workflows w
WHERE EXISTS (
    SELECT 1
    FROM jsonb_each(w.run_settings) AS s(step_key, setting)
    WHERE (jsonb_path_exists(s.setting, '$.run ? (@.account == $account)', jsonb_build_object('account', @account::text))
           OR jsonb_path_exists(s.setting, '$.fallbacks[*] ? (@.account == $account)', jsonb_build_object('account', @account::text)))
      AND EXISTS (
          SELECT 1
          FROM workflow_revisions r
          CROSS JOIN jsonb_array_elements(r.document -> 'steps') AS st(step)
          WHERE r.workflow_id = w.id AND st.step ->> 'key' = s.step_key
            AND ((r.id = w.revision_id AND w.deleted_at IS NULL)
                 OR EXISTS (SELECT 1 FROM tasks t WHERE t.workflow_revision_id = r.id AND t.state NOT IN ('done', 'canceled')))))
ORDER BY w.name;

-- name: SettingsNamingAccount :many
-- The settings that name the account in a choice.
SELECT n::text AS setting FROM (
    SELECT 'default_run' AS n FROM settings WHERE default_run ->> 'account' = @account::text
    UNION ALL
    SELECT 'sort_run' FROM orchestrator WHERE sort_run ->> 'account' = @account::text
    UNION ALL
    SELECT 'decide_run' FROM orchestrator WHERE decide_run ->> 'account' = @account::text
    UNION ALL
    SELECT 'usage_review.run' FROM settings WHERE usage_review_run ->> 'account' = @account::text
    UNION ALL
    SELECT 'opinion_runs' FROM settings
    WHERE EXISTS (SELECT 1 FROM jsonb_array_elements(opinion_runs) c WHERE c ->> 'account' = @account::text)
) s;

-- name: AccountNameInHistory :one
-- Whether a record still uses a name. A name that does is not given to another
-- account, or two histories would mix.
SELECT (EXISTS (SELECT 1 FROM runs WHERE runs.account = @name::text)
    OR EXISTS (SELECT 1 FROM sessions WHERE sessions.account = @name::text)
    OR EXISTS (SELECT 1 FROM account_budgets WHERE account_budgets.account = @name::text)
    OR EXISTS (SELECT 1 FROM runner_capacities WHERE runner_capacities.account = @name::text)
    OR EXISTS (SELECT 1 FROM usage_reporters WHERE usage_reporters.account = @name::text))::boolean AS used;

-- The queries of a rename. Runs and sessions keep updated_at: the lists of
-- them are ordered by when something happened.

-- name: RenameRunsAccount :exec
UPDATE runs SET account = @new_name::text WHERE account = @old_name::text;

-- name: RenameSessionsAccount :exec
UPDATE sessions SET account = @new_name::text WHERE account = @old_name::text;

-- name: RenameReportersAccount :exec
UPDATE usage_reporters SET account = @new_name::text, updated_at = now() WHERE account = @old_name::text;

-- name: DeleteLimitPausesOfAccount :exec
-- What is left of a removed account under the new name of another one.
DELETE FROM limit_pauses WHERE account = @name::text;

-- name: RenameLimitPausesAccount :exec
UPDATE limit_pauses SET account = @new_name::text, updated_at = now() WHERE account = @old_name::text;

-- name: RenameBudgetAccount :exec
UPDATE account_budgets SET account = @new_name::text, updated_at = now() WHERE account = @old_name::text;

-- name: RenameCapacitiesAccount :exec
-- The login and the sign-in state stay: the host is the same.
UPDATE runner_capacities SET account = @new_name::text, updated_at = now() WHERE account = @old_name::text;

-- name: RenameSettingsAccount :exec
UPDATE settings
SET default_run = CASE WHEN default_run ->> 'account' = @old_name::text
        THEN jsonb_set(default_run, '{account}', to_jsonb(@new_name::text)) ELSE default_run END,
    opinion_runs = COALESCE((
        SELECT jsonb_agg(CASE WHEN e.choice ->> 'account' = @old_name::text
            THEN jsonb_set(e.choice, '{account}', to_jsonb(@new_name::text)) ELSE e.choice END ORDER BY e.n)
        FROM jsonb_array_elements(opinion_runs) WITH ORDINALITY AS e(choice, n)), opinion_runs),
    usage_review_run = CASE WHEN usage_review_run ->> 'account' = @old_name::text
        THEN jsonb_set(usage_review_run, '{account}', to_jsonb(@new_name::text)) ELSE usage_review_run END,
    updated_at = now()
WHERE default_run ->> 'account' = @old_name::text
    OR usage_review_run ->> 'account' = @old_name::text
    OR EXISTS (SELECT 1 FROM jsonb_array_elements(opinion_runs) c WHERE c ->> 'account' = @old_name::text);

-- name: LockOrchestratorNamingAccount :exec
-- An action of the orchestrator holds its row and then takes the lock of the
-- accounts, which a rename holds. So a rename does not wait for the row.
SELECT singleton FROM orchestrator
WHERE sort_run ->> 'account' = @name::text OR decide_run ->> 'account' = @name::text
FOR UPDATE NOWAIT;

-- name: RenameOrchestratorAccount :exec
UPDATE orchestrator
SET sort_run = CASE WHEN sort_run ->> 'account' = @old_name::text
        THEN jsonb_set(sort_run, '{account}', to_jsonb(@new_name::text)) ELSE sort_run END,
    decide_run = CASE WHEN decide_run ->> 'account' = @old_name::text
        THEN jsonb_set(decide_run, '{account}', to_jsonb(@new_name::text)) ELSE decide_run END,
    updated_at = now()
WHERE sort_run ->> 'account' = @old_name::text OR decide_run ->> 'account' = @old_name::text;

-- name: LockRunningOpinionRounds :exec
-- A report copies the choice of an opinion into its reaction under the lock of
-- the round, so a rename waits for it.
SELECT id FROM opinion_rounds WHERE state = 'running' ORDER BY id FOR UPDATE;

-- name: RenameOpinionJobsAccount :exec
UPDATE opinion_jobs SET choice = jsonb_set(choice, '{account}', to_jsonb(@new_name::text)), updated_at = now()
WHERE choice ->> 'account' = @old_name::text;

-- name: RenameProviderAccount :exec
UPDATE provider_accounts SET name = @new_name::text, updated_at = now() WHERE name = @old_name::text;
