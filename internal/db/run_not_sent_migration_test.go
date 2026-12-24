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

// The runs that were never sent before the upgrade are marked, and no other lost run.
func TestRunNotSentMigration(t *testing.T) {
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
	const version, before = 20261224195351, 20261224145352
	if _, err := provider.UpTo(t.Context(), before); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"plan"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows WHERE name = 'w'`,
		`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 't', 'new', 'agent' FROM projects`,
		`INSERT INTO runners (name, token_hash) VALUES ('r', sha256('r'::bytea))`,
		`INSERT INTO sessions (task_id, step_key, step_name, agent_type, model, runner_id) SELECT tasks.id, 'plan', 'Plan', 'claude', 'm', runners.id FROM tasks, runners`,
		`INSERT INTO runs (session_id, attempt, state, failure_detail, ended_at)
		 SELECT id, 1, 'lost', 'The start frame could not be sent.', now() FROM sessions
		 UNION ALL SELECT id, 2, 'lost', 'The runner did not start the run in time.', now() FROM sessions`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatal(err)
	}
	var marked string
	if err := conn.QueryRowContext(t.Context(), `SELECT string_agg(attempt::text, ',') FROM runs WHERE not_sent`).Scan(&marked); err != nil || marked != "1" {
		t.Errorf("marked attempts = %q, %v, want 1", marked, err)
	}
}
