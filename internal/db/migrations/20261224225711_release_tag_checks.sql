-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The last comparison of a published version with the Git tags. requested_at
-- tells a running check that a newer one was asked for.
ALTER TABLE project_releases
    ADD COLUMN tag_check_state text NOT NULL DEFAULT 'none'
        CHECK (tag_check_state IN ('none', 'pending', 'done', 'failed')),
    ADD COLUMN tag_check_reason text NOT NULL DEFAULT ''
        CHECK (tag_check_reason IN ('', 'not_installed', 'no_permission', 'no_tag', 'too_large', 'unreadable')),
    ADD COLUMN tag_check_requested_at timestamptz,
    ADD COLUMN tag_checked_at timestamptz;

CREATE INDEX project_releases_tag_check_pending_idx ON project_releases (tag_check_requested_at)
    WHERE tag_check_state = 'pending';

-- What the last check saw of one task: its merge commit and the lowest version
-- tag that contains it. A tag_version without a reason that is null means that
-- no version tag contains the commit.
CREATE TABLE task_tag_checks (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    task_id uuid NOT NULL UNIQUE REFERENCES tasks (id) ON DELETE CASCADE,
    merge_commit_sha text,
    tag_version text,
    reason text NOT NULL DEFAULT ''
        CHECK (reason IN ('', 'no_pull_request', 'other_repository', 'not_merged', 'unreadable')),
    checked_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE task_tag_checks;
DROP INDEX project_releases_tag_check_pending_idx;
ALTER TABLE project_releases
    DROP COLUMN tag_check_state,
    DROP COLUMN tag_check_reason,
    DROP COLUMN tag_check_requested_at,
    DROP COLUMN tag_checked_at;
