-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- When the server first refused the runner because it speaks an older protocol, NULL while the last
-- hello was accepted. The version column then holds the version of the refused runner. runners_public
-- does not get the column: only the list of what blocks runs reads it, from the table.
ALTER TABLE runners ADD COLUMN outdated_since timestamptz;

-- +goose Down
ALTER TABLE runners DROP COLUMN outdated_since;
