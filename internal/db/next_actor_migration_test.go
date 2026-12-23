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

// TestNextActorMigration renames the stored words of who acts next, up and
// down, and lets a proposal notify only above the migration.
func TestNextActorMigration(t *testing.T) {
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
	exec := func(query string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	value := func(query string) string {
		t.Helper()
		var got string
		if err := conn.QueryRowContext(t.Context(), query).Scan(&got); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return got
	}
	const version = 20261223191348
	if _, err := provider.UpTo(t.Context(), 106); err != nil {
		t.Fatalf("migrate to 106: %v", err)
	}
	exec(`
		INSERT INTO workflows (name) VALUES ('flow');
		INSERT INTO projects (name, repository_url, workflow_id)
		SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow';
		INSERT INTO tasks (project_id, title, state, attention_reason, attention_audience, escalation_reason, created_by)
		SELECT id, 'passed', 'needs_attention', 'run_failed', 'owner', 'Sign in.', 'agent' FROM projects;
		INSERT INTO tasks (project_id, title, state, attention_reason, attention_audience, created_by)
		SELECT id, 'failed', 'needs_attention', 'run_failed', 'operator', 'agent' FROM projects;
		INSERT INTO task_stays (task_id, state, audience, started_at)
		SELECT id, state, attention_audience, now() FROM tasks;
		INSERT INTO notifications (kind, reason, task_id, project_id, task_number, title, audience)
		SELECT 'needs_person', 'needs_attention', id, project_id, number, title, attention_audience FROM tasks;
		INSERT INTO comments (task_id, kind, code, body) SELECT id, 'system', 'escalated', 'Sign in.' FROM tasks WHERE title = 'passed';
		INSERT INTO orchestrator_log (source, key, operation, request, dedupe, reason, state)
		VALUES ('external', 'pass_on', 'escalateTask', '{}', '\x00', 'why', 'done');`)
	stored := `SELECT concat_ws(' ',
		(SELECT string_agg(attention_audience, ',' ORDER BY title) FROM tasks),
		(SELECT string_agg(audience, ',' ORDER BY audience) FROM task_stays),
		(SELECT string_agg(audience, ',' ORDER BY audience) FROM notifications),
		(SELECT code FROM comments), (SELECT operation FROM orchestrator_log))`

	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	if got, want := value(stored), "orchestrator,person orchestrator,person orchestrator,person passed_on passOnTask"; got != want {
		t.Errorf("after up = %q, want %q", got, want)
	}
	if got := value(`SELECT concat_ws('/', passed_on_reason, person_reason) FROM tasks WHERE title = 'passed'`); got != "Sign in./passed_on" {
		t.Errorf("passed on = %q", got)
	}
	// A proposal notifies, with a task or without.
	exec(`INSERT INTO notifications (kind, reason, title, audience) VALUES ('needs_person', 'proposal', '', 'person')`)

	if _, err := provider.DownTo(t.Context(), 106); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if got, want := value(stored), "operator,owner operator,owner operator,owner escalated escalateTask"; got != want {
		t.Errorf("after down = %q, want %q", got, want)
	}
	if got := value(`SELECT escalation_reason FROM tasks WHERE title = 'passed'`); got != "Sign in." {
		t.Errorf("reason after down = %q", got)
	}
}
