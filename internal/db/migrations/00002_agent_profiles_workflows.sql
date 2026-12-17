-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
CREATE TABLE agent_profiles (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    name       text        NOT NULL UNIQUE CHECK (name ~ '^[a-z0-9][a-z0-9._-]*$' AND char_length(name) <= 60),
    agent_type text        NOT NULL CHECK (agent_type IN ('claude')),
    model      text        NOT NULL CHECK (char_length(model) BETWEEN 1 AND 100),
    arguments  text[]      NOT NULL DEFAULT '{}' CHECK (cardinality(arguments) <= 20 AND char_length(array_to_string(arguments, E'\n')) <= 4200),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- The steps of a workflow are one JSONB document. A workflow is always read
-- and written whole, a step keeps its identity through its key, and the order
-- is the order of the array. The document is {"shape": 1, "steps": [...]}. A
-- change of the shape of a step raises the number, and the reader converts
-- older shapes. The server validates the document before it writes it. A
-- table per step would need a position, a key unique per workflow and a table
-- of outcomes, and every write would replace all of them in one transaction
-- anyway.
CREATE TABLE workflows (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    name       text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    version    integer     NOT NULL DEFAULT 1 CHECK (version >= 1),
    document   jsonb       NOT NULL CHECK (
        jsonb_typeof(document) = 'object'
        AND jsonb_typeof(document -> 'shape') = 'number'
        AND jsonb_typeof(document -> 'steps') = 'array'
        AND jsonb_array_length(document -> 'steps') >= 1
    ),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX workflows_name_id_idx ON workflows (name, id);
