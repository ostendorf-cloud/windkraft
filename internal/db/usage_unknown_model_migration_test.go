// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"os"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestUsageUnknownModelMigration checks that a request without a model can be
// stored and that the migration goes down with such a request.
func TestUsageUnknownModelMigration(t *testing.T) {
	t.Parallel()
	const before, version = 20261224234618, 20261225020706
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
	const insert = `INSERT INTO usage_events (run_id, request_id, model, input_tokens, output_tokens, cache_read_tokens, cache_creation_tokens, occurred_at)
		SELECT id, $1, $2, 1, 1, 0, 0, now() FROM runs`
	for _, q := range []string{
		`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"plan"}]}')`,
		`INSERT INTO runners (name, enabled, token_hash) VALUES ('r', true, sha256('x'::bytea))`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows`,
		`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 't', 'new', 'agent' FROM projects`,
		`INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model) SELECT t.id, 'plan', 'Plan', r.id, 'p', 'codex', '' FROM tasks t, runners r`,
		`INSERT INTO runs (session_id, attempt, state) SELECT id, 1, 'running' FROM sessions`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for id, model := range map[string]string{"named": "m", "unnamed": ""} {
		if _, err := conn.ExecContext(ctx, insert, id, model); err != nil {
			t.Fatalf("insert the request %s: %v", id, err)
		}
	}
	if _, err := provider.DownTo(ctx, before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	var left string
	if err := conn.QueryRowContext(ctx, `SELECT string_agg(request_id, ',') FROM usage_events`).Scan(&left); err != nil || left != "named" {
		t.Errorf("the requests after down = %q, %v", left, err)
	}
	if _, err := conn.ExecContext(ctx, insert, "again", ""); err == nil {
		t.Error("the old check took an empty model")
	}
	if _, err := provider.UpTo(ctx, version); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
	if _, err := conn.ExecContext(ctx, insert, "again", ""); err != nil {
		t.Errorf("insert after up again: %v", err)
	}
}
