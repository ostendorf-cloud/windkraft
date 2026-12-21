// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"os"
	"strconv"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

func TestTaskBranchMigration(t *testing.T) {
	t.Parallel()
	conn, err := sql.Open("pgx", dbtest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), 61); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"plan"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows WHERE name = 'w'`,
		`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, t, 'new', 'agent' FROM projects CROSS JOIN unnest(ARRAY['old one','old two']) t`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Every task that existed keeps the name it has on the remote.
	rows, err := conn.QueryContext(t.Context(), `SELECT number, branch, branch_pushed FROM tasks`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	seen := 0
	for rows.Next() {
		var number int64
		var branch string
		var pushed bool
		if err := rows.Scan(&number, &branch, &pushed); err != nil {
			t.Fatal(err)
		}
		if want := "windkraft/" + strconv.FormatInt(number, 10); branch != want || !pushed {
			t.Errorf("task %d: branch %q pushed %v, want %q pushed", number, branch, pushed, want)
		}
		seen++
	}
	if err := rows.Err(); err != nil || seen != 2 {
		t.Fatalf("saw %d tasks, error %v", seen, err)
	}

	// A new task starts with a temporary name that is not pushed.
	var number int64
	var branch string
	var pushed bool
	if err := conn.QueryRowContext(t.Context(),
		`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 'new one', 'new', 'agent' FROM projects RETURNING number, branch, branch_pushed`).
		Scan(&number, &branch, &pushed); err != nil {
		t.Fatal(err)
	}
	if branch != "windkraft/"+strconv.FormatInt(number, 10) || pushed {
		t.Errorf("new task: branch %q pushed %v", branch, pushed)
	}

	// A name is unique in a project, finished tasks included.
	if _, err := conn.ExecContext(t.Context(), `UPDATE tasks SET branch = 'feat/same', state = 'done' WHERE title = 'old one'`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(t.Context(), `UPDATE tasks SET branch = 'feat/same' WHERE title = 'old two'`); err == nil {
		t.Error("two tasks of a project got the same branch")
	}
}
