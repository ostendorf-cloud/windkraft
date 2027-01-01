-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertNotification :one
INSERT INTO notifications (kind, reason, task_id, project_id, task_number, title, created_at, audience, secret, level, orchestrator, held_until)
VALUES (@kind, sqlc.narg('reason'), sqlc.narg('task_id'), sqlc.narg('project_id'), sqlc.narg('task_number'), @title, @created_at, @audience, sqlc.narg('secret'), sqlc.narg('level'), sqlc.narg('orchestrator'), sqlc.narg('held_until'))
RETURNING id;

-- A message about a runner. Its title is the name of the runner. A runner that
-- is not ready has the cause as its reason, one that is not connected the time
-- since when.
-- name: InsertRunnerNotification :exec
INSERT INTO notifications (kind, reason, runner_id, title, created_at, audience, since)
VALUES (@kind, sqlc.narg('cause'), @runner_id::uuid, @title, @created_at, @audience, sqlc.narg('since'));

-- name: LockUnexpandedNotifications :many
-- The rows stay locked until the transaction ends, so two servers do not
-- expand the same notification. A held one waits.
SELECT id FROM notifications
WHERE expanded_at IS NULL AND (held_until IS NULL OR held_until <= sqlc.arg(at)::timestamptz)
ORDER BY created_at
LIMIT @max_rows
FOR UPDATE SKIP LOCKED;

-- What waited for the round of a task goes out with the next pass.
-- name: ReleaseHeldNotifications :exec
UPDATE notifications SET held_until = sqlc.arg(at)::timestamptz, updated_at = now()
WHERE task_id = sqlc.arg(task_id)::uuid AND expanded_at IS NULL AND held_until > sqlc.arg(at)::timestamptz;

-- Until when a message about the task still waits.
-- name: GetHeldUntil :one
SELECT held_until FROM notifications
WHERE task_id = sqlc.arg(task_id)::uuid AND expanded_at IS NULL AND held_until > sqlc.arg(at)::timestamptz
ORDER BY held_until DESC LIMIT 1;

-- The held notifications of a task are never sent: they count as expanded and
-- get no delivery. A released one keeps held_until, so this also drops it. A
-- dropped urgent one takes no place of the urgent ones of the day.
-- name: DropHeldNotifications :exec
UPDATE notifications SET expanded_at = sqlc.arg(at)::timestamptz, updated_at = now(),
    level = CASE WHEN level = 'urgent' THEN 'important' ELSE level END
WHERE task_id = sqlc.arg(task_id)::uuid AND expanded_at IS NULL AND held_until IS NOT NULL;

-- Serializes the expansion of urgent notifications, so that two servers
-- together keep the daily limit.
-- name: LockUrgentLimit :exec
SELECT pg_advisory_xact_lock(hashtext('notification_urgent'));

-- name: CountUrgent :one
SELECT count(*) FROM notifications WHERE level = 'urgent' AND expanded_at > sqlc.arg(since)::timestamptz;

-- The urgent notifications that went out in the window or still will. The
-- check of a level the orchestrator sets counts them.
-- name: CountUrgentPromised :one
SELECT count(*) FROM notifications
WHERE level = 'urgent' AND (expanded_at IS NULL OR expanded_at > sqlc.arg(since)::timestamptz);

-- Whether the task has a caught secret that nobody closed.
-- name: TaskHasCaughtSecret :one
SELECT EXISTS (
    SELECT 1 FROM caught_secrets WHERE task_id = @task_id::uuid AND closed_at IS NULL
);

-- A push of an urgent item that is released already is tried again without
-- another look. It stops when the level of the item changes. The push of a
-- caught secret and the webhook stay.
-- name: SkipUrgentPushes :exec
UPDATE notification_deliveries d
SET status = 'skipped', updated_at = now()
FROM notifications n
WHERE n.id = d.notification_id AND n.task_id = @task_id::uuid
  AND n.level = 'urgent' AND n.reason IN ('human_step', 'needs_attention')
  AND d.channel <> 'webhook' AND d.status = 'pending' AND d.released_at IS NOT NULL;

