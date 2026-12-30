-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
ALTER TABLE runs ADD COLUMN reading_stats jsonb;
ALTER TABLE runs ADD CONSTRAINT runs_reading_stats_check
    CHECK (jsonb_typeof(reading_stats) = 'object') NOT VALID;
ALTER TABLE runs VALIDATE CONSTRAINT runs_reading_stats_check;

ALTER TABLE checks ADD COLUMN merge_url_without_lines text;
ALTER TABLE checks ADD CONSTRAINT checks_merge_url_without_lines_check
    CHECK (merge_url_without_lines IS NULL OR (
        merge_url_without_lines ~ '[^[:space:]]' AND state = 'finished'
        AND finished_at IS NOT NULL AND outcome IS NOT DISTINCT FROM 'ok'
        AND action IN ('merge_pull_request', 'wait_for_merge')
        AND num_nonnulls(merged_pull_request_url, lines_added, lines_removed) = 0
    )) NOT VALID;
ALTER TABLE checks VALIDATE CONSTRAINT checks_merge_url_without_lines_check;

-- +goose Down
ALTER TABLE checks DROP COLUMN merge_url_without_lines;
ALTER TABLE runs DROP COLUMN reading_stats;
