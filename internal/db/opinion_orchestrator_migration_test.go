// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"os"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestOpinionOrchestratorMigration checks that a round has exactly one origin
// and that the migration goes down with rounds of both and a canceled one, and
// up again.
func TestOpinionOrchestratorMigration(t *testing.T) {
	t.Parallel()
	const before, version = 20261224005655, 20261224021435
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
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES (uuidv7(), 1, 'octocat', 'https://example.com/a.png', now(), now())`)
	exec(`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"plan"}]}')`)
	exec(`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows`)
	exec(`INSERT INTO tasks (project_id, title, state, created_by, created_by_user_id) SELECT p.id, 't', 'new', 'user', u.id FROM projects p, users u`)
	exec(`INSERT INTO runners (name, token_hash) VALUES ('r', decode(repeat('ab', 32), 'hex'))`)
	// A canceled round of a person and a finished one of the orchestrator with a run.
	exec(`INSERT INTO opinion_rounds (task_id, requested_by_user_id, subject, state) SELECT t.id, u.id, 'person', 'canceled' FROM tasks t, users u`)
	exec(`INSERT INTO opinion_rounds (task_id, by_orchestrator, subject, state) SELECT id, true, 'orchestrator', 'done' FROM tasks`)
	exec(`INSERT INTO opinion_jobs (round_id, kind, number, state) SELECT id, 'opinion', 1, 'canceled' FROM opinion_rounds`)
	exec(`INSERT INTO sessions (opinion_job_id, step_key, step_name, runner_id, account, agent_type, model)
		SELECT j.id, 'opinion', 'Opinion', r.id, 'personal', 'claude', '' FROM opinion_jobs j, runners r`)
	exec(`INSERT INTO runs (session_id, attempt, state, ended_at) SELECT id, 1, 'stopped', now() FROM sessions`)
	exec(`UPDATE opinion_jobs j SET run_id = r.id FROM runs r JOIN sessions s ON s.id = r.session_id WHERE s.opinion_job_id = j.id`)

	// Each run caught a secret, which points at it.
	exec(`INSERT INTO caught_secrets (source, name, runner_id, run_id, caught_at)
		SELECT 'pattern', o.subject, s.runner_id, r.id, now() FROM runs r JOIN sessions s ON s.id = r.session_id
		JOIN opinion_jobs j ON j.id = s.opinion_job_id JOIN opinion_rounds o ON o.id = j.round_id`)

	for name, q := range map[string]string{
		"both origins": `INSERT INTO opinion_rounds (task_id, requested_by_user_id, by_orchestrator, subject, state)
			SELECT t.id, u.id, true, 's', 'done' FROM tasks t, users u`,
		"no origin": `INSERT INTO opinion_rounds (task_id, subject, state) SELECT id, 's', 'done' FROM tasks`,
	} {
		if _, err := conn.ExecContext(ctx, q); err == nil {
			t.Errorf("%s: the database took the round", name)
		}
	}

	if _, err := provider.DownTo(ctx, before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	var got string
	if err := conn.QueryRowContext(ctx, `SELECT string_agg(o.subject || ' ' || o.state || ' ' || j.state, ',') ||
		' ' || (SELECT count(*) FROM sessions) || ' ' || (SELECT count(*) FROM runs) || ' ' ||
		(SELECT string_agg(name, ',') FROM caught_secrets)
		FROM opinion_rounds o JOIN opinion_jobs j ON j.round_id = o.id`).Scan(&got); err != nil || got != "person failed failed 1 1 person" {
		t.Errorf("after down = %q, %v", got, err)
	}
	if _, err := provider.UpTo(ctx, version); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}
