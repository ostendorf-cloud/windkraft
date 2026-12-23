-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- How urgent an item is that needs a person. Null for the kinds that need
-- nobody to act.
ALTER TABLE notifications
    ADD COLUMN level text CHECK (level IN ('normal', 'important', 'urgent'));
UPDATE notifications
SET level = CASE WHEN reason = 'secret_caught' THEN 'urgent' ELSE 'important' END, updated_at = now()
WHERE kind = 'needs_person';

-- released_at is null while a push waits for its turn. The deliveries of before
-- the upgrade are released, so that the pending ones go out as they would have.
ALTER TABLE notification_deliveries
    ADD COLUMN released_at timestamptz,
    ADD COLUMN merged_into uuid REFERENCES notification_deliveries (id) ON DELETE SET NULL,
    DROP CONSTRAINT notification_deliveries_status_check,
    -- skipped: answered before it was sent. merged: went out in the push of merged_into.
    ADD CONSTRAINT notification_deliveries_status_check CHECK (status IN ('pending', 'delivered', 'failed', 'skipped', 'merged'));
UPDATE notification_deliveries SET released_at = created_at;
CREATE INDEX notification_deliveries_merged_idx ON notification_deliveries (merged_into);

-- Quiet hours are minutes of the day in a time zone.
ALTER TABLE users
    ADD COLUMN quiet_from smallint CHECK (quiet_from BETWEEN 0 AND 1439),
    ADD COLUMN quiet_to smallint CHECK (quiet_to BETWEEN 0 AND 1439),
    ADD COLUMN quiet_time_zone text,
    ADD COLUMN away_until timestamptz,
    ADD CONSTRAINT users_quiet_hours_check CHECK (
        num_nulls(quiet_from, quiet_to, quiet_time_zone) IN (0, 3) AND quiet_from <> quiet_to
    );

-- +goose Down
ALTER TABLE users
    DROP CONSTRAINT users_quiet_hours_check,
    DROP COLUMN quiet_from,
    DROP COLUMN quiet_to,
    DROP COLUMN quiet_time_zone,
    DROP COLUMN away_until;
-- The rules of before know no skipped and no merged delivery.
UPDATE notification_deliveries SET status = 'failed', updated_at = now() WHERE status IN ('skipped', 'merged');
DROP INDEX notification_deliveries_merged_idx;
ALTER TABLE notification_deliveries
    DROP CONSTRAINT notification_deliveries_status_check,
    ADD CONSTRAINT notification_deliveries_status_check CHECK (status IN ('pending', 'delivered', 'failed')),
    DROP COLUMN released_at,
    DROP COLUMN merged_into;
ALTER TABLE notifications DROP COLUMN level;
