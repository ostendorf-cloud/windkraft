-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- pg_trgm is a trusted extension: the owner of the database may create it
-- without being a superuser.
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- The text a search reads, in a table of its own: with the index on tasks every
-- change of a task would pay for it, and a common word was five times slower.
CREATE TABLE task_search (
    task_id    uuid PRIMARY KEY REFERENCES tasks (id) ON DELETE CASCADE,
    body       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose StatementBegin
CREATE FUNCTION tasks_write_search() RETURNS trigger AS $$
BEGIN
    INSERT INTO task_search (task_id, body)
    VALUES (NEW.id, lower(NEW.title || E'\n' || NEW.description))
    ON CONFLICT (task_id) DO UPDATE SET body = EXCLUDED.body, updated_at = now()
    WHERE task_search.body IS DISTINCT FROM EXCLUDED.body;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER tasks_write_search AFTER INSERT OR UPDATE OF title, description ON tasks
    FOR EACH ROW EXECUTE FUNCTION tasks_write_search();

INSERT INTO task_search (task_id, body)
SELECT id, lower(title || E'\n' || description) FROM tasks;

CREATE INDEX task_search_body_idx ON task_search USING gin (body gin_trgm_ops);

-- +goose Down
-- The extension stays: something else may use it.
DROP TRIGGER tasks_write_search ON tasks;
DROP FUNCTION tasks_write_search();
DROP TABLE task_search;
