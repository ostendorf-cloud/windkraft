-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- What a run was started with and what of it the agent used: the size of the
-- brief, the loaded plugins and the names of the used skills. Null is unknown,
-- an empty list is none. No default, so older runs stay unknown.
ALTER TABLE runs
    ADD COLUMN brief_bytes bigint CHECK (brief_bytes >= 0),
    ADD COLUMN plugins jsonb CHECK (jsonb_typeof(plugins) = 'array'),
    ADD COLUMN skills text[];

-- +goose Down
ALTER TABLE runs
    DROP COLUMN skills,
    DROP COLUMN plugins,
    DROP COLUMN brief_bytes;
