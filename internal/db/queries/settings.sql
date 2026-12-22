-- SPDX-License-Identifier: Elastic-2.0

-- name: GetSettings :one
SELECT singleton, scheduler_paused, suggestion_project_tool, suggestion_project_prompt, suggestion_project_skill, created_at, updated_at, task_limit_cost_micros, task_limit_runs, task_limit_run_seconds, independent_family, skills_repository_url, skills_ref, default_run, initiative_turns, initiative_run
FROM settings
WHERE singleton;

-- name: GetSettingsForShare :one
SELECT singleton, scheduler_paused, suggestion_project_tool, suggestion_project_prompt, suggestion_project_skill, created_at, updated_at, task_limit_cost_micros, task_limit_runs, task_limit_run_seconds, independent_family, skills_repository_url, skills_ref, default_run, initiative_turns, initiative_run
FROM settings
WHERE singleton
FOR SHARE;

-- name: UpdateSettings :one
UPDATE settings
SET suggestion_project_tool = @tool, suggestion_project_prompt = @prompt,
    suggestion_project_skill = @skill, task_limit_cost_micros = @limit_cost_micros,
    task_limit_runs = @limit_runs, task_limit_run_seconds = @limit_run_seconds,
    independent_family = @independent_family, skills_repository_url = @skills_repository_url,
    skills_ref = @skills_ref,
    default_run = sqlc.narg('default_run'), initiative_run = sqlc.narg('initiative_run'),
    initiative_turns = COALESCE(sqlc.narg('initiative_turns')::boolean, initiative_turns),
    updated_at = now()
WHERE singleton
RETURNING singleton, scheduler_paused, suggestion_project_tool, suggestion_project_prompt, suggestion_project_skill, created_at, updated_at, task_limit_cost_micros, task_limit_runs, task_limit_run_seconds, independent_family, skills_repository_url, skills_ref, default_run, initiative_turns, initiative_run;
