// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Run(m))
}

// applied reads the number of migrations a run applied from its log line.
func applied(t *testing.T, logs *bytes.Buffer) int {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	var entry struct {
		Msg     string `json:"msg"`
		Applied int    `json:"applied"`
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &entry); err != nil || entry.Msg != "migrations done" {
		t.Fatalf("last log line = %q: %v", lines[len(lines)-1], err)
	}
	return entry.Applied
}

func TestMigrateAppliesOnceToAnEmptyDatabase(t *testing.T) {
	t.Parallel()
	url := dbtest.New(t)

	var first, second bytes.Buffer
	if err := db.Migrate(t.Context(), url, slog.New(slog.NewJSONHandler(&first, nil))); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	files, err := filepath.Glob("migrations/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("list migrations: %v (%d files)", err, len(files))
	}
	if n := applied(t, &first); n != len(files) {
		t.Errorf("the first run applied %d migrations, there are %d files", n, len(files))
	}
	if err := db.Migrate(t.Context(), url, slog.New(slog.NewJSONHandler(&second, nil))); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if n := applied(t, &second); n != 0 {
		t.Errorf("the second run applied %d migrations, want 0", n)
	}
}

// TestMigrateAppliesALowerVersionLate migrates a database that already has a
// later version than one that is new to it, as after branches that merged in
// another order than their versions.
func TestMigrateAppliesALowerVersionLate(t *testing.T) {
	t.Parallel()
	url := dbtest.New(t)
	conn, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), 97); err != nil {
		t.Fatalf("migrate to 97: %v", err)
	}
	if _, err := conn.ExecContext(t.Context(),
		`INSERT INTO goose_db_version (version_id, is_applied) VALUES (99991231235959, true)`); err != nil {
		t.Fatalf("record a later version: %v", err)
	}

	if err := db.Migrate(t.Context(), url, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	var found bool
	if err := conn.QueryRowContext(t.Context(), `SELECT to_regclass('orchestrator') IS NOT NULL`).Scan(&found); err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Error("the table orchestrator of migration 101 is missing")
	}
	var logs bytes.Buffer
	if err := db.Migrate(t.Context(), url, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if n := applied(t, &logs); n != 0 {
		t.Errorf("the second run applied %d migrations, want 0", n)
	}
}

// TestSchemaFollowsTheSkill checks the rules of the skill postgres on the
// migrated schema, so a later migration cannot break them unseen.
func TestSchemaFollowsTheSkill(t *testing.T) {
	t.Parallel()
	pool, err := db.Connect(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(pool.Close)

	column := func(query string) []string {
		t.Helper()
		rows, err := pool.Query(t.Context(), query)
		if err != nil {
			t.Fatalf("query: %v", err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				t.Fatalf("scan: %v", err)
			}
			out = append(out, v)
		}
		return out
	}

	if got := column(`SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE'
		AND table_name <> 'goose_db_version'
		AND NOT (EXISTS (SELECT 1 FROM information_schema.columns c WHERE c.table_schema = 'public' AND c.table_name = tables.table_name AND c.column_name = 'created_at' AND c.data_type = 'timestamp with time zone')
		     AND EXISTS (SELECT 1 FROM information_schema.columns c WHERE c.table_schema = 'public' AND c.table_name = tables.table_name AND c.column_name = 'updated_at' AND c.data_type = 'timestamp with time zone'))`); len(got) > 0 {
		t.Errorf("tables without created_at and updated_at as timestamptz: %v", got)
	}
	if got := column(`SELECT table_name || '.' || column_name FROM information_schema.columns WHERE table_schema = 'public' AND table_name <> 'goose_db_version' AND data_type = 'timestamp without time zone'`); len(got) > 0 {
		t.Errorf("timestamp without time zone: %v", got)
	}
	// Two columns take a number from a sequence and are no key: number names a
	// task or an initiative for people, and write_order orders runs, comments,
	// the deliveries of notifications, the operations of hosts and the messages
	// and turns of a conversation without the wall clock, which can step back.
	if got := column(`SELECT table_name || '.' || column_name FROM information_schema.columns WHERE table_schema = 'public' AND table_name <> 'goose_db_version' AND column_default LIKE 'nextval(%' AND column_name NOT IN ('number', 'write_order')`); len(got) > 0 {
		t.Errorf("serial columns: %v", got)
	}
	if got := column(`SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind = 'r' AND c.relname NOT IN ('goose_db_version', 'settings', 'runner_login', 'runner_capacities', 'project_runners', 'runner_project_refusals', 'task_step_counters', 'task_dependencies', 'task_reports', 'task_search', 'default_branch_checks', 'repair_tasks', 'repository_indexes', 'kept_workspaces')
		AND NOT EXISTS (SELECT 1 FROM pg_index i JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
			WHERE i.indrelid = c.oid AND i.indisprimary AND a.attname = 'id' AND format_type(a.atttypid, a.atttypmod) = 'uuid')`); len(got) > 0 {
		t.Errorf("tables without a uuid primary key named id: %v", got)
	}
	// The columns of every foreign key, one column or several, lead a plain index.
	if got := column(`SELECT con.conrelid::regclass::text || ' ' || con.conname
		FROM pg_constraint con
		WHERE con.contype = 'f' AND NOT EXISTS (
			SELECT 1 FROM pg_index i
			WHERE i.indrelid = con.conrelid AND i.indpred IS NULL
			  AND (i.indkey::int2[])[0:cardinality(con.conkey) - 1] <@ con.conkey
			  AND con.conkey <@ (i.indkey::int2[])[0:cardinality(con.conkey) - 1])`); len(got) > 0 {
		t.Errorf("foreign keys without an index: %v", got)
	}
	// An enumeration is text with a check, never an enum type.
	if got := column(`SELECT typname FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace WHERE n.nspname = 'public' AND t.typtype = 'e'`); len(got) > 0 {
		t.Errorf("enum types: %v", got)
	}
}

func TestConnectAndReadyz(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	logger := slog.New(slog.DiscardHandler)

	pool, err := db.Connect(ctx, dbtest.NewMigrated(t))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(pool.Close)

	sessions, err := auth.New(auth.Options{Origin: "http://localhost:3000", DB: pool})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	h, err := httpserver.New(httpserver.Options{
		API:      &httpserver.API{},
		Logger:   logger,
		Metrics:  httpserver.NewMetrics(),
		Database: pool,
		Sessions: sessions,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	readyz := func() int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/readyz", nil))
		return rec.Code
	}
	if code := readyz(); code != http.StatusOK {
		t.Errorf("readyz with a live database = %d, want 200", code)
	}

	pool.Close()
	if code := readyz(); code != http.StatusServiceUnavailable {
		t.Errorf("readyz with a closed pool = %d, want 503", code)
	}
}

func TestConnectHidesPassword(t *testing.T) {
	t.Parallel()

	_, err := db.Connect(context.Background(), "postgres://user:s3cr3t-pass@127.0.0.1:1/x?sslmode=disable&connect_timeout=1")
	if err == nil {
		t.Fatal("Connect succeeded against a closed port")
	}
	if strings.Contains(err.Error(), "s3cr3t-pass") {
		t.Errorf("the password is in the error: %v", err)
	}

	err = db.Migrate(context.Background(), "postgres://user:s3cr3t-pass@127.0.0.1:1/x?sslmode=disable&connect_timeout=1", slog.New(slog.DiscardHandler))
	if err == nil || strings.Contains(err.Error(), "s3cr3t-pass") {
		t.Errorf("Migrate error = %v", err)
	}
}
