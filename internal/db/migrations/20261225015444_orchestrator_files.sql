-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up

-- The files of the messages of people. The content is here, so a dump holds
-- it. It goes 90 days after the upload, or when a person deletes it. The row of
-- a sent file stays, with its name and size.
CREATE TABLE orchestrator_files (
    id             uuid        PRIMARY KEY DEFAULT uuidv7(),
    message_id     uuid        REFERENCES orchestrator_messages (id),
    position       integer     NOT NULL DEFAULT 0,
    user_id        uuid        NOT NULL REFERENCES users (id),
    name           text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
    media_type     text        NOT NULL CHECK (media_type IN ('image/png', 'image/jpeg', 'image/webp', 'application/pdf', 'text/plain')),
    size           bigint      NOT NULL CHECK (size BETWEEN 1 AND 10485760),
    content        bytea,
    removed_at     timestamptz,
    removed_reason text        CHECK (removed_reason IN ('deleted', 'expired')),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CHECK ((content IS NULL) = (removed_at IS NOT NULL)),
    CHECK ((removed_reason IS NOT NULL) = (removed_at IS NOT NULL))
);

CREATE INDEX orchestrator_files_message_id_idx ON orchestrator_files (message_id);
CREATE INDEX orchestrator_files_user_id_idx ON orchestrator_files (user_id);
CREATE INDEX orchestrator_files_created_at_idx ON orchestrator_files (created_at) WHERE content IS NOT NULL;

-- +goose Down
DROP TABLE orchestrator_files;
