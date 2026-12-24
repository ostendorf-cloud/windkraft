// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"os"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestOpinionLeftOutMigration checks the new reason, and that the migration goes down with a row
// of it and up again.
func TestOpinionLeftOutMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	conn, err := sql.Open("pgx", dbtest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	const version, before = 20261224145352, 20261224104514
	up := func() {
		t.Helper()
		if _, err := provider.UpTo(ctx, version); err != nil {
			t.Fatalf("migrate up: %v", err)
		}
	}
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	up()
	exec(`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES (uuidv7(), 1, 'octocat', 'https://example.com/a.png', now(), now())`)
	exec(`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"plan"}]}')`)
	exec(`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows`)
	exec(`INSERT INTO tasks (project_id, title, state, created_by, created_by_user_id) SELECT p.id, 't', 'new', 'user', u.id FROM projects p, users u`)
	exec(`INSERT INTO opinion_rounds (task_id, requested_by_user_id, subject) SELECT t.id, u.id, 's' FROM tasks t, users u`)
	exec(`INSERT INTO opinion_jobs (round_id, kind, number, state, left_out) SELECT id, 'opinion', 1, 'left_out', 'repository_not_allowed' FROM opinion_rounds`)

	if _, err := provider.DownTo(ctx, before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	var reason string
	if err := conn.QueryRowContext(ctx, `SELECT left_out FROM opinion_jobs`).Scan(&reason); err != nil || reason != "no_account" {
		t.Errorf("after down: %q, %v", reason, err)
	}
	if _, err := conn.ExecContext(ctx, `UPDATE opinion_jobs SET left_out = 'repository_not_allowed'`); err == nil {
		t.Error("the old schema took the new reason")
	}
	up()
}