-- The urgent notifications of the batch beyond the oldest @keep become important.
-- name: DemoteUrgent :exec
UPDATE notifications SET level = 'important', updated_at = now()
WHERE id IN (
    SELECT u.id FROM notifications u
    WHERE u.id = ANY(@ids::uuid[]) AND u.level = 'urgent'
    ORDER BY u.created_at, u.id
    OFFSET sqlc.arg(keep)::int
);

-- name: HasUrgent :one
SELECT EXISTS (SELECT 1 FROM notifications WHERE id = ANY(@ids::uuid[]) AND level = 'urgent');

-- A normal item is not pushed. An urgent one is released at once, every other
-- one waits for ReleaseDeliveries, an important one not before 2 minutes passed.
-- name: ExpandPushDeliveries :exec
INSERT INTO notification_deliveries (notification_id, user_id, channel, push_subscription_id, next_attempt_at, released_at, created_at)
SELECT n.id, s.user_id, 'push', s.id,
       CASE WHEN n.level = 'important' THEN n.created_at + interval '2 minutes' ELSE sqlc.arg(at)::timestamptz END,
       CASE WHEN n.level = 'urgent' THEN sqlc.arg(at)::timestamptz END,
       sqlc.arg(at)::timestamptz
FROM notifications n
CROSS JOIN push_subscriptions s
JOIN users u ON u.id = s.user_id
WHERE n.id = ANY(@ids::uuid[])
  AND (n.kind = 'done' OR n.audience = 'person' OR u.notify_orchestrator)
  AND n.level IS DISTINCT FROM 'normal'
  -- An urgent item whose level changed before it was expanded is not pushed.
  AND NOT (n.level = 'urgent' AND n.reason IN ('human_step', 'needs_attention') AND EXISTS (
      SELECT 1 FROM notifications newer
      WHERE newer.task_id = n.task_id AND newer.reason IN ('human_step', 'needs_attention')
        AND (newer.created_at, newer.id) > (n.created_at, n.id)
  ))
ON CONFLICT DO NOTHING;

-- name: ExpandWebhookDeliveries :exec
INSERT INTO notification_deliveries (notification_id, user_id, channel, next_attempt_at, released_at, created_at)
SELECT n.id, w.user_id, 'webhook', sqlc.arg(at)::timestamptz, sqlc.arg(at)::timestamptz, sqlc.arg(at)::timestamptz
FROM notifications n
CROSS JOIN user_webhooks w
JOIN users u ON u.id = w.user_id
WHERE n.id = ANY(@ids::uuid[]) AND w.enabled
  -- The webhook of a user carries tasks only.
  AND n.kind NOT IN ('runner_not_ready', 'runner_disconnected', 'usage_review', 'rental')
  AND (n.kind = 'done' OR n.audience = 'person' OR u.notify_orchestrator)
-- One batch can hold several notifications for one user. Their deliveries get
-- their write_order in this order.
ORDER BY n.created_at, n.id
ON CONFLICT DO NOTHING;

-- name: MarkNotificationsExpanded :exec
UPDATE notifications SET expanded_at = @at, updated_at = now() WHERE id = ANY(@ids::uuid[]);

-- The users with a delivery that waits for its turn and is due.
-- name: ListUsersToRelease :many
SELECT DISTINCT d.user_id FROM notification_deliveries d
JOIN notifications n ON n.id = d.notification_id
JOIN users u ON u.id = d.user_id
WHERE d.status = 'pending' AND d.released_at IS NULL AND d.channel <> 'webhook' AND d.next_attempt_at <= sqlc.arg(at)
  AND (n.kind = 'done' OR n.audience = 'person' OR u.notify_orchestrator);

-- The row stays locked until the transaction ends, so two servers do not
-- release the deliveries of one user at the same time.
-- name: LockUserToRelease :one
SELECT quiet_from, quiet_to, quiet_time_zone, away_until FROM users WHERE id = @id FOR NO KEY UPDATE SKIP LOCKED;

