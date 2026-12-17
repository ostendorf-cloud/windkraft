-- SPDX-License-Identifier: Elastic-2.0

-- Who a run belongs to: the runner of its session, and the task it belongs to.
-- name: GetRunOwner :one
SELECT r.id, r.state, r.recording_size, r.cols, r.rows, r.ended_at, s.runner_id, s.task_id
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE r.id = @id;

-- name: GetCheckOwner :one
SELECT id, runner_id, task_id
FROM checks
WHERE id = @id;

-- The size only grows: a late update of another connection never shrinks it.
-- name: UpdateRunRecordingSize :exec
UPDATE runs
SET recording_size = @size, updated_at = @now::timestamptz
WHERE id = @id AND recording_size < @size;

-- name: UpsertRecording :exec
INSERT INTO run_recordings (run_id, file_name, size_bytes, expires_at, created_at, updated_at)
VALUES (@run_id, @file_name, @size_bytes, @expires_at, @now::timestamptz, @now::timestamptz)
ON CONFLICT (run_id) DO UPDATE
SET size_bytes = GREATEST(run_recordings.size_bytes, EXCLUDED.size_bytes),
    expires_at = EXCLUDED.expires_at, updated_at = EXCLUDED.updated_at;

-- name: GetRecording :one
SELECT id, run_id, file_name, size_bytes, expires_at
FROM run_recordings
WHERE run_id = @run_id;

-- name: ListExpiredRecordings :many
SELECT run_id, file_name
FROM run_recordings
WHERE expires_at IS NOT NULL AND expires_at <= @now::timestamptz
ORDER BY expires_at, run_id
LIMIT @page_size::int;

-- name: DeleteRecording :exec
DELETE FROM run_recordings WHERE run_id = @run_id;

-- name: GetRunState :one
SELECT state, recording_size
FROM runs
WHERE id = @id;
