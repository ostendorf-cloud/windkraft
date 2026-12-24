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

// TestOneConversationMigration ends the sorting of the messages that are stored
// up and down.
func TestOneConversationMigration(t *testing.T) {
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
	const before, version = 20261224005655, 20261224030928
	if _, err := provider.UpTo(t.Context(), before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	if _, err := conn.ExecContext(t.Context(), `
		INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES (uuidv7(), 1, 'tester', '', now(), now());
		INSERT INTO messages (body, created_by_user_id, state, action)
		SELECT v.body, u.id, v.state, v.action FROM users u,
		  (VALUES ('a', 'pending', NULL), ('b', 'running', NULL), ('d', 'failed', NULL)) v (body, state, action);`); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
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
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}
