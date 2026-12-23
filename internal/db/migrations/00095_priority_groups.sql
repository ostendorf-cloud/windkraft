-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The ordered groups of projects. The place of a waiting task comes from the
-- group of its project and its own priority. The positions are 1 to n without
-- gaps, which the server keeps. The unique constraint is deferrable, so that one
-- UPDATE can shift several rows.
CREATE TABLE priority_groups (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    name       text        NOT NULL UNIQUE CHECK (char_length(name) BETWEEN 1 AND 100),
    position   integer     NOT NULL CHECK (position >= 1),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT priority_groups_position_key UNIQUE (position) DEFERRABLE INITIALLY IMMEDIATE
);

ALTER TABLE projects ADD COLUMN priority_group_id uuid REFERENCES priority_groups (id) ON DELETE SET NULL;
CREATE INDEX projects_priority_group_id_idx ON projects (priority_group_id);

-- The one place that holds the rule for a project without a group: it counts as
-- in the last group, and without any group every project counts as in group 1.
CREATE VIEW project_group_numbers AS
SELECT p.id AS project_id,
       COALESCE(g.position, l.position, 1)::int AS group_number,
       g.name AS group_name,
       (l.position IS NOT NULL)::boolean AS has_groups
FROM projects p
LEFT JOIN priority_groups g ON g.id = p.priority_group_id
CROSS JOIN (SELECT max(position) AS position FROM priority_groups) l;

-- +goose Down
DROP VIEW project_group_numbers;
ALTER TABLE projects DROP COLUMN priority_group_id;
DROP TABLE priority_groups;