-- A push that nobody needs any more: its subscription is gone, or its item does
-- not wait for a person any more, or a newer notification stands for it.
-- name: SkipDeliveries :exec
UPDATE notification_deliveries d
SET status = 'skipped', updated_at = now()
FROM notifications n
WHERE n.id = d.notification_id AND d.user_id = @user_id
  AND d.status = 'pending' AND d.released_at IS NULL AND d.channel <> 'webhook' AND d.next_attempt_at <= sqlc.arg(at)
  AND (
    (d.channel = 'push' AND d.push_subscription_id IS NULL)
    OR (n.reason IN ('human_step', 'needs_attention') AND (
      NOT EXISTS (
        SELECT 1 FROM tasks t
        WHERE t.id = n.task_id
          AND (t.state = 'needs_attention' OR (t.state = 'active' AND t.step_status = 'waiting_for_person'))
      )
      OR EXISTS (
        SELECT 1 FROM notifications newer
        WHERE newer.task_id = n.task_id AND newer.reason IN ('human_step', 'needs_attention')
          AND (newer.created_at, newer.id) > (n.created_at, n.id)
      )
    ))
    -- Nothing is left to decide: no proposal is open for the task, or, without
    -- a task, none that is about no task.
    OR (n.reason = 'proposal' AND NOT EXISTS (
      SELECT 1 FROM orchestrator_log l WHERE l.state = 'proposed' AND l.task_id IS NOT DISTINCT FROM n.task_id
    ))
  );

-- When a push of this user that was not urgent was last released.
-- name: ReleasedSince :one
SELECT EXISTS (
    SELECT 1 FROM notification_deliveries d
    JOIN notifications n ON n.id = d.notification_id
    WHERE d.user_id = @user_id AND d.channel <> 'webhook' AND d.released_at > sqlc.arg(since)::timestamptz
      AND n.level IS DISTINCT FROM 'urgent'
);

-- Releases what is due for one user: one delivery per destination leads, and
-- the others are merged into it. The leader needs a person when one does, then
-- it is the newest. A caught secret and a silent orchestrator always go out on
-- their own.
-- name: ReleaseDeliveries :exec
WITH due AS (
    SELECT d.id, d.channel, d.push_subscription_id, n.audience, n.created_at,
           COALESCE(n.reason IN ('secret_caught', 'orchestrator_not_reacting'), false) AS alone
    FROM notification_deliveries d
    JOIN notifications n ON n.id = d.notification_id
    JOIN users u ON u.id = d.user_id
    WHERE d.user_id = @user_id AND d.status = 'pending' AND d.released_at IS NULL AND d.channel <> 'webhook'
      AND d.next_attempt_at <= sqlc.arg(at)::timestamptz
      AND (n.kind = 'done' OR n.audience = 'person' OR u.notify_orchestrator)
    FOR UPDATE OF d
), ranked AS (
    SELECT id, alone, first_value(id) OVER (
        PARTITION BY channel, push_subscription_id, alone
        ORDER BY (audience = 'person') DESC, created_at DESC, id DESC
    ) AS leader
    FROM due
)
UPDATE notification_deliveries d
SET released_at = CASE WHEN r.alone OR r.id = r.leader THEN sqlc.arg(at)::timestamptz END,
    status = CASE WHEN r.alone OR r.id = r.leader THEN 'pending' ELSE 'merged' END,
    merged_into = CASE WHEN r.alone OR r.id = r.leader THEN NULL ELSE r.leader END,
    updated_at = now()
FROM ranked r
WHERE d.id = r.id;

