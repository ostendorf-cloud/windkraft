// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"os"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestOpinionRunnerPausedMigration checks that a job can be left out for a
// paused runner and that the migration goes down with such a job.
func TestOpinionRunnerPausedMigration(t *testing.T) {
	t.Parallel()
	const before, version = 20261223191837, 20261224005655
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
	if _, err := provider.UpTo(ctx, version); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	for _, q := range []string{
		`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES (uuidv7(), 1, 'octocat', 'https://example.com/a.png', now(), now())`,
		`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"plan"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows`,
		`INSERT INTO tasks (project_id, title, state, created_by, created_by_user_id) SELECT p.id, 't', 'new', 'user', u.id FROM projects p, users u`,
		`INSERT INTO opinion_rounds (task_id, requested_by_user_id, subject) SELECT t.id, u.id, 's' FROM tasks t, users u`,
		`INSERT INTO opinion_jobs (round_id, kind, number, state, left_out) SELECT id, 'opinion', 1, 'left_out', 'runner_paused' FROM opinion_rounds`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := provider.DownTo(ctx, before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	var reason string
	if err := conn.QueryRowContext(ctx, `SELECT left_out FROM opinion_jobs`).Scan(&reason); err != nil || reason != "no_runner" {
		t.Errorf("the reason after down = %q, %v", reason, err)
	}
	if _, err := conn.ExecContext(ctx, `UPDATE opinion_jobs SET left_out = 'runner_paused'`); err == nil {
		t.Error("the old check took runner_paused")
	}
	if _, err := provider.UpTo(ctx, version); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}
