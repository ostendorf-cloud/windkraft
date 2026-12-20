-- SPDX-License-Identifier: Elastic-2.0

-- Who a run belongs to: the runner of its session, and the task it belongs to.
-- name: GetRunOwner :one
SELECT r.id, r.state, r.recording_size, r.cols, r.rows, r.ended_at, r.finished_received_at, s.runner_id, s.task_id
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
-- A run that is still alive keeps its recording, whatever its expiry says.
SELECT rr.run_id, rr.file_name
FROM run_recordings rr
JOIN runs r ON r.id = rr.run_id
WHERE rr.expires_at IS NOT NULL AND rr.expires_at <= @now::timestamptz
  AND r.state NOT IN ('starting', 'running')
ORDER BY rr.expires_at, rr.run_id
LIMIT @page_size::int;

-- name: DeleteRecording :exec
DELETE FROM run_recordings WHERE run_id = @run_id;

-- name: GetRunState :one
SELECT state, recording_size
FROM runs
WHERE id = @id;

-- What keeps a disabled runner connected: runs that live and checks that wait.
-- name: CountLiveWorkOfRunner :one
SELECT (SELECT count(*) FROM runs r JOIN sessions s ON s.id = r.session_id
        WHERE s.runner_id = @runner_id AND r.state IN ('starting', 'running'))
     + (SELECT count(*) FROM checks c WHERE c.runner_id = @runner_id AND c.state = 'pending');

-- name: MarkRunFinishedReceived :exec
UPDATE runs
SET finished_received_at = COALESCE(finished_received_at, @now::timestamptz), updated_at = @now::timestamptz
WHERE id = @id;

-- name: SetRunReadToken :exec
UPDATE runs
SET read_token_hash = @hash, updated_at = now()
WHERE id = @run_id AND state IN ('starting', 'running');

-- The run a read token belongs to, only while the run lives and its runner is
-- enabled and allows read access.
-- name: GetRunByReadToken :one
SELECT r.id, s.runner_id, s.task_id
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN runners n ON n.id = s.runner_id
WHERE r.read_token_hash = @hash
  AND r.state IN ('starting', 'running')
  AND n.enabled AND n.read_access;

-- A run waits for input at start. Only a live run can wait. The screen is
-- overwritten on each call, and waiting_since keeps the time of the first call.
-- name: MarkRunWaiting :one
UPDATE runs
SET waiting_since = COALESCE(waiting_since, @now::timestamptz), waiting_reason = @reason,
    last_screen = @screen, updated_at = @now::timestamptz
WHERE id = @id AND state IN ('starting', 'running')
RETURNING waiting_since;

-- The run works again. The last screen stays.
-- name: MarkRunResumed :exec
UPDATE runs
SET waiting_since = NULL, waiting_reason = NULL, updated_at = @now::timestamptz
WHERE id = @id AND waiting_since IS NOT NULL;

-- Whether a run waits for input now, and where.
-- name: GetRunWaiting :one
SELECT r.waiting_since IS NOT NULL AND r.state IN ('starting', 'running') AS waiting, s.runner_id
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE r.id = @id;
