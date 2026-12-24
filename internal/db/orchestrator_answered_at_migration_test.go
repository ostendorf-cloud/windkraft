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

// TestOrchestratorAnsweredAtMigration keeps the time of the first decision of
// the old entries where it is still known, up, down and up again.
func TestOrchestratorAnsweredAtMigration(t *testing.T) {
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
	exec := func(query string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	const before, version = 20261224145352, 20261224181016
	if _, err := provider.UpTo(t.Context(), before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	exec(`
		INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at)
		VALUES (uuidv7(), 1, 'someone', '', now(), now());
		INSERT INTO orchestrator_log (source, key, operation, request, dedupe, reason, state, decided_by, decided_at, created_at)
		SELECT 'external', 'tasks', v.name, '{}', '', 'why', v.state,
			CASE WHEN v.decided THEN (SELECT id FROM users) END,
			CASE WHEN v.decided THEN timestamptz '2026-01-02 12:00Z' END, '2026-01-01 00:00Z'
		FROM (VALUES ('accepted', 'done', true), ('declined', 'declined', true), ('failed', 'failed', true),
			('alone', 'done', false), ('open', 'proposed', false),
			('back_accepted', 'taken_back', true), ('back_alone', 'taken_back', true)) v(name, state, decided);
		INSERT INTO orchestrator_events (kind, entry_id, detail, dedupe, due_at, state, created_at)
		SELECT 'person_decided', l.id, e.detail, l.operation || e.at, now(), 'done', e.at::timestamptz
		FROM orchestrator_log l JOIN (VALUES
			('back_accepted', 'A person accepted the proposal of createTask.', '2026-01-01 06:00Z'),
			('back_accepted', 'A person took the action createTask back.', '2026-01-02 12:00Z'),
			('back_alone', 'A person took the action createTask back.', '2026-01-02 12:00Z')) e(name, detail, at)
			ON e.name = l.operation;`)
	check := func() {
		t.Helper()
		if _, err := provider.UpTo(t.Context(), version); err != nil {
			t.Fatalf("migrate up: %v", err)
		}
		var got string
		if err := conn.QueryRowContext(t.Context(), `SELECT string_agg(operation || '=' ||
			COALESCE(to_char(answered_at AT TIME ZONE 'UTC', 'DD HH24:MI'), '-'), ', ' ORDER BY operation)
			FROM orchestrator_log`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		want := "accepted=02 12:00, alone=-, back_accepted=01 06:00, back_alone=-, declined=02 12:00, failed=02 12:00, open=-"
		if got != want {
			t.Errorf("answered_at = %q, want %q", got, want)
		}
	}
	check()
	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	exec(`UPDATE orchestrator_log SET updated_at = now()`)
	check()
}
