-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- check_pushed marks a workspace the runner is to remove once it has seen for
-- itself that nothing in it is missing on the remote.
ALTER TABLE kept_workspaces ADD COLUMN check_pushed boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE kept_workspaces DROP COLUMN check_pushed;
