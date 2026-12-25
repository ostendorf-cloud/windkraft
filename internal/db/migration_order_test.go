// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"cmp"
	"database/sql"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// schemaQuery lists the objects of the schema public, one line each. The order
// of the columns of a table is left out: it follows the order of the migrations.
const schemaQuery = `
SELECT line FROM (
    SELECT format('column %s.%s %s notnull=%s default=%s identity=%s generated=%s', c.relname, a.attname,
                  format_type(a.atttypid, a.atttypmod), a.attnotnull, pg_get_expr(d.adbin, d.adrelid),
                  a.attidentity, a.attgenerated) AS line
    FROM pg_attribute a
    JOIN pg_class c ON c.oid = a.attrelid
    LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
    WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p', 'v', 'm')
      AND a.attnum > 0 AND NOT a.attisdropped
    UNION ALL
    SELECT format('constraint %s.%s %s', conrelid::regclass, conname, pg_get_constraintdef(oid))
    FROM pg_constraint WHERE connamespace = 'public'::regnamespace
    UNION ALL
    SELECT 'index ' || indexdef FROM pg_indexes WHERE schemaname = 'public'
    UNION ALL
    SELECT format('view %s %s', viewname, definition) FROM pg_views WHERE schemaname = 'public'
    UNION ALL
    SELECT 'trigger ' || pg_get_triggerdef(t.oid)
    FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid
    WHERE c.relnamespace = 'public'::regnamespace AND NOT t.tgisinternal
    UNION ALL
    SELECT 'function ' || pg_get_functiondef(p.oid)
    FROM pg_proc p
    WHERE p.pronamespace = 'public'::regnamespace AND p.prokind IN ('f', 'p')
      AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_proc'::regclass AND d.objid = p.oid AND d.deptype = 'e')
    UNION ALL
    SELECT format('sequence %s %s start=%s increment=%s', sequencename, data_type, start_value, increment_by)
    FROM pg_sequences WHERE schemaname = 'public'
    UNION ALL
    SELECT 'extension ' || extname FROM pg_extension
) AS objects
ORDER BY line`

// mergeOrder returns the migrations in the order in which main got them. Files
// that only the branch or the working tree has come last.
func mergeOrder(t *testing.T) []string {
	t.Helper()
	noHistory := func(reason string) {
		t.Helper()
		if os.Getenv("CI") != "" {
			t.Fatalf("%s: the job needs the whole history (fetch-depth: 0)", reason)
		}
		t.Skipf("%s: the order of the merges is unknown", reason)
	}
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), "git", args...) //nolint:gosec // fixed arguments of this test
		// The variables of a Git hook point at another index or repository.
		cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") })
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	shallow, err := git("rev-parse", "--is-shallow-repository")
	if err != nil {
		noHistory("git cannot read the repository: " + err.Error())
	}
	if shallow != "false" {
		noHistory("the clone is shallow")
	}
	log, err := git("log", "--first-parent", "--diff-merges=first-parent", "--reverse", "--diff-filter=A",
		"--no-renames", "--name-only", "--format=", "--", "migrations")
	if err != nil {
		t.Fatalf("read the history of the migrations: %v", err)
	}
	merged := map[string]int{}
	for i, line := range strings.Fields(log) {
		merged[filepath.Base(line)] = i
	}
	paths, err := filepath.Glob("migrations/*.sql")
	if err != nil || len(paths) == 0 {
		t.Fatalf("list migrations: %v (%d files)", err, len(paths))
	}
	place := func(path string) int {
		if i, ok := merged[filepath.Base(path)]; ok {
			return i
		}
		return math.MaxInt
	}
	slices.SortStableFunc(paths, func(a, b string) int { return cmp.Compare(place(a), place(b)) })
	return paths
}

// TestMigrationsGiveOneSchemaInEitherOrder applies the migrations in the order
// in which main got them, as an installation that follows main does, and
// compares the schema with the one of a new installation. It does not compare
// what a migration does to existing rows.
func TestMigrationsGiveOneSchemaInEitherOrder(t *testing.T) {
	t.Parallel()
	paths := mergeOrder(t)

	schema := func(conn *sql.DB) []string {
		t.Helper()
		rows, err := conn.QueryContext(t.Context(), schemaQuery)
		if err != nil {
			t.Fatalf("read the schema: %v", err)
		}
		defer func() { _ = rows.Close() }()
		var lines []string
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatalf("read the schema: %v", err)
			}
			lines = append(lines, line)
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("read the schema: %v", err)
		}
		return lines
	}

	upgraded := open(t, dbtest.New(t))
	provider := migrations(t, upgraded)
	for _, path := range paths {
		version, err := goose.NumericComponent(filepath.Base(path))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := provider.ApplyVersion(t.Context(), version, true); err != nil {
			t.Fatalf("apply %s in the order of the merges: %v", path, err)
		}
	}

	inVersionOrder, inMergeOrder := schema(open(t, dbtest.NewMigrated(t))), schema(upgraded)
	for _, line := range inVersionOrder {
		if !slices.Contains(inMergeOrder, line) {
			t.Errorf("only in the order of the versions: %s", line)
		}
	}
	for _, line := range inMergeOrder {
		if !slices.Contains(inVersionOrder, line) {
			t.Errorf("only in the order of the merges: %s", line)
		}
	}
	if t.Failed() {
		t.Log("a migration needs a higher version than those on main that touch the same objects, see AGENTS.md")
	}
}
