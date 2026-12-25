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

// TestOrchestratorLogTargetsMigration keeps the entries of before as they are:
// they name no project and no runner, up, down and up again.
func TestOrchestratorLogTargetsMigration(t *testing.T) {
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
	const before, version = 20261225143213, 20261225170845
	if _, err := provider.UpTo(t.Context(), before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	if _, err := conn.ExecContext(t.Context(), `INSERT INTO orchestrator_log (source, key, operation, request, dedupe, reason, state)
		VALUES ('external', 'tasks', 'createTask', '{"title":"x"}', '', 'why', 'done')`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := provider.UpTo(t.Context(), version); err != nil {
			t.Fatalf("migrate up: %v", err)
		}
		var kept bool
		if err := conn.QueryRowContext(t.Context(), `SELECT bool_and(operation = 'createTask' AND request = '{"title":"x"}'
			AND reason = 'why' AND project_id IS NULL AND runner_id IS NULL) FROM orchestrator_log`).Scan(&kept); err != nil {
			t.Fatal(err)
		}
		if !kept {
			t.Error("the entry did not keep its values")
		}
		if _, err := provider.DownTo(t.Context(), before); err != nil {
			t.Fatalf("migrate down: %v", err)
		}
	}
}
