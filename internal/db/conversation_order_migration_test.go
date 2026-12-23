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

// Messages, turns and rounds from before the upgrade have no place in the
// write order. New messages and turns get rising numbers.
func TestConversationOrderMigration(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 106); err != nil {
		t.Fatalf("migrate to 106: %v", err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const message = `INSERT INTO initiative_messages (initiative_id, body, created_by_user_id)
		SELECT id, 'm', created_by_user_id FROM initiatives`
	const turn = `INSERT INTO initiative_turns (initiative_id, trigger, state)
		SELECT id, 'message', 'succeeded' FROM initiatives`
	exec(`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at)
		VALUES (uuidv7(), 1, 'u', 'https://example.com/a.png', now(), now())`)
	exec(`INSERT INTO initiatives (title, idea, state, created_by_user_id) SELECT 't', 'i', 'asking', id FROM users`)
	exec(`INSERT INTO initiative_rounds (initiative_id, number) SELECT id, 1 FROM initiatives`)
	exec(message)
	exec(turn)

	up := func() {
		t.Helper()
		if _, err := provider.UpTo(t.Context(), 20261223191837); err != nil {
			t.Fatalf("migrate up: %v", err)
		}
	}
	up()
	var messageOrder, turnOrder, turnInput, roundInput int64
	if err := conn.QueryRowContext(t.Context(), `SELECT m.write_order, t.write_order, t.input_order, r.input_order
		FROM initiative_messages m, initiative_turns t, initiative_rounds r`).Scan(&messageOrder, &turnOrder, &turnInput, &roundInput); err != nil {
		t.Fatal(err)
	}
	if messageOrder != 0 || turnOrder != 0 || turnInput != 0 || roundInput != 0 {
		t.Errorf("old rows have the orders %d, %d, %d, %d, want 0", messageOrder, turnOrder, turnInput, roundInput)
	}

	var last int64
	for _, insert := range []string{message, turn, message, turn} {
		var n int64
		if err := conn.QueryRowContext(t.Context(), insert+` RETURNING write_order`).Scan(&n); err != nil {
			t.Fatalf("%s: %v", insert, err)
		}
		if n <= last {
			t.Errorf("write_order %d after %d", n, last)
		}
		last = n
	}

	if _, err := provider.DownTo(t.Context(), 106); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	up()
}
