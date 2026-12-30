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

-- A waiting check of this runner. Another runner and a finished check change
-- nothing. The waited time never shrinks. changed tells that the time it waits
-- until is new.
-- name: SetCheckLimit :one
UPDATE checks c
SET limited_until = @until::timestamptz, limit_waited_seconds = GREATEST(c.limit_waited_seconds, @waited_seconds::int), updated_at = now()
FROM (SELECT o.id, o.limited_until FROM checks o WHERE o.id = @id FOR UPDATE) old
WHERE c.id = old.id AND c.runner_id = @runner_id AND c.state = 'pending'
RETURNING c.task_id, (old.limited_until IS DISTINCT FROM c.limited_until)::boolean AS changed;

-- The checks of the runner that wait no longer: all pending ones but keep.
-- name: ClearCheckLimits :many
UPDATE checks
SET limited_until = NULL, updated_at = now()
WHERE runner_id = @runner_id AND state = 'pending' AND limited_until IS NOT NULL AND NOT (id = ANY(@keep::uuid[]))
RETURNING task_id;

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

-- The work a runner has left: runs that live and checks it got and has not
-- answered. A check that was not sent starts only once the runner takes work.
-- name: CountLiveWorkByRunner :many
SELECT n.id,
       (SELECT count(*) FROM runs r JOIN sessions s ON s.id = r.session_id
        WHERE s.runner_id = n.id AND r.state IN ('starting', 'running')) AS live_runs,
       (SELECT count(*) FROM checks c
        WHERE c.runner_id = n.id AND c.state = 'pending' AND c.sent_at IS NOT NULL) AS live_checks
FROM runners n
WHERE n.id = ANY(@runner_ids::uuid[]);

-- name: MarkRunFinishedReceived :exec
UPDATE runs
SET finished_received_at = COALESCE(finished_received_at, @now::timestamptz), updated_at = @now::timestamptz
WHERE id = @id;

-- name: SetRunReadToken :exec
UPDATE runs
SET read_token_hash = @hash, updated_at = now()
WHERE id = @run_id AND state IN ('starting', 'running');

-- The run a read token belongs to, only while the run lives and its runner
-- allows read access. A paused runner finishes its runs, so their tokens go on.
-- name: GetRunByReadToken :one
SELECT r.id, s.runner_id, s.task_id, s.orchestrator_turn_id
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN runners n ON n.id = s.runner_id
WHERE r.read_token_hash = @hash
  AND r.state IN ('starting', 'running')
  AND n.read_access;

-- name: RecordTokenWarning :one
UPDATE runs r SET warning_tokens_used = @used::bigint
FROM sessions s JOIN tasks t ON s.task_id=t.id
WHERE r.session_id=s.id AND r.id = @run_id AND t.current_run_id=r.id
AND t.lease = @lease AND s.runner_id = @runner_id AND s.agent_type='claude'
AND r.ended_at IS NULL AND r.warning_tokens_used IS NULL
AND r.run_warning_tokens > 0 AND @used >= r.run_warning_tokens
RETURNING t.id;

-- name: RecordTokenStop :exec
UPDATE runs SET stopped_by_token_limit=true WHERE id = @id;

-- name: RecordUsageEnabled :exec
UPDATE runs r SET usage_enabled = @enabled::boolean
FROM sessions s JOIN tasks t ON s.task_id=t.id
WHERE r.session_id=s.id AND r.id = @run_id AND t.current_run_id=r.id
AND t.lease = @lease AND s.runner_id = @runner_id
AND r.ended_at IS NULL AND r.usage_enabled IS NULL;
