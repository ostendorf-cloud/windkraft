// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"os"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestOpinionsMigration checks that a session has exactly one of four owners,
// that a task runs one round at a time and that the migration goes down with
// data and up again.
func TestOpinionsMigration(t *testing.T) {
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
	if _, err := provider.UpTo(ctx, 102); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	for _, q := range []string{
		`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES (uuidv7(), 1, 'octocat', 'https://example.com/a.png', now(), now())`,
		`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"plan"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows`,
		`INSERT INTO tasks (project_id, title, state, created_by, created_by_user_id) SELECT p.id, 't', 'new', 'user', u.id FROM projects p, users u`,
		`INSERT INTO initiatives (title, idea, state, created_by_user_id) SELECT 'i', 'idea', 'asking', id FROM users`,
		`INSERT INTO messages (body, created_by_user_id) SELECT 'm', id FROM users`,
		`INSERT INTO runners (name, token_hash) VALUES ('r', decode(repeat('ab', 32), 'hex'))`,
		`INSERT INTO opinion_rounds (task_id, requested_by_user_id, subject) SELECT t.id, u.id, 's' FROM tasks t, users u`,
		`INSERT INTO opinion_jobs (round_id, kind, number) SELECT id, 'opinion', 1 FROM opinion_rounds`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO opinion_rounds (task_id, requested_by_user_id, subject) SELECT t.id, u.id, 's' FROM tasks t, users u`); err == nil {
		t.Error("a second running round of one task was accepted")
	}
	// Each flag says whether the session names that owner.
	insert := func(task, initiative, message, job bool) error {
		_, err := conn.ExecContext(ctx, `INSERT INTO sessions (task_id, initiative_id, message_id, opinion_job_id, step_key, step_name, runner_id, account, agent_type, model)
			SELECT CASE WHEN $1 THEN (SELECT id FROM tasks) END, CASE WHEN $2 THEN (SELECT id FROM initiatives) END,
				CASE WHEN $3 THEN (SELECT id FROM messages) END, CASE WHEN $4 THEN (SELECT id FROM opinion_jobs) END,
				'k', 'K', r.id, 'personal', 'claude', '' FROM runners r`, task, initiative, message, job)
		return err
	}
	if err := insert(false, false, false, true); err != nil {
		t.Errorf("a job alone: %v", err)
	}
	if err := insert(false, false, false, true); err == nil {
		t.Error("two alive sessions of one job and step were accepted")
	}
	for name, o := range map[string][4]bool{
		"no owner":              {false, false, false, false},
		"a task and a job":      {true, false, false, true},
		"an initiative and job": {false, true, false, true},
		"a message and a job":   {false, false, true, true},
		"all four":              {true, true, true, true},
	} {
		if err := insert(o[0], o[1], o[2], o[3]); err == nil {
			t.Errorf("%s: the database took a session with the wrong owners", name)
		}
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO runs (session_id, attempt, state) SELECT id, 1, 'running' FROM sessions`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `UPDATE opinion_jobs SET run_id = (SELECT id FROM runs)`); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 101); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if _, err := provider.UpTo(ctx, 102); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}
