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

func TestAttentionMigration(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 60); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"triage","skip_for_user_tasks":true},{"key":"plan"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows WHERE name = 'w'`,
		`INSERT INTO tasks (project_id, title, state, attention_reason, created_by)
		 SELECT id, reason, 'needs_attention', reason, 'agent' FROM projects CROSS JOIN unnest(ARRAY['limit_reached','run_failed']) reason WHERE name = 'p'`,
		`INSERT INTO tasks (project_id, title, state, step_key, step_status, created_by)
		 SELECT id, step, 'active', step, 'waiting_for_person', 'agent' FROM projects CROSS JOIN unnest(ARRAY['triage','plan']) step WHERE name = 'p'`,
		`INSERT INTO human_requests (task_id, step_key, kind, outcomes)
		 SELECT id, step_key, 'approval', ARRAY['approve','reject'] FROM tasks WHERE state = 'active'`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	for title, want := range map[string]string{"limit_reached": "person", "run_failed": "orchestrator", "triage": "orchestrator", "plan": "person"} {
		var got string
		if err := conn.QueryRowContext(t.Context(), "SELECT attention_audience FROM tasks WHERE title = $1", title).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s audience = %s, want %s", title, got, want)
		}
	}
}
