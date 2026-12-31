// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestTaskHoldsMigration adds the holds to filled tables and takes them away
// again, with the rows that only exist above the migration.
func TestTaskHoldsMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	value := func(query string) string {
		t.Helper()
		var got string
		if err := conn.QueryRowContext(t.Context(), query).Scan(&got); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return got
	}
	const before, version = 20261223191348, 20261223203647
	upTo(t, provider, before)
	execAll(t, conn, `
		INSERT INTO workflows (name) VALUES ('flow');
		INSERT INTO projects (name, repository_url, workflow_id)
		SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow';
		INSERT INTO tasks (project_id, title, state, attention_reason, attention_audience, created_by)
		SELECT id, 'failed', 'needs_attention', 'run_failed', 'orchestrator', 'agent' FROM projects;
		INSERT INTO runners (name, token_hash, not_ready_cause, not_ready_reason, not_ready_since, not_ready_repository_url)
		VALUES ('broken', sha256('a'), 'login', 'x', now(), 'https://github.com/example/shop'), ('fine', sha256('b'), NULL, NULL, NULL, NULL);`)

	upTo(t, provider, version)
	if got := value(`SELECT string_agg(concat_ws(':', name, not_ready_audience), ',' ORDER BY name) FROM runners`); got != "broken:person,fine" {
		t.Errorf("runners = %q", got)
	}
	execAll(t, conn, `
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
	upTo(t, provider, version)
}
