// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// The documents of the workflows stay on the way up. The way down writes the
// newest revision with its run settings back into them.
func TestWorkflowRevisionsMigrationKeepsTheDocuments(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	read := func(q string) string {
		t.Helper()
		var s string
		if err := conn.QueryRowContext(t.Context(), q).Scan(&s); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return s
	}
	upTo(t, provider, 78)
	execAll(t, conn, `INSERT INTO workflows (name, document) VALUES ('w', '{"shape":3,"rules":"r","steps":[{"key":"a","type":"agent","agent":{"instruction":"old"}}]}')`)
	const documents = `SELECT string_agg(document::text, ',' ORDER BY name) FROM workflows`
	before := read(documents)
	upTo(t, provider, 79)
	if after := read(documents); after != before {
		t.Errorf("after up = %s, want %s", after, before)
	}

	// What the server writes at its start, for a workflow of a person and a
	// built-in one.
	execAll(t, conn, `INSERT INTO workflows (name, builtin) VALUES ('b', 'default')`)
	execAll(t, conn, `INSERT INTO workflow_revisions (workflow_id, number, document)
		SELECT id, 1, '{"shape":3,"rules":"r","steps":[{"key":"a","type":"agent","agent":{"instruction":"new"}},{"key":"q","type":"queue"}]}' FROM workflows WHERE name = 'w'`)
	execAll(t, conn, `INSERT INTO workflow_revisions (workflow_id, number, document)
		SELECT id, 1, '{"shape":3,"rules":"r","steps":[{"key":"a","type":"agent","agent":{"instruction":"release","timeout_seconds":7200}}]}' FROM workflows WHERE name = 'b'`)
	execAll(t, conn, `UPDATE workflows w SET revision_id = r.id, document = NULL, run_settings = '{"a":{"run":{"provider":"codex"},"timeout_seconds":900}}'
		FROM workflow_revisions r WHERE r.workflow_id = w.id`)

	if _, err := provider.DownTo(t.Context(), 78); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	for q, want := range map[string]string{
		`SELECT document #>> '{steps,0,agent,instruction}' FROM workflows WHERE name = 'w'`:     "new",
		`SELECT document #>> '{steps,0,agent,run,provider}' FROM workflows WHERE name = 'w'`:    "codex",
		`SELECT document #>> '{steps,0,agent,timeout_seconds}' FROM workflows WHERE name = 'w'`: "900",
		`SELECT document #>> '{steps,1,key}' FROM workflows WHERE name = 'w'`:                   "q",
		`SELECT document #>> '{release_timeouts,a}' FROM workflows WHERE name = 'b'`:            "7200",
		`SELECT document #>> '{steps,0,agent,timeout_seconds}' FROM workflows WHERE name = 'b'`: "900",
		`SELECT (document ? 'release_timeouts')::text FROM workflows WHERE name = 'w'`:          "false",
	} {
		if got := read(q); got != want {
			t.Errorf("%s = %q, want %q", q, got, want)
		}
	}
	upTo(t, provider, 79)
	if got := read(`SELECT count(*)::text FROM workflows WHERE revision_id IS NULL AND document IS NOT NULL`); got != "2" {
		t.Errorf("after up again, %s workflows wait for the server", got)
	}
}
