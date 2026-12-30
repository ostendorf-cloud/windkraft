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

func TestUsageSummaryMigration(t *testing.T) {
	t.Parallel()
	const before, after = 20261229011454, 20261229221913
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
	one := func(query string) bool {
		t.Helper()
		var ok bool
		if err := conn.QueryRowContext(t.Context(), query).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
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
		INSERT INTO runs (session_id, attempt, state, ended_at) SELECT id, 1, 'succeeded', now() FROM sessions;
UPDATE runs SET brief_bytes = 12;
INSERT INTO checks(task_id,runner_id,step_key,action,state,timeout_seconds,outcome,finished_at)
SELECT t.id,r.id,'merge','wait_for_merge','finished',60,'ok',now() FROM tasks t,runners r;`)
	if _, err := provider.UpTo(t.Context(), after); err != nil {
		t.Fatalf("migrate to %d: %v", after, err)
	}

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
	exec(`UPDATE checks SET merge_url_without_lines='u'; UPDATE runs SET reading_stats='{}'`)
	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), after); err != nil {
		t.Fatal(err)
	}
	if !one(`SELECT reading_stats IS NULL AND brief_bytes=12 FROM runs`) || !one(`SELECT merge_url_without_lines IS NULL FROM checks`) {
		t.Fatal("existing data changed across downgrade")
	}
}
