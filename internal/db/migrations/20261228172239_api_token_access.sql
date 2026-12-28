-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- full keeps existing rights, read allows listed reads, create_tasks files tasks.
ALTER TABLE api_tokens ADD COLUMN access text NOT NULL DEFAULT 'full'
    CHECK (access IN ('full', 'read', 'create_tasks'));

-- +goose Down
DELETE FROM api_tokens WHERE access <> 'full';
ALTER TABLE api_tokens DROP COLUMN access;
