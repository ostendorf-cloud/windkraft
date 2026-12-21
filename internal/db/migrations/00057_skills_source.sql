-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Where the rules of the agent steps come from: a skills repository and a pin
-- of the installation. Both are empty until an administrator sets them, and
-- both are set or both are empty.
ALTER TABLE settings
    ADD COLUMN skills_repository_url text NOT NULL DEFAULT '',
    ADD COLUMN skills_ref            text NOT NULL DEFAULT '',
    ADD CONSTRAINT settings_skills_both_or_none CHECK ((skills_repository_url = '') = (skills_ref = ''));

-- The repository and the commit a run used. NULL for a run that started before
-- the rules came from a skills repository, or that never started.
ALTER TABLE runs
    ADD COLUMN skills_repository_url text,
    ADD COLUMN skills_commit         text;

-- An override of the pin of the installation for this task. Nothing sets it
-- yet: an initiative sets it later.
ALTER TABLE tasks
    ADD COLUMN skills_ref text;

-- +goose Down
ALTER TABLE tasks DROP COLUMN skills_ref;
ALTER TABLE runs DROP COLUMN skills_commit, DROP COLUMN skills_repository_url;
ALTER TABLE settings DROP CONSTRAINT settings_skills_both_or_none, DROP COLUMN skills_ref, DROP COLUMN skills_repository_url;
