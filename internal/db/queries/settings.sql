-- SPDX-License-Identifier: Elastic-2.0

-- name: GetSettings :one
SELECT singleton, suggestion_project_tool, suggestion_project_prompt, suggestion_project_skill, created_at, updated_at
FROM settings
WHERE singleton;

-- name: UpdateSettings :one
UPDATE settings
SET suggestion_project_tool = @tool, suggestion_project_prompt = @prompt,
    suggestion_project_skill = @skill, updated_at = now()
WHERE singleton
RETURNING singleton, suggestion_project_tool, suggestion_project_prompt, suggestion_project_skill, created_at, updated_at;
