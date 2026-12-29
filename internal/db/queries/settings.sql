-- SPDX-License-Identifier: Elastic-2.0

-- name: GetSettings :one
SELECT singleton, scheduler_paused, suggestion_project_tool, suggestion_project_prompt, suggestion_project_skill, created_at, updated_at, task_limit_cost_micros, task_limit_runs, task_limit_run_seconds, independent_family, default_run, initiative_turns, initiative_run, opinion_runs, usage_review_since, usage_review_run, decisions_project_id, command_output_chars, run_warning_tokens, run_stop_tokens, task_limit_tokens
FROM settings
WHERE singleton;

-- name: GetSettingsForShare :one
SELECT singleton, scheduler_paused, suggestion_project_tool, suggestion_project_prompt, suggestion_project_skill, created_at, updated_at, task_limit_cost_micros, task_limit_runs, task_limit_run_seconds, independent_family, default_run, initiative_turns, initiative_run, opinion_runs, usage_review_since, usage_review_run, decisions_project_id, command_output_chars, run_warning_tokens, run_stop_tokens, task_limit_tokens
FROM settings
WHERE singleton
FOR SHARE;

-- name: UpdateSettings :one
UPDATE settings
SET suggestion_project_tool = @tool, suggestion_project_prompt = @prompt,
    suggestion_project_skill = @skill, task_limit_cost_micros = @limit_cost_micros,
    command_output_chars = @command_output_chars, run_warning_tokens = @run_warning_tokens, run_stop_tokens = @run_stop_tokens, task_limit_tokens = @task_limit_tokens,
    task_limit_runs = @limit_runs, task_limit_run_seconds = @limit_run_seconds,
    independent_family = @independent_family,
    default_run = sqlc.narg('default_run'),
    opinion_runs = @opinion_runs,
    decisions_project_id = sqlc.narg('decisions_project_id'),
    updated_at = now()
WHERE singleton
RETURNING singleton, scheduler_paused, suggestion_project_tool, suggestion_project_prompt, suggestion_project_skill, created_at, updated_at, task_limit_cost_micros, task_limit_runs, task_limit_run_seconds, independent_family, default_run, initiative_turns, initiative_run, opinion_runs, usage_review_since, usage_review_run, decisions_project_id, command_output_chars, run_warning_tokens, run_stop_tokens, task_limit_tokens;
