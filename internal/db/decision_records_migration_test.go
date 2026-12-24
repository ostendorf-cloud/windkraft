// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

func TestDecisionRecordsMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	const version = 20261224182440
	for _, source := range provider.ListSources() {
		if source.Version < version {
			if _, err := provider.ApplyVersion(t.Context(), source.Version, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	execAll(t, conn, `UPDATE settings SET independent_family = true`)
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	var unset, kept bool
	if err := conn.QueryRowContext(t.Context(), `SELECT decisions_project_id IS NULL, independent_family FROM settings`).Scan(&unset, &kept); err != nil {
		t.Fatal(err)
	}
	if !unset || !kept {
		t.Errorf("settings after the migration: unset %t, kept %t", unset, kept)
	}
	execAll(t, conn,
		`INSERT INTO repository_indexes (repository_key, repository_url, commit_sha, indexed_at) VALUES ('o__r', 'https://github.com/o/r', repeat('a', 40), now())`,
		`INSERT INTO decision_records (repository_key, path, number, title, status, body) VALUES ('o__r', 'decisions/0001-a.md', 1, 'Zebra crossing', 'accepted', 'text')`,
	)
	var found int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM decision_records WHERE search @@ websearch_to_tsquery('simple', 'zebra')`).Scan(&found); err != nil {
		t.Fatal(err)
	}
	if found != 1 {
		t.Errorf("found %d records", found)
	}
}
