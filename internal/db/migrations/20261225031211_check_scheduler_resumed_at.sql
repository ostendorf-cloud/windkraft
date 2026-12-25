-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- When the scheduler was last resumed while the check was not sent to its runner yet. The timeout
-- of the check then counts from this time. It is empty for a check no such pause held back.
ALTER TABLE checks ADD COLUMN scheduler_resumed_at timestamptz;

-- +goose Down
ALTER TABLE checks DROP COLUMN scheduler_resumed_at;