-- name: ClaimDeliveries :many
-- The claim is a lease: the delivery is due again after two minutes, so a
-- server that dies in the middle of a send loses nothing.
WITH due AS (
    SELECT d.id FROM notification_deliveries d
    JOIN notifications n ON n.id = d.notification_id
    JOIN users u ON u.id = d.user_id
    WHERE d.status = 'pending' AND d.released_at IS NOT NULL AND d.next_attempt_at <= sqlc.arg(claimed_at)
      AND (n.kind = 'done' OR n.audience = 'person' OR u.notify_orchestrator)
    ORDER BY d.next_attempt_at
    LIMIT @max_rows
    FOR UPDATE OF d SKIP LOCKED
), claimed AS (
    UPDATE notification_deliveries d
    SET attempts = d.attempts + 1, next_attempt_at = sqlc.arg(claimed_at)::timestamptz + interval '2 minutes', last_attempt_at = sqlc.arg(claimed_at), updated_at = now()
    FROM due
    WHERE d.id = due.id
    RETURNING d.id, d.notification_id, d.user_id, d.channel, d.push_subscription_id, d.attempts
)
SELECT c.id, c.notification_id, c.user_id, c.channel, c.push_subscription_id, c.attempts,
       n.kind, n.reason, n.task_id, n.project_id, n.task_number, n.runner_id, n.title, n.secret, n.orchestrator, n.created_at AS occurred_at, n.since,
       n.level, (SELECT count(*) FROM notification_deliveries m WHERE m.merged_into = c.id AND m.status = 'merged') AS merged
FROM claimed c
JOIN notifications n ON n.id = c.notification_id
ORDER BY c.id;

-- name: MarkDelivered :exec
UPDATE notification_deliveries
SET status = 'delivered', delivered_at = @at, last_error = NULL, updated_at = now()
WHERE id = @id;

-- name: MarkRetry :exec
UPDATE notification_deliveries
SET next_attempt_at = @next_attempt_at, last_error = @last_error, updated_at = now()
WHERE id = @id;

-- A push that is not urgent waits for its turn again, and what was merged into
-- it with it: the next release checks what is still open.
-- name: MarkRetryUnreleased :exec
WITH leader AS (
    UPDATE notification_deliveries
    SET released_at = NULL, next_attempt_at = @next_attempt_at, last_error = @last_error, updated_at = now()
    WHERE notification_deliveries.id = @id
    RETURNING notification_deliveries.id, notification_deliveries.attempts, notification_deliveries.next_attempt_at
)
UPDATE notification_deliveries d
SET status = 'pending', merged_into = NULL, next_attempt_at = leader.next_attempt_at, attempts = leader.attempts, updated_at = now()
FROM leader
WHERE d.merged_into = leader.id AND d.status = 'merged';

-- name: MarkFailed :exec
UPDATE notification_deliveries
SET status = 'failed', last_error = @last_error, updated_at = now()
WHERE id = @id;

-- name: DeleteOldNotifications :execrows
DELETE FROM notifications WHERE created_at < @before;

-- name: GetNotificationPreferences :one
SELECT notify_orchestrator, quiet_from, quiet_to, quiet_time_zone, away_until FROM users WHERE id = @id;

-- name: SetNotificationPreferences :exec
UPDATE users
SET notify_orchestrator = @notify_orchestrator, quiet_from = sqlc.narg('quiet_from'), quiet_to = sqlc.narg('quiet_to'),
    quiet_time_zone = sqlc.narg('quiet_time_zone'), away_until = sqlc.narg('away_until'), updated_at = now()
WHERE id = @id;

-- name: GetUserWebhook :one
SELECT user_id, url, secret, enabled, created_at, updated_at FROM user_webhooks WHERE user_id = @user_id;

-- name: InsertUserWebhook :execrows
INSERT INTO user_webhooks (user_id, url, secret, enabled)
VALUES (@user_id, @url, @secret, @enabled)
ON CONFLICT (user_id) DO NOTHING;

-- name: UpdateUserWebhook :execrows
UPDATE user_webhooks SET url = @url, enabled = @enabled, updated_at = now() WHERE user_id = @user_id;

-- name: RotateUserWebhookSecret :execrows
UPDATE user_webhooks SET secret = @secret, updated_at = now() WHERE user_id = @user_id;

-- name: DeleteUserWebhook :execrows
DELETE FROM user_webhooks WHERE user_id = @user_id;

-- name: LatestWebhookDelivery :one
SELECT status, COALESCE(delivered_at, last_attempt_at, created_at)::timestamptz AS at, last_error
FROM notification_deliveries
WHERE user_id = @user_id AND channel = 'webhook'
-- Deliveries from before the upgrade all have 0, so their times decide between
-- them.
ORDER BY write_order DESC, created_at DESC, id DESC
LIMIT 1;
