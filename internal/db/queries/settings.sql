-- SPDX-License-Identifier: Elastic-2.0

-- name: GetSettings :one
SELECT singleton, scheduler_paused, suggestion_project_tool, suggestion_project_prompt, suggestion_project_skill, created_at, updated_at, task_limit_cost_micros, task_limit_runs, task_limit_run_seconds, independent_family, skills_repository_url, skills_ref, initiative_agent_profile
FROM settings
WHERE singleton;

-- name: GetSettingsForShare :one
SELECT singleton, scheduler_paused, suggestion_project_tool, suggestion_project_prompt, suggestion_project_skill, created_at, updated_at, task_limit_cost_micros, task_limit_runs, task_limit_run_seconds, independent_family, skills_repository_url, skills_ref, initiative_agent_profile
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
    initiative_agent_profile = CASE WHEN @set_initiative_profile::boolean THEN sqlc.narg('initiative_agent_profile') ELSE initiative_agent_profile END,
    updated_at = now()
WHERE singleton
RETURNING singleton, scheduler_paused, suggestion_project_tool, suggestion_project_prompt, suggestion_project_skill, created_at, updated_at, task_limit_cost_micros, task_limit_runs, task_limit_run_seconds, independent_family, skills_repository_url, skills_ref, initiative_agent_profile;
