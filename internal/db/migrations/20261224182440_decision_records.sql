-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- What a runner reported of the default branch of a repository: the concept and
-- the decision records. Git is the source, so every row can be rebuilt.
CREATE TABLE repository_indexes (
    repository_key text        PRIMARY KEY,
    repository_url text        NOT NULL,
    commit_sha     text        NOT NULL CHECK (commit_sha ~ '^[0-9a-f]{40}$'),
    -- The text of CONCEPT.md. Null: the repository has none.
    concept        text,
    -- The files that were not read, each with path and reason.
    skipped        jsonb       NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(skipped) = 'array'),
    indexed_at     timestamptz NOT NULL DEFAULT now(),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE decision_records (
    id             uuid        PRIMARY KEY DEFAULT uuidv7(),
    repository_key text        NOT NULL REFERENCES repository_indexes (repository_key) ON DELETE CASCADE,
    path           text        NOT NULL,
    number         integer     NOT NULL CHECK (number BETWEEN 0 AND 9999),
    title          text        NOT NULL CHECK (char_length(title) <= 200),
    status         text        NOT NULL CHECK (status IN ('proposed', 'accepted', 'superseded', 'retired')),
    decided_on     date,
    superseded_by  text,
    retired_to     text,
    summary        text        NOT NULL DEFAULT '' CHECK (char_length(summary) <= 500),
    body           text        NOT NULL DEFAULT '',
    -- "simple": the records are written in any language.
    search         tsvector    NOT NULL GENERATED ALWAYS AS (
        setweight(to_tsvector('simple', title), 'A') || setweight(to_tsvector('simple', body), 'B')
    ) STORED,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT decision_records_path_key UNIQUE (repository_key, path)
);

CREATE INDEX decision_records_search_idx ON decision_records USING gin (search);

-- The project whose decision records bind every project. Null: none.
ALTER TABLE settings ADD COLUMN decisions_project_id uuid REFERENCES projects (id);
CREATE INDEX settings_decisions_project_id_idx ON settings (decisions_project_id);

-- +goose Down
ALTER TABLE settings DROP COLUMN decisions_project_id;
DROP TABLE decision_records;
DROP TABLE repository_indexes;
