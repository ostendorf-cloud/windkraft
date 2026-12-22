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

// TestStayAudienceMigration gives the open stays of person steps the audience
// of their task and leaves the closed ones empty, up and down.
func TestStayAudienceMigration(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 82); err != nil {
		t.Fatalf("migrate to 82: %v", err)
	}
	if _, err := conn.ExecContext(t.Context(), `
		INSERT INTO workflows (name) VALUES ('flow');
		INSERT INTO projects (name, repository_url, workflow_id)
		SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow';
		INSERT INTO tasks (project_id, title, state, step_key, step_status, attention_audience, created_by)
		SELECT id, 't', 'active', 'plan_approval', 'waiting_for_person', 'owner', 'agent' FROM projects;
		INSERT INTO task_stays (task_id, state, step_key, step_status, started_at, ended_at)
		SELECT id, 'active', 'plan_approval', 'waiting_for_person', now() - interval '2 hours', now() - interval '1 hour' FROM tasks;
		INSERT INTO task_stays (task_id, state, step_key, step_status, started_at)
		SELECT id, 'active', 'plan_approval', 'waiting_for_person', now() - interval '1 hour' FROM tasks;`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	audiences := func() string {
		t.Helper()
		var got string
		if err := conn.QueryRowContext(t.Context(),
			`SELECT string_agg(audience, ',' ORDER BY started_at) FROM task_stays`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if _, err := provider.UpTo(t.Context(), 83); err != nil {
		t.Fatalf("migrate to 83: %v", err)
	}
	if got := audiences(); got != ",owner" {
		t.Errorf("audiences = %q, want %q", got, ",owner")
	}
	if _, err := provider.DownTo(t.Context(), 82); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if got := audiences(); got != "," {
		t.Errorf("audiences after down = %q", got)
	}
}
