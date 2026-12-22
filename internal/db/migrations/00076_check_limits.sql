-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A check that waits for the API limit of GitHub: until when it waits, and how
-- long it waited so far, which extends its deadline.
ALTER TABLE checks ADD COLUMN limited_until timestamptz;
ALTER TABLE checks ADD COLUMN limit_waited_seconds integer NOT NULL DEFAULT 0 CHECK (limit_waited_seconds >= 0);

-- +goose Down
ALTER TABLE checks DROP COLUMN limit_waited_seconds;
ALTER TABLE checks DROP COLUMN limited_until;
