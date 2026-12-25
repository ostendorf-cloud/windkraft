-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The changed lines of the pull request a merge check saw merged. A check
-- without them holds none of the three values.
ALTER TABLE checks
    ADD COLUMN merged_pull_request_url text,
    ADD COLUMN lines_added integer,
    ADD COLUMN lines_removed integer;
ALTER TABLE checks
    ADD CONSTRAINT checks_changed_lines_check
        CHECK (num_nulls(merged_pull_request_url, lines_added, lines_removed) IN (0, 3)
            AND lines_added >= 0 AND lines_removed >= 0) NOT VALID;
ALTER TABLE checks VALIDATE CONSTRAINT checks_changed_lines_check;

-- +goose Down
ALTER TABLE checks
    DROP COLUMN merged_pull_request_url,
    DROP COLUMN lines_added,
    DROP COLUMN lines_removed;
