// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestUsageReviewsMigration keeps the owner of an old session up and down, and
// leaves no run without a session behind a removed review.
func TestUsageReviewsMigration(t *testing.T) {
	t.Parallel()
	const before, after = 20261224145352, 20261224181523
	conn, err := sql.Open("pgx", dbtest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), query); err != nil {
			t.Fatalf("exec: %v", err)
		}
	}
	count := func(query string) int {
		t.Helper()
		var n int
		if err := conn.QueryRowContext(t.Context(), query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if _, err := provider.UpTo(t.Context(), before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	exec(`
		INSERT INTO workflows (name) VALUES ('flow');
		INSERT INTO projects (name, repository_url, workflow_id)
		SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow';
		INSERT INTO tasks (project_id, title, state, step_key, step_status, created_by)
		SELECT id, 't', 'active', 'build', 'waiting', 'agent' FROM projects;
		INSERT INTO runners (name, token_hash) VALUES ('r1', sha256('r1'));
		INSERT INTO sessions (task_id, step_key, step_name, runner_id, agent_type, model, ended)
		SELECT t.id, 'build', 'Build', r.id, 'claude', 'opus', true FROM tasks t, runners r;
		INSERT INTO runs (session_id, attempt, state, ended_at) SELECT id, 1, 'succeeded', now() FROM sessions;`)
	if _, err := provider.UpTo(t.Context(), after); err != nil {
		t.Fatalf("migrate to %d: %v", after, err)
	}
	exec(`
		INSERT INTO usage_reviews (scheduled_for, range_start, range_end) VALUES (now(), now() - interval '7 days', now());
		INSERT INTO sessions (usage_review_id, step_key, step_name, runner_id, agent_type, model, ended)
		SELECT u.id, 'usage_review', 'Usage review', r.id, 'claude', 'opus', true FROM usage_reviews u, runners r;
		INSERT INTO runs (session_id, attempt, state, ended_at)
		SELECT id, 1, 'succeeded', now() FROM sessions WHERE usage_review_id IS NOT NULL;
		UPDATE usage_reviews SET run_id = (SELECT r.id FROM runs r JOIN sessions s ON s.id = r.session_id WHERE s.usage_review_id IS NOT NULL);`)
	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if got := count(`SELECT count(*) FROM sessions WHERE task_id IS NOT NULL`); got != 1 {
		t.Errorf("sessions of tasks = %d", got)
	}
	if got := count(`SELECT count(*) FROM sessions`); got != 1 {
		t.Errorf("sessions = %d", got)
	}
	if got := count(`SELECT count(*) FROM runs`); got != 1 {
		t.Errorf("runs = %d", got)
	}
	if _, err := provider.UpTo(t.Context(), after); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}
