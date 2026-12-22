-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertNotification :one
INSERT INTO notifications (kind, reason, task_id, project_id, task_number, title, created_at, audience, secret)
VALUES (@kind, sqlc.narg('reason'), sqlc.narg('task_id'), sqlc.narg('project_id'), sqlc.narg('task_number'), @title, @created_at, @audience, sqlc.narg('secret'))
RETURNING id;

-- A message about a runner, for operators. Its title is the name of the runner
-- and its reason the cause.
-- name: InsertRunnerNotification :exec
INSERT INTO notifications (kind, reason, runner_id, title, created_at, audience)
VALUES ('runner_not_ready', @cause::text, @runner_id::uuid, @title, @created_at, 'operator');

-- name: GetNotifyOperator :one
SELECT notify_operator FROM users WHERE id = @id;

-- name: SetNotifyOperator :exec
UPDATE users SET notify_operator = @notify_operator WHERE id = @id;

-- name: LockUnexpandedNotifications :many
-- The rows stay locked until the transaction ends, so two servers do not
-- expand the same notification.
SELECT id FROM notifications
WHERE expanded_at IS NULL
ORDER BY created_at
LIMIT @max_rows
FOR UPDATE SKIP LOCKED;

-- name: ExpandPushDeliveries :exec
INSERT INTO notification_deliveries (notification_id, user_id, channel, push_subscription_id, next_attempt_at, created_at)
SELECT n.id, s.user_id, 'push', s.id, @at, @at
FROM notifications n
CROSS JOIN push_subscriptions s
JOIN users u ON u.id = s.user_id
WHERE n.id = ANY(@ids::uuid[])
  AND (n.kind = 'done' OR n.audience = 'owner' OR u.notify_operator)
ON CONFLICT DO NOTHING;

-- name: ExpandWebhookDeliveries :exec
INSERT INTO notification_deliveries (notification_id, user_id, channel, next_attempt_at, created_at)
SELECT n.id, w.user_id, 'webhook', @at, @at
FROM notifications n
CROSS JOIN user_webhooks w
JOIN users u ON u.id = w.user_id
WHERE n.id = ANY(@ids::uuid[]) AND w.enabled
  -- The webhook of a user carries tasks only.
  AND n.kind <> 'runner_not_ready'
  AND (n.kind = 'done' OR n.audience = 'owner' OR u.notify_operator)
ON CONFLICT DO NOTHING;

-- name: MarkNotificationsExpanded :exec
UPDATE notifications SET expanded_at = @at, updated_at = now() WHERE id = ANY(@ids::uuid[]);

-- name: ClaimDeliveries :many
-- The claim is a lease: the delivery is due again after two minutes, so a
-- server that dies in the middle of a send loses nothing.
WITH due AS (
    SELECT d.id FROM notification_deliveries d
    JOIN notifications n ON n.id = d.notification_id
    JOIN users u ON u.id = d.user_id
    WHERE d.status = 'pending' AND d.next_attempt_at <= sqlc.arg(claimed_at)
      AND (n.kind = 'done' OR n.audience = 'owner' OR u.notify_operator)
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
       n.kind, n.reason, n.task_id, n.project_id, n.task_number, n.runner_id, n.title, n.secret, n.created_at AS occurred_at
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

-- name: MarkFailed :exec
UPDATE notification_deliveries
SET status = 'failed', last_error = @last_error, updated_at = now()
WHERE id = @id;

-- name: DeleteOldNotifications :execrows
DELETE FROM notifications WHERE created_at < @before;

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
ORDER BY created_at DESC, id DESC
LIMIT 1;
