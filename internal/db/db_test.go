// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

// TestMigrationMarksTheWritingSteps runs the data change of migration 53 on a
// stored default workflow, as it ran on the databases that were there before.
func TestMigrationMarksTheWritingSteps(t *testing.T) {
	t.Parallel()
	pool, err := db.Connect(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(pool.Close)

	raw, err := os.ReadFile("migrations/00057_task_conditions.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	text := string(raw)
	start := strings.Index(text, "UPDATE workflows")
	end := strings.Index(text[start:], ";\n")
	if start < 0 || end < 0 {
		t.Fatal("the data change is not in the migration")
	}
	update := text[start : start+end+1]

	step := func(key, typ string, agent bool) string {
		if !agent {
			return `{"key":"` + key + `","type":"` + typ + `"}`
		}
		return `{"key":"` + key + `","type":"agent","agent":{"agent_profile":"p","prompt":"x"}}`
	}
	steps := strings.Join([]string{
		step("plan", "agent", true), step("ready", "queue", false), step("implement", "agent", true), step("review", "agent", true),
		step("security", "agent", true), step("open_pr", "agent", true), step("ci", "check", false), step("my_step", "agent", true),
	}, ",")
	doc := `{"shape":1,"steps":[` + steps + `]}`
	var id string
	if err := pool.QueryRow(t.Context(), "INSERT INTO workflows (name, document) VALUES ('old', $1::jsonb) RETURNING id", doc).Scan(&id); err != nil {
		t.Fatalf("insert workflow: %v", err)
	}
	if _, err := pool.Exec(t.Context(), update); err != nil {
		t.Fatalf("data change: %v", err)
	}
	var got []byte
	if err := pool.QueryRow(t.Context(), "SELECT document FROM workflows WHERE id = $1", id).Scan(&got); err != nil {
		t.Fatalf("read workflow: %v", err)
	}
	var stored struct {
		Steps []struct {
			Key   string `json:"key"`
			Agent *struct {
				Writes *bool `json:"writes"`
			} `json:"agent"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(got, &stored); err != nil {
		t.Fatalf("decode: %v", err)
	}
	writing := map[string]bool{"implement": true, "review": true, "security": true, "open_pr": true}
	if len(stored.Steps) != 8 {
		t.Fatalf("%d steps, want 8", len(stored.Steps))
	}
	for _, s := range stored.Steps {
		marked := s.Agent != nil && s.Agent.Writes != nil && *s.Agent.Writes
		if marked != writing[s.Key] {
			t.Errorf("step %s: writes = %v, want %v", s.Key, marked, writing[s.Key])
		}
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
	if got := column(`SELECT table_name || '.' || column_name FROM information_schema.columns WHERE table_schema = 'public' AND table_name <> 'goose_db_version' AND column_default LIKE 'nextval(%' AND column_name <> 'number'`); len(got) > 0 {
		t.Errorf("serial columns: %v", got)
	}
	if got := column(`SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind = 'r' AND c.relname NOT IN ('goose_db_version', 'settings', 'runner_capacities', 'project_runners', 'task_step_counters')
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
