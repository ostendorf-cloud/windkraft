-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A built-in workflow comes with the release: builtin is its stable key. NULL is
-- the workflow of a person.
ALTER TABLE workflows ADD COLUMN builtin text UNIQUE;

-- The rules are part of the workflow now, so no skills repository is set.
ALTER TABLE settings DROP CONSTRAINT settings_skills_both_or_none, DROP COLUMN skills_ref, DROP COLUMN skills_repository_url;
ALTER TABLE tasks DROP COLUMN skills_ref;

-- What a run took its rules from. NULL for older runs. A turn and a sorting have
-- no workflow. runs.skills_repository_url and runs.skills_commit stay: they are
-- the record of older runs.
ALTER TABLE runs
    ADD COLUMN workflow_id      uuid,
    ADD COLUMN workflow_version integer,
    ADD COLUMN release          text,
    ADD COLUMN rules_hash       text;

-- +goose Down
ALTER TABLE runs DROP COLUMN rules_hash, DROP COLUMN release, DROP COLUMN workflow_version, DROP COLUMN workflow_id;
ALTER TABLE tasks ADD COLUMN skills_ref text;
ALTER TABLE settings
    ADD COLUMN skills_repository_url text NOT NULL DEFAULT '',
    ADD COLUMN skills_ref            text NOT NULL DEFAULT '',
    ADD CONSTRAINT settings_skills_both_or_none CHECK ((skills_repository_url = '') = (skills_ref = ''));
ALTER TABLE workflows DROP COLUMN builtin;
