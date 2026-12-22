// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

func open(t *testing.T, url string) *sql.DB {
	t.Helper()
	conn, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func migrations(t *testing.T, conn *sql.DB) *goose.Provider {
	t.Helper()
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func execAll(t *testing.T, conn *sql.DB, queries ...string) {
	t.Helper()
	for _, q := range queries {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func TestTaskSearchMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	if _, err := provider.UpTo(t.Context(), 80); err != nil {
		t.Fatal(err)
	}
	execAll(t, conn,
		`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"plan"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows WHERE name = 'w'`,
		`INSERT INTO tasks (project_id, title, description, state, created_by)
		 SELECT p.id, 'Task ' || n, 'Text of the task ' || md5(n::text), 'new', 'agent' FROM projects p, generate_series(1, 10000) n`,
	)
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatal(err)
	}

	var found int
	if err := conn.QueryRowContext(t.Context(),
		`SELECT count(*) FROM task_search WHERE body LIKE '%task 9999' || E'\n' || '%'`).Scan(&found); err != nil {
		t.Fatal(err)
	}
	if found != 1 {
		t.Errorf("a task from before the migration was found %d times", found)
	}

	execAll(t, conn, `ANALYZE task_search`)
	rows, err := conn.QueryContext(t.Context(), `EXPLAIN SELECT task_id FROM task_search WHERE body LIKE '%zebra%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var plan strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(line + "\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.String(), "task_search_body_idx") {
		t.Errorf("the search does not use the index:\n%s", plan.String())
	}

	// A task that goes takes its text with it.
	execAll(t, conn, `DELETE FROM tasks WHERE title = 'Task 1'`)
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM task_search`).Scan(&found); err != nil || found != 9999 {
		t.Errorf("task_search has %d rows, error %v", found, err)
	}
}

// The server migrates as the role that owns its database, which is no
// superuser. pg_trgm is a trusted extension, so this role creates it.
func TestMigrationsAsOwnerWithoutSuperuser(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	admin := open(t, raw)
	var mayCreateRoles bool
	if err := admin.QueryRowContext(t.Context(),
		`SELECT rolsuper OR rolcreaterole FROM pg_roles WHERE rolname = current_user`).Scan(&mayCreateRoles); err != nil {
		t.Fatal(err)
	}
	if !mayCreateRoles {
		t.Skip("the user of the test server may not create roles")
	}
	target, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	// Both are named after the database of the test, so no other run has them.
	name := strings.TrimPrefix(target.Path, "/") + "_app"
	execAll(t, admin, `CREATE ROLE `+name+` LOGIN NOSUPERUSER PASSWORD 'app'`)
	t.Cleanup(func() { _, _ = admin.ExecContext(context.WithoutCancel(t.Context()), `DROP ROLE IF EXISTS `+name) })
	execAll(t, admin, `CREATE DATABASE `+name+` OWNER `+name)
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.WithoutCancel(t.Context()), `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`)
	})

	target.User, target.Path = url.UserPassword(name, "app"), "/"+name
	app := open(t, target.String())
	if _, err := migrations(t, app).Up(t.Context()); err != nil {
		t.Fatalf("migrate as the owner: %v", err)
	}
	var installed bool
	if err := app.QueryRowContext(t.Context(),
		`SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_trgm')
		 AND NOT (SELECT rolsuper FROM pg_roles WHERE rolname = current_user)`).Scan(&installed); err != nil {
		t.Fatal(err)
	}
	if !installed {
		t.Error("want pg_trgm created by a role that is no superuser")
	}
}
