-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The short number of an initiative for people, one sequence for the instance.
CREATE SEQUENCE initiative_numbers AS bigint;

-- An initiative is an idea of a person that becomes a concept and then tasks.
-- It belongs to the whole instance, not to one project, because it may name
-- several repositories. One approval covers exactly one version of the concept.
CREATE TABLE initiatives (
    id                  uuid        PRIMARY KEY DEFAULT uuidv7(),
    number              bigint      NOT NULL UNIQUE DEFAULT nextval('initiative_numbers'),
    title               text        NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    -- The idea in the words of the person. It never changes.
    idea                text        NOT NULL CHECK (char_length(idea) BETWEEN 1 AND 20000),
    state               text        NOT NULL CHECK (state IN ('asking', 'concept_ready', 'approved', 'building',
                                                              'waiting_for_owner', 'live', 'failed', 'canceled')),
    -- The latest saved concept version. Null until the first concept round.
    current_version     integer     CHECK (current_version >= 1),
    -- The approval: the version and the hash the person approved, who and when.
    -- It keeps naming an old version until a new approval replaces it.
    approved_version    integer     CHECK (approved_version >= 1),
    approved_sha256     bytea       CHECK (octet_length(approved_sha256) = 32),
    approved_by_user_id uuid        REFERENCES users (id),
    approved_at         timestamptz,
    created_by_user_id  uuid        NOT NULL REFERENCES users (id),
    state_changed_at    timestamptz NOT NULL DEFAULT now(),
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    CHECK ((approved_version IS NULL) = (approved_sha256 IS NULL)
           AND (approved_version IS NULL) = (approved_by_user_id IS NULL)
           AND (approved_version IS NULL) = (approved_at IS NULL)),
    CHECK (approved_version IS NULL OR (current_version IS NOT NULL AND approved_version <= current_version))
);

CREATE INDEX initiatives_state_id_idx ON initiatives (state, id DESC);
CREATE INDEX initiatives_approved_by_user_id_idx ON initiatives (approved_by_user_id);
CREATE INDEX initiatives_created_by_user_id_idx ON initiatives (created_by_user_id);

-- A saved concept. A row is never updated: a change of the concept is a new
-- version, and the approval names the version and its hash.
CREATE TABLE initiative_versions (
    id                  uuid        PRIMARY KEY DEFAULT uuidv7(),
    initiative_id       uuid        NOT NULL REFERENCES initiatives (id),
    version             integer     NOT NULL CHECK (version >= 1),
    concept             text        NOT NULL CHECK (char_length(concept) BETWEEN 1 AND 100000),
    acceptance_criteria text[]      NOT NULL CHECK (cardinality(acceptance_criteria) BETWEEN 1 AND 50),
    out_of_scope        text[]      NOT NULL CHECK (cardinality(out_of_scope) <= 50),
    -- The cost frame: free text and an optional limit in millionths of a US dollar.
    cost_text           text        NOT NULL CHECK (char_length(cost_text) <= 4000),
    cost_max_micros     bigint      CHECK (cost_max_micros > 0),
    -- SHA-256 over the fields that define the scope, written by the server.
    sha256              bytea       NOT NULL CHECK (octet_length(sha256) = 32),
    created_by_user_id  uuid        REFERENCES users (id),
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (initiative_id, version)
);

CREATE INDEX initiative_versions_created_by_user_id_idx ON initiative_versions (created_by_user_id);

-- The repositories a version names, as windkraft projects.
CREATE TABLE initiative_version_projects (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    version_id uuid        NOT NULL REFERENCES initiative_versions (id),
    project_id uuid        NOT NULL REFERENCES projects (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (version_id, project_id)
);

CREATE INDEX initiative_version_projects_project_id_idx ON initiative_version_projects (project_id);

-- A round of the talk between the person and the agent's client. A round holds
-- either questions or a concept version, never both.
CREATE TABLE initiative_rounds (
    id                  uuid        PRIMARY KEY DEFAULT uuidv7(),
    initiative_id       uuid        NOT NULL REFERENCES initiatives (id),
    number              integer     NOT NULL CHECK (number >= 1),
    -- Set for a concept round.
    version_id          uuid        REFERENCES initiative_versions (id),
    -- The comment of a person who asked for changes to this concept round.
    change_request      text        CHECK (char_length(change_request) <= 20000),
    decide_all_open     boolean     NOT NULL DEFAULT false,
    answered_at         timestamptz,
    answered_by_user_id uuid        REFERENCES users (id),
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (initiative_id, number),
    CHECK ((answered_at IS NULL) = (answered_by_user_id IS NULL))
);

CREATE INDEX initiative_rounds_version_id_idx ON initiative_rounds (version_id);
CREATE INDEX initiative_rounds_answered_by_user_id_idx ON initiative_rounds (answered_by_user_id);

-- A question of a round, with the answer once there is one. The columns of the
-- question are those of human_request_questions.
CREATE TABLE initiative_questions (
    id                  uuid        PRIMARY KEY DEFAULT uuidv7(),
    round_id            uuid        NOT NULL REFERENCES initiative_rounds (id),
    question_id         text        NOT NULL CHECK (question_id ~ '^[A-Za-z0-9_-]{1,40}$'),
    position            integer     NOT NULL CHECK (position >= 0),
    title               text        NOT NULL CHECK (char_length(title) <= 200),
    body                text        NOT NULL CHECK (char_length(body) <= 4000),
    recommended         text        CHECK (char_length(recommended) <= 4000),
    kind                text        NOT NULL DEFAULT 'text' CHECK (kind IN ('text', 'single', 'multiple')),
    options             jsonb       NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(options) = 'array'),
    recommended_options text[]      NOT NULL DEFAULT '{}',
    answer              text        CHECK (char_length(answer) <= 4000),
    selected            text[]      NOT NULL DEFAULT '{}',
    decide_yourself     boolean     NOT NULL DEFAULT false,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (round_id, question_id),
    UNIQUE (round_id, position)
);

-- The initiative a task belongs to. Tasks without one behave as before.
ALTER TABLE tasks ADD COLUMN initiative_id uuid REFERENCES initiatives (id);
CREATE INDEX tasks_initiative_id_idx ON tasks (initiative_id);
