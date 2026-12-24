-- SPDX-License-Identifier: Elastic-2.0

-- The files of the conversation. Only the two download queries read content.

-- name: InsertOrchestratorFile :one
INSERT INTO orchestrator_files (user_id, name, media_type, size, content)
VALUES (@user_id, @name, @media_type, @size, @content)
RETURNING id, created_at;

-- name: ListFilesOfMessages :many
-- A message holds at most 5 files, so a page of messages bounds the list.
SELECT id, message_id, name, media_type, size, removed_at, removed_reason, created_at
FROM orchestrator_files
WHERE message_id = ANY(@message_ids::uuid[])
ORDER BY message_id, position;

-- name: AttachOrchestratorFiles :execrows
-- Gives a message the files its writer uploaded, in the order of ids. One that
-- belongs to a message, lost its content or is of another person is left out.
UPDATE orchestrator_files
SET message_id = @message_id, position = array_position(@ids::uuid[], id), updated_at = now()
WHERE id = ANY(@ids::uuid[]) AND user_id = @user_id AND message_id IS NULL AND content IS NOT NULL;

-- name: GetOrchestratorFileContent :one
SELECT name, content
FROM orchestrator_files
WHERE id = @id AND message_id IS NOT NULL AND content IS NOT NULL;

-- name: GetRunnerFileContent :one
-- The file of a message that the turn of a live run of this runner took.
SELECT f.content
FROM orchestrator_files f
WHERE f.id = @id AND f.content IS NOT NULL AND EXISTS (
    SELECT 1
    FROM orchestrator_turns t
    JOIN runs r ON r.id = t.run_id
    JOIN sessions s ON s.id = r.session_id
    JOIN runners n ON n.id = s.runner_id
    JOIN orchestrator_events e ON e.turn_id = t.id AND e.state = 'taken'
    WHERE r.id = @run_id AND r.state IN ('starting', 'running')
      AND s.runner_id = @runner_id AND n.enabled AND e.message_id = f.message_id
);

-- name: DeleteUnsentOrchestratorFile :execrows
DELETE FROM orchestrator_files WHERE id = @id AND message_id IS NULL;

-- name: RemoveOrchestratorFile :one
-- Removes the content of a sent file. The message keeps name, size and reason.
UPDATE orchestrator_files
SET content = NULL, removed_at = @removed_at, removed_reason = 'deleted', updated_at = now()
WHERE id = @id AND message_id IS NOT NULL AND content IS NOT NULL
RETURNING message_id;

-- name: ExpireOrchestratorFiles :execrows
UPDATE orchestrator_files
SET content = NULL, removed_at = @removed_at, removed_reason = 'expired', updated_at = now()
WHERE content IS NOT NULL AND message_id IS NOT NULL AND created_at < @uploaded_before;

-- name: DeleteUnsentOrchestratorFiles :execrows
DELETE FROM orchestrator_files WHERE message_id IS NULL AND created_at < @uploaded_before;
