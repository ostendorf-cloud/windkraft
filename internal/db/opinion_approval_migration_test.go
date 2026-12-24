// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"os"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestOpinionApprovalRoundsMigration checks that a notification from before the
// upgrade is not held, and that the migration goes down with a round that
// started by itself.
func TestOpinionApprovalRoundsMigration(t *testing.T) {
	t.Parallel()
	const before, version = 20261224044738, 20261224054830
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
	exec := func(queries ...string) {
		t.Helper()
		for _, q := range queries {
			if _, err := conn.ExecContext(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	count := func(query string) int {
		t.Helper()
		var n int
		if err := conn.QueryRowContext(ctx, query).Scan(&n); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return n
	}
	if _, err := provider.UpTo(ctx, before); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	exec(
		`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES (uuidv7(), 1, 'octocat', 'https://example.com/a.png', now(), now())`,
		`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"plan"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows`,
		`INSERT INTO tasks (project_id, title, state, created_by, created_by_user_id) SELECT p.id, 't', 'new', 'user', u.id FROM projects p, users u`,
		`INSERT INTO notifications (kind, reason, task_id, project_id, task_number, title, created_at, audience)
			SELECT 'needs_person', 'human_step', id, project_id, number, title, now(), 'person' FROM tasks`,
	)
	if _, err := provider.UpTo(ctx, version); err != nil {
		t.Fatalf("migrate to %d: %v", version, err)
	}
	if n := count(`SELECT count(*) FROM notifications WHERE expanded_at IS NULL AND held_until IS NULL`); n != 1 {
		t.Errorf("%d open notifications without a hold, want 1", n)
	}
	exec(
		`INSERT INTO opinion_rounds (task_id, requested_by_user_id, subject, state) SELECT t.id, u.id, 'person', 'canceled' FROM tasks t, users u`,
		`INSERT INTO opinion_rounds (task_id, text_sha256, subject, state) SELECT id, 'x', 'approval', 'canceled' FROM tasks`,
		`INSERT INTO opinion_jobs (round_id, kind, number, state) SELECT id, 'opinion', 1, 'canceled' FROM opinion_rounds`,
		`INSERT INTO runners (name, token_hash) VALUES ('r', sha256('r'))`,
		`INSERT INTO sessions (opinion_job_id, step_key, step_name, runner_id, account, agent_type, model)
			SELECT j.id, 'opinion', 'Opinion', r.id, 'a', 'claude', '' FROM opinion_jobs j, runners r`,
		`INSERT INTO runs (session_id, attempt, state) SELECT id, 1, 'starting' FROM sessions`,
		`UPDATE opinion_jobs j SET run_id = r.id FROM runs r JOIN sessions s ON s.id = r.session_id WHERE s.opinion_job_id = j.id`,
	)
	if _, err := provider.DownTo(ctx, before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	// The round of the person stays, the one that started by itself is gone.
	if n := count(`SELECT count(*) FROM opinion_rounds WHERE state = 'canceled' AND subject = 'person'`); n != 1 {
		t.Errorf("%d rounds of a person, want 1", n)
	}
	for _, table := range []string{"opinion_rounds", "opinion_jobs", "sessions", "runs"} {
		if n := count(`SELECT count(*) FROM ` + table); n != 1 {
			t.Errorf("%d rows in %s, want 1", n, table)
		}
	}
	if _, err := provider.UpTo(ctx, version); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}
