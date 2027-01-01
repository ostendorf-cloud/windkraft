// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// The label of a runner goes. Capacities, runs and budgets stay as they are, and a capacity may
// then have no account.
func TestRunnerLabelMigrationKeepsAccountsAndRuns(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	upTo(t, provider, 72)
	execAll(t, conn,
		`INSERT INTO runners (name, account, token_hash) VALUES ('r', 'label', sha256('r'::bytea))`,
		`INSERT INTO provider_accounts (name, family) VALUES ('pro', 'openai')`,
		`INSERT INTO runner_capacities (runner_id, agent_type, slots, account) SELECT id, 'codex', 2, 'pro' FROM runners`,
		`INSERT INTO account_budgets (account, monthly_cost_micros) VALUES ('label', 5)`,
		`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"a"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows WHERE name = 'w'`,
		`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 't', 'new', 'agent' FROM projects`,
		`INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model)
			SELECT t.id, 'a', 'A', r.id, 'pro', 'codex', 'm' FROM tasks t, runners r`,
		`INSERT INTO runs (session_id, attempt, state, account) SELECT id, 1, 'running', 'pro' FROM sessions`,
	)
	read := func() string {
		t.Helper()
		var s string
		if err := conn.QueryRowContext(t.Context(), `SELECT concat_ws(' ',
			(SELECT string_agg(concat_ws(':', agent_type, slots, account), ',') FROM runner_capacities),
			(SELECT string_agg(account, ',') FROM runs),
			(SELECT string_agg(concat_ws(':', account, monthly_cost_micros), ',') FROM account_budgets),
			(SELECT string_agg(name, ',' ORDER BY name) FROM provider_accounts))`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := read()
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	if after := read(); after != before {
		t.Errorf("after = %q, want %q", after, before)
	}
	var name string
	if err := conn.QueryRowContext(t.Context(), `SELECT name FROM runners_public`).Scan(&name); err != nil || name != "r" {
		t.Errorf("view = %q, %v", name, err)
	}
	execAll(t, conn, `UPDATE runner_capacities SET account = NULL`)
}
