-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
ALTER TABLE tasks ADD COLUMN branch text;
ALTER TABLE tasks ADD COLUMN branch_pushed boolean NOT NULL DEFAULT false;

-- Existing tasks keep the name they have on the remote.
UPDATE tasks SET branch = 'windkraft/' || number, branch_pushed = true;

ALTER TABLE tasks ALTER COLUMN branch SET NOT NULL;
CREATE UNIQUE INDEX tasks_project_id_branch_key ON tasks (project_id, branch);

-- A new task starts with a temporary name. The Plan step or a person replaces it
-- until the branch is pushed.
-- +goose StatementBegin
CREATE FUNCTION tasks_default_branch() RETURNS trigger AS $$
BEGIN
    IF NEW.branch IS NULL THEN
        NEW.branch := 'windkraft/' || NEW.number;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER tasks_default_branch BEFORE INSERT ON tasks
    FOR EACH ROW EXECUTE FUNCTION tasks_default_branch();

-- +goose Down
DROP TRIGGER tasks_default_branch ON tasks;
DROP FUNCTION tasks_default_branch();
DROP INDEX tasks_project_id_branch_key;
ALTER TABLE tasks DROP COLUMN branch_pushed;
ALTER TABLE tasks DROP COLUMN branch;
