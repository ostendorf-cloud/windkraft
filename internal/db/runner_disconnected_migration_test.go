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

// TestRunnerDisconnectedMigration adds the report of a runner that is not
// connected to filled tables and takes it away again, with the rows that only
// exist above the migration.
func TestRunnerDisconnectedMigration(t *testing.T) {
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
	value := func(query string) string {
		t.Helper()
		var got string
		if err := conn.QueryRowContext(t.Context(), query).Scan(&got); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return got
	}
	const before, version = 20261224234618, 20261225023912
	if _, err := provider.UpTo(t.Context(), before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	exec(`
		INSERT INTO runners (name, token_hash) VALUES ('box', sha256('a'));
		INSERT INTO notifications (kind, reason, runner_id, title, audience)
		SELECT 'runner_not_ready', 'login', id, name, 'person' FROM runners;
		INSERT INTO notifications (kind, title, audience) VALUES ('usage_review', 'Usage review', 'person');`)
	const kinds = `SELECT string_agg(kind, ',' ORDER BY kind) FROM notifications`

	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	exec(`
		UPDATE runners SET disconnected_since = now(), disconnected_reported_at = now(), disconnected_audience = 'person';
		INSERT INTO notifications (kind, runner_id, title, audience, since)
		SELECT 'runner_disconnected', id, name, 'person', now() FROM runners;
		INSERT INTO notifications (kind, title, audience) VALUES ('usage_review', 'Usage review', 'person');`)
	if got := value(kinds); got != "runner_disconnected,runner_not_ready,usage_review,usage_review" {
		t.Errorf("notifications after up = %q", got)
	}
	if _, err := conn.ExecContext(t.Context(), `INSERT INTO notifications (kind, title, audience)
		VALUES ('runner_disconnected', 'x', 'person')`); err == nil {
		t.Error("a message about a runner without a runner was stored")
	}

	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if got := value(kinds); got != "runner_not_ready,usage_review,usage_review" {
		t.Errorf("notifications after down = %q", got)
	}
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}
