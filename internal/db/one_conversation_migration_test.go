// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestOneConversationMigration ends the sorting of the messages that are stored
// up and down.
func TestOneConversationMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	const before, version = 20261224005655, 20261224030928
	upTo(t, provider, before)
	execAll(t, conn, `
		INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES (uuidv7(), 1, 'tester', '', now(), now());
		INSERT INTO messages (body, created_by_user_id, state, action)
		SELECT v.body, u.id, v.state, v.action FROM users u,
		  (VALUES ('a', 'pending', NULL), ('b', 'running', NULL), ('d', 'failed', NULL)) v (body, state, action);`)
	upTo(t, provider, version)
	var got string
	if err := conn.QueryRowContext(t.Context(), `SELECT string_agg(body || ':' || state, ',' ORDER BY body) FROM messages`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "a:failed,b:failed,d:failed"; got != want {
		t.Errorf("messages = %s, want %s", got, want)
	}
	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	upTo(t, provider, version)
}
