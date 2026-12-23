-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A task that started by itself from an incoming item has no person.
ALTER TABLE tasks DROP CONSTRAINT tasks_created_by_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_created_by_check CHECK (created_by IN ('user', 'agent', 'source'));

-- A place issues come from: the issues of one GitHub repository, or the issues
-- of one Linear team, optionally narrowed to one Linear project.
CREATE TABLE sources (
    id             uuid        PRIMARY KEY DEFAULT uuidv7(),
    kind           text        NOT NULL CHECK (kind IN ('github', 'linear')),
    name           text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    -- owner/repo for GitHub. The Linear team id, then a slash and the Linear
    -- project id when the source is narrowed to one project.
    external_key   text        NOT NULL CHECK (char_length(external_key) BETWEEN 1 AND 200),
    project_id     uuid        NOT NULL REFERENCES projects (id),
    -- An item starts a task by itself when it has one of these labels or its
    -- author is in the list. Empty lists: every item waits.
    start_labels   text[]      NOT NULL DEFAULT '{}' CHECK (cardinality(start_labels) <= 50),
    start_authors  text[]      NOT NULL DEFAULT '{}' CHECK (cardinality(start_authors) <= 50),
    enabled        boolean     NOT NULL DEFAULT true,
    reconciled_at  timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (kind, external_key)
);

CREATE INDEX sources_project_id_idx ON sources (project_id);

-- One issue. A repeated delivery updates the row. The issue keeps the source it
-- came in through, also when it moves into the scope of another source.
CREATE TABLE incoming_items (
    id                  uuid        PRIMARY KEY DEFAULT uuidv7(),
    source_id           uuid        NOT NULL REFERENCES sources (id),
    -- The kind of the source. It is here so that one issue has one item.
    kind                text        NOT NULL CHECK (kind IN ('github', 'linear')),
    external_id         text        NOT NULL CHECK (char_length(external_id) BETWEEN 1 AND 200),
    number_label        text        NOT NULL CHECK (char_length(number_label) <= 100),
    url                 text        NOT NULL CHECK (char_length(url) <= 2000),
    title               text        NOT NULL CHECK (char_length(title) <= 1000),
    body                text        NOT NULL DEFAULT '' CHECK (octet_length(body) <= 65536),
    author              text        NOT NULL DEFAULT '' CHECK (char_length(author) <= 200),
    labels              text[]      NOT NULL DEFAULT '{}',
    state               text        NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'started', 'ignored')),
    task_id             uuid        REFERENCES tasks (id),
    decided_by_user_id  uuid        REFERENCES users (id),
    -- The id of the one status comment on the issue, once written.
    status_comment_id   text,
    -- The status the comment shows now.
    reported_status     text,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (kind, external_id),
    CHECK ((state = 'started') = (task_id IS NOT NULL))
);

CREATE INDEX incoming_items_source_id_idx ON incoming_items (source_id, id);
CREATE INDEX incoming_items_state_idx ON incoming_items (state, id DESC);
CREATE INDEX incoming_items_task_id_idx ON incoming_items (task_id);
CREATE INDEX incoming_items_decided_by_idx ON incoming_items (decided_by_user_id);
