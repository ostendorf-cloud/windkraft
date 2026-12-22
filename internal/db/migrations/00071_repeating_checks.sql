-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The failed checks a pending check repeats right now, NULL without a repeat.
ALTER TABLE checks ADD COLUMN repeating_checks text[];

-- +goose Down
ALTER TABLE checks DROP COLUMN repeating_checks;
