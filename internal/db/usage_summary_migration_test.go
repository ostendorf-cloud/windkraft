// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

func TestUsageSummaryMigration(t *testing.T) {
	t.Parallel()
	const before, after = 20261229011454, 20261229221913
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	one := func(query string) bool {
		t.Helper()
		var ok bool
		if err := conn.QueryRowContext(t.Context(), query).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	upTo(t, provider, before)
	execAll(t, conn, `
		INSERT INTO workflows (name) VALUES ('flow');
		INSERT INTO projects (name, repository_url, workflow_id)
		SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow';
		INSERT INTO tasks (project_id, title, state, step_key, step_status, created_by)
		SELECT id, 't', 'active', 'build', 'waiting', 'agent' FROM projects;
		INSERT INTO runners (name, token_hash) VALUES ('r1', sha256('r1'));
		INSERT INTO sessions (task_id, step_key, step_name, runner_id, agent_type, model, ended)
		SELECT t.id, 'build', 'Build', r.id, 'claude', 'opus', true FROM tasks t, runners r;
		INSERT INTO runs (session_id, attempt, state, ended_at) SELECT id, 1, 'succeeded', now() FROM sessions;
UPDATE runs SET brief_bytes = 12;
INSERT INTO checks(task_id,runner_id,step_key,action,state,timeout_seconds,outcome,finished_at)
SELECT t.id,r.id,'merge','wait_for_merge','finished',60,'ok',now() FROM tasks t,runners r;`)
	upTo(t, provider, after)

	if !one(`SELECT reading_stats IS NULL AND brief_bytes=12 FROM runs`) || !one(`SELECT merge_url_without_lines IS NULL FROM checks`) {
		t.Fatal("old data changed")
	}
	for _, q := range []string{
		`UPDATE runs SET reading_stats='[]'`,
		`UPDATE checks SET merge_url_without_lines=' '`,
		`UPDATE checks SET merge_url_without_lines='u', outcome=NULL`,
		`UPDATE checks SET merge_url_without_lines='u',merged_pull_request_url='u',lines_added=1,lines_removed=2`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err == nil {
			t.Errorf("accepted %s", q)
		}
	}
	execAll(t, conn, `UPDATE checks SET merge_url_without_lines='u'; UPDATE runs SET reading_stats='{}'`)
	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatal(err)
	}
	upTo(t, provider, after)
	if !one(`SELECT reading_stats IS NULL AND brief_bytes=12 FROM runs`) || !one(`SELECT merge_url_without_lines IS NULL FROM checks`) {
		t.Fatal("existing data changed across downgrade")
	}
}
