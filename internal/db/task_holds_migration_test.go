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

// TestTaskHoldsMigration adds the holds to filled tables and takes them away
// again, with the rows that only exist above the migration.
func TestTaskHoldsMigration(t *testing.T) {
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
	const before, version = 20261223191348, 20261223203647
	if _, err := provider.UpTo(t.Context(), before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	exec(`
		INSERT INTO workflows (name) VALUES ('flow');
		INSERT INTO projects (name, repository_url, workflow_id)
		SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow';
		INSERT INTO tasks (project_id, title, state, attention_reason, attention_audience, created_by)
		SELECT id, 'failed', 'needs_attention', 'run_failed', 'orchestrator', 'agent' FROM projects;
		INSERT INTO runners (name, token_hash, not_ready_cause, not_ready_reason, not_ready_since, not_ready_repository_url)
		VALUES ('broken', sha256('a'), 'login', 'x', now(), 'https://github.com/example/shop'), ('fine', sha256('b'), NULL, NULL, NULL, NULL);`)

	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	if got := value(`SELECT string_agg(concat_ws(':', name, not_ready_audience), ',' ORDER BY name) FROM runners`); got != "broken:person,fine" {
		t.Errorf("runners = %q", got)
	}
	exec(`
		INSERT INTO task_holds (task_id, reason, by_orchestrator) SELECT id, 'Later.', true FROM tasks;
		UPDATE tasks SET attention_audience = 'person', person_reason = 'no_reaction', no_reaction_since = now();
		INSERT INTO notifications (kind, reason, title, audience, orchestrator)
		VALUES ('needs_person', 'orchestrator_not_reacting', '', 'person', '{"cause":"no_call"}');`)

	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if got := value(`SELECT concat_ws(' ', (SELECT count(*) FROM notifications), (SELECT count(*) FROM tasks WHERE person_reason IS NULL),
		to_regclass('task_holds') IS NULL)`); got != "0 1 t" {
		t.Errorf("after down = %q", got)
	}
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}
