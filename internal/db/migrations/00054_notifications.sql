-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A notification is written in the transaction of the change that caused it.
-- The dispatcher then makes one delivery for each channel of each user and
-- sends it, and tries again from here when a send failed.
CREATE TABLE notifications (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    kind        text        NOT NULL CHECK (kind IN ('needs_person', 'done')),
    reason      text        CHECK (reason IN ('human_step', 'needs_attention')),
    task_id     uuid        NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    project_id  uuid        NOT NULL,
    task_number bigint      NOT NULL,
    title       text        NOT NULL CHECK (char_length(title) <= 200),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    -- When the deliveries were made. Null until then.
    expanded_at timestamptz
);

CREATE INDEX notifications_unexpanded_idx ON notifications (created_at) WHERE expanded_at IS NULL;
CREATE INDEX notifications_created_at_idx ON notifications (created_at);
CREATE INDEX notifications_task_id_idx ON notifications (task_id);

-- One signed webhook of a user. The server signs with the secret, so the
-- secret is stored as it is.
CREATE TABLE user_webhooks (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    -- A user has at most one webhook. The unique index also serves the foreign key.
    user_id    uuid        NOT NULL UNIQUE REFERENCES users (id) ON DELETE CASCADE,
    url        text        NOT NULL CHECK (url LIKE 'https://%' AND char_length(url) <= 2000),
    secret     text        NOT NULL,
    enabled    boolean     NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE notification_deliveries (
    id                    uuid        PRIMARY KEY DEFAULT uuidv7(),
    notification_id       uuid        NOT NULL REFERENCES notifications (id) ON DELETE CASCADE,
    user_id               uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    channel               text        NOT NULL CHECK (channel IN ('push', 'webhook')),
    -- The subscription of a push delivery. It is null after the subscription was removed.
    push_subscription_id  uuid        REFERENCES push_subscriptions (id) ON DELETE SET NULL,
    status                text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'delivered', 'failed')),
    attempts              int         NOT NULL DEFAULT 0,
    next_attempt_at       timestamptz NOT NULL DEFAULT now(),
    last_attempt_at       timestamptz,
    last_error            text        CHECK (char_length(last_error) <= 200),
    delivered_at          timestamptz,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    CHECK (channel = 'push' OR push_subscription_id IS NULL)
);

-- A second expansion of a notification inserts nothing. Partial indexes keep
-- the rule when a removed subscription leaves a null behind.
CREATE UNIQUE INDEX notification_deliveries_push_idx ON notification_deliveries (notification_id, push_subscription_id)
    WHERE channel = 'push' AND push_subscription_id IS NOT NULL;
CREATE UNIQUE INDEX notification_deliveries_webhook_idx ON notification_deliveries (notification_id, user_id)
    WHERE channel = 'webhook';
CREATE INDEX notification_deliveries_due_idx ON notification_deliveries (next_attempt_at) WHERE status = 'pending';
CREATE INDEX notification_deliveries_user_idx ON notification_deliveries (user_id, channel, created_at DESC);
CREATE INDEX notification_deliveries_notification_idx ON notification_deliveries (notification_id);
CREATE INDEX notification_deliveries_subscription_idx ON notification_deliveries (push_subscription_id);
