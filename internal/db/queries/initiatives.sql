-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertInitiative :one
INSERT INTO initiatives (title, idea, state, created_by_user_id)
VALUES (@title, @idea, 'asking', @created_by_user_id)
RETURNING id, number, title, idea, state, current_version, approved_version, approved_sha256, approved_by_user_id,
          approved_at, created_by_user_id, state_changed_at, created_at, updated_at, working_state;

-- name: GetInitiative :one
SELECT id, number, title, idea, state, current_version, approved_version, approved_sha256, approved_by_user_id,
       approved_at, created_by_user_id, state_changed_at, created_at, updated_at, working_state
FROM initiatives
WHERE id = @id;

-- name: GetInitiativeForUpdate :one
SELECT id, number, title, idea, state, current_version, approved_version, approved_sha256, approved_by_user_id,
       approved_at, created_by_user_id, state_changed_at, created_at, updated_at, working_state
FROM initiatives
WHERE id = @id
FOR UPDATE;

-- name: ListInitiatives :many
SELECT id, number, title, idea, state, current_version, approved_version, approved_sha256, approved_by_user_id,
       approved_at, created_by_user_id, state_changed_at, created_at, updated_at, working_state
FROM initiatives
WHERE (cardinality(@states::text[]) = 0 OR state = ANY(@states::text[]))
  AND (NOT @has_cursor::boolean OR id < @after_id::uuid)
ORDER BY id DESC
LIMIT @page_size::int;

-- name: UpdateInitiativeState :exec
UPDATE initiatives
SET state = @state, state_changed_at = CASE WHEN state = @state THEN state_changed_at ELSE now() END, updated_at = now()
WHERE id = @id;

-- name: SetInitiativeVersion :exec
UPDATE initiatives
SET current_version = @current_version, updated_at = now()
WHERE id = @id;

-- name: SetInitiativeApproval :exec
UPDATE initiatives
SET approved_version = @approved_version, approved_sha256 = @approved_sha256,
    approved_by_user_id = @approved_by_user_id, approved_at = now(), updated_at = now()
WHERE id = @id;

-- name: InsertInitiativeVersion :one
INSERT INTO initiative_versions (initiative_id, version, concept, acceptance_criteria, out_of_scope, cost_text,
                                 cost_max_micros, sha256, created_by_user_id)
VALUES (@initiative_id, @version, @concept, @acceptance_criteria, @out_of_scope, @cost_text,
        @cost_max_micros, @sha256, @created_by_user_id)
RETURNING id, initiative_id, version, concept, acceptance_criteria, out_of_scope, cost_text, cost_max_micros,
          sha256, created_by_user_id, created_at, updated_at;

-- name: InsertInitiativeVersionProjects :exec
INSERT INTO initiative_version_projects (version_id, project_id)
SELECT @version_id::uuid, unnest(@project_ids::uuid[]);

-- name: CountExistingProjects :one
SELECT count(*) FROM projects WHERE id = ANY(@ids::uuid[]);

-- name: GetLatestInitiativeVersion :one
SELECT id, initiative_id, version, concept, acceptance_criteria, out_of_scope, cost_text, cost_max_micros,
       sha256, created_by_user_id, created_at, updated_at
FROM initiative_versions
WHERE initiative_id = @initiative_id
ORDER BY version DESC
LIMIT 1;

-- name: ListInitiativeVersionProjects :many
SELECT version_id, project_id
FROM initiative_version_projects
WHERE version_id = ANY(@version_ids::uuid[])
ORDER BY project_id;

-- name: InsertInitiativeRound :one
INSERT INTO initiative_rounds (initiative_id, number, version_id)
VALUES (@initiative_id, @number, sqlc.narg('version_id'))
RETURNING id;

-- name: ListInitiativeRounds :many
SELECT r.id, r.number, r.version_id, v.version AS concept_version, r.change_request, r.decide_all_open,
       r.answered_at, r.answered_by_user_id, r.created_at
FROM initiative_rounds r
LEFT JOIN initiative_versions v ON v.id = r.version_id
WHERE r.initiative_id = @initiative_id
ORDER BY r.number;

-- name: GetLastInitiativeRound :one
SELECT r.id, r.number, r.version_id, v.version AS concept_version, r.change_request, r.decide_all_open,
       r.answered_at, r.answered_by_user_id, r.created_at
FROM initiative_rounds r
LEFT JOIN initiative_versions v ON v.id = r.version_id
WHERE r.initiative_id = @initiative_id
ORDER BY r.number DESC
LIMIT 1;

-- name: InsertInitiativeQuestions :exec
INSERT INTO initiative_questions (round_id, question_id, position, title, body, recommended, kind, options, recommended_options)
SELECT @round_id::uuid, t.question_id, t.position, t.title, t.body, NULLIF(t.recommended, ''), t.kind, t.options,
       ARRAY(SELECT jsonb_array_elements_text(t.recommended_options))
FROM (
    SELECT unnest(@question_ids::text[]) AS question_id, unnest(@positions::int[]) AS position,
           unnest(@titles::text[]) AS title, unnest(@bodies::text[]) AS body,
           unnest(@recommended::text[]) AS recommended, unnest(@kinds::text[]) AS kind,
           unnest(@options::jsonb[]) AS options, unnest(@recommended_options::jsonb[]) AS recommended_options
) AS t;

-- name: ListInitiativeQuestions :many
SELECT q.round_id, q.question_id, q.title, q.body, q.recommended, q.kind, q.options, q.recommended_options,
       q.answer, q.selected, q.decide_yourself
FROM initiative_questions q
JOIN initiative_rounds r ON r.id = q.round_id
WHERE r.initiative_id = @initiative_id
ORDER BY r.number, q.position;

-- name: ListQuestionsOfInitiativeRound :many
SELECT question_id, kind, options
FROM initiative_questions
WHERE round_id = @round_id
ORDER BY position;

-- name: AnswerInitiativeQuestions :exec
UPDATE initiative_questions q
SET answer = NULLIF(t.answer, ''), selected = ARRAY(SELECT jsonb_array_elements_text(t.selected)),
    decide_yourself = t.decide_yourself, updated_at = now()
FROM (
    SELECT unnest(@question_ids::text[]) AS question_id, unnest(@answers::text[]) AS answer,
           unnest(@selected::jsonb[]) AS selected, unnest(@decide_yourself::boolean[]) AS decide_yourself
) AS t
WHERE q.round_id = @round_id AND q.question_id = t.question_id;

-- name: AnswerInitiativeRound :exec
UPDATE initiative_rounds
SET decide_all_open = @decide_all_open, answered_at = clock_timestamp(), answered_by_user_id = @answered_by_user_id, input_order = nextval('write_order'), updated_at = clock_timestamp()
WHERE id = @id;

-- name: SetInitiativeChangeRequest :exec
UPDATE initiative_rounds
SET change_request = @change_request, change_requested_at = clock_timestamp(), input_order = nextval('write_order'), updated_at = clock_timestamp()
WHERE id = @id;

-- name: SetInitiativeWorkingState :exec
UPDATE initiatives
SET working_state = @working_state, updated_at = now()
WHERE id = @id;
