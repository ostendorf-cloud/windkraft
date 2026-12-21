-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The limits of a task: the estimated cost in millionths of a US dollar at list
-- price, the runs (rounds) and the seconds of run time. The settings hold the
-- default of the instance, the task an optional override. NULL is no limit in
-- the settings and "use the default" at the task.
ALTER TABLE settings
    ADD COLUMN task_limit_cost_micros bigint CHECK (task_limit_cost_micros > 0),
    ADD COLUMN task_limit_runs        integer CHECK (task_limit_runs > 0),
    ADD COLUMN task_limit_run_seconds integer CHECK (task_limit_run_seconds > 0);

ALTER TABLE tasks
    ADD COLUMN limit_cost_micros bigint  CHECK (limit_cost_micros > 0),
    ADD COLUMN limit_runs        integer CHECK (limit_runs > 0),
    ADD COLUMN limit_run_seconds integer CHECK (limit_run_seconds > 0);

ALTER TABLE tasks DROP CONSTRAINT tasks_attention_reason_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_attention_reason_check CHECK (attention_reason IN (
    'run_failed', 'visit_limit', 'step_missing', 'stopped', 'runner_lost', 'check_timeout', 'check_error',
    'agent_blocked', 'limit_reached'));

-- An account may have a daily budget, a monthly budget or both.
ALTER TABLE account_budgets
    ADD COLUMN daily_cost_micros bigint CHECK (daily_cost_micros > 0),
    ALTER COLUMN monthly_cost_micros DROP NOT NULL,
    ADD CONSTRAINT account_budgets_one_budget_check CHECK (monthly_cost_micros IS NOT NULL OR daily_cost_micros IS NOT NULL);

-- +goose Down
DELETE FROM account_budgets WHERE monthly_cost_micros IS NULL;
ALTER TABLE account_budgets
    DROP CONSTRAINT account_budgets_one_budget_check,
    ALTER COLUMN monthly_cost_micros SET NOT NULL,
    DROP COLUMN daily_cost_micros;
UPDATE tasks SET attention_reason = 'stopped' WHERE attention_reason = 'limit_reached';
ALTER TABLE tasks DROP CONSTRAINT tasks_attention_reason_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_attention_reason_check CHECK (attention_reason IN (
    'run_failed', 'visit_limit', 'step_missing', 'stopped', 'runner_lost', 'check_timeout', 'check_error', 'agent_blocked'));
ALTER TABLE tasks DROP COLUMN limit_run_seconds, DROP COLUMN limit_runs, DROP COLUMN limit_cost_micros;
ALTER TABLE settings DROP COLUMN task_limit_run_seconds, DROP COLUMN task_limit_runs, DROP COLUMN task_limit_cost_micros;
