// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestSourceOwnerMigration seeds sources and items of two states before the
// sources have an owner. All stay, and all go to the person who signed in first.
func TestSourceOwnerMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	const before, after = 20261225194339, 20261226132119
	upTo(t, provider, before)
	execAll(t, conn,
		// The second to sign in has the lower ID and name, so only the time decides.
		`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES
		 ('00000000-0000-7000-8000-000000000001', 2, 'aaron', '', now() - interval '1 day', now()),
		 ('00000000-0000-7000-8000-000000000002', 1, 'zora', '', now() - interval '2 days', now())`,
		`INSERT INTO workflows (name) VALUES ('flow')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow'`,
		`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 't', 'canceled', 'source' FROM projects`,
		`INSERT INTO sources (kind, name, external_key, project_id, enabled) SELECT 'github', 'on', 'example/shop', id, true FROM projects`,
		`INSERT INTO sources (kind, name, external_key, project_id, enabled) SELECT 'linear', 'off', 'team-1', id, false FROM projects`,
		`INSERT INTO incoming_items (source_id, kind, external_id, number_label, url, title, state, task_id)
		 SELECT s.id, s.kind, v.state, '#1', 'u', 't', v.state, CASE WHEN v.state = 'started' THEN t.id END
		 FROM sources s, tasks t, (VALUES ('waiting'), ('started'), ('ignored')) AS v(state) WHERE s.name = 'on'`,
	)
	upTo(t, provider, after)
	for query, want := range map[string]string{
		`SELECT string_agg(s.name || ' ' || u.github_login, ', ' ORDER BY s.name) FROM sources s JOIN users u ON u.id = s.owner_user_id`:          "off zora, on zora",
		`SELECT string_agg(i.state || ' ' || u.github_login, ', ' ORDER BY i.state) FROM incoming_items i JOIN users u ON u.id = i.owner_user_id`: "ignored zora, started zora, waiting zora",
	} {
		var got string
		if err := conn.QueryRowContext(t.Context(), query).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s = %q, want %q", query, got, want)
		}
	}
	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}

// An empty database has no user to give anything to, and migrates all the same.
func TestSourceOwnerMigrationOnAnEmptyDatabase(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.NewMigrated(t))
	var n int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(owner_user_id) FROM sources`).Scan(&n); err != nil || n != 0 {
		t.Errorf("sources = %d, %v", n, err)
	}
}
