-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- True for a run whose start frame never left the server: no runner got it. It
-- counts against no limit and says nothing about the work of the task.
ALTER TABLE runs ADD COLUMN not_sent boolean NOT NULL DEFAULT false;
UPDATE runs SET not_sent = true
WHERE state = 'lost' AND started_at IS NULL AND failure_detail = 'The start frame could not be sent.';

-- +goose Down
ALTER TABLE runs DROP COLUMN not_sent;
