-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
ALTER TABLE limit_pauses
    ADD COLUMN hit_at timestamptz,
    ADD COLUMN limit_window text CHECK (limit_window ~ '^(five_hour|week|model:[A-Za-z0-9][A-Za-z0-9._ :/+-]{0,79})$');

-- +goose Down
ALTER TABLE limit_pauses DROP COLUMN limit_window, DROP COLUMN hit_at;
