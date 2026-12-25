// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/provider"
)

// The upgrade splits the cost of the runs of the past from their requests. The
// migration holds a fixed copy of the prices and of the rule, so this compares
// it with provider.SplitCost at dates whose prices never change.
func TestUsageCostSplitMigration(t *testing.T) {
	t.Parallel()
	conn, err := sql.Open("pgx", dbtest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	migrations, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	const version, before = 20261225182232, 20261225143213
	if _, err := migrations.UpTo(t.Context(), before); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"plan"}]}')`)
	exec(`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows WHERE name = 'w'`)
	exec(`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 't', 'new', 'agent' FROM projects`)
	exec(`INSERT INTO runners (name, token_hash) VALUES ('r', sha256('r'::bytea))`)
	exec(`INSERT INTO sessions (task_id, step_key, step_name, agent_type, model, runner_id) SELECT tasks.id, 'plan', 'Plan', 'claude', 'm', runners.id FROM tasks, runners`)

	attempt := 0
	run := func(requests any) int {
		attempt++
		exec(`INSERT INTO runs (session_id, attempt, state, ended_at, usage_requests, usage_costed_requests, usage_cost_micros)
			SELECT id, $1, 'succeeded', now(), $2, $2, 0 FROM sessions`, attempt, requests)
		return attempt
	}
	type request struct {
		model  string
		at     time.Time
		tokens [4]int64 // input, cache read, cache write, output
		cost   any
	}
	add := func(run int, id string, r request) {
		exec(`INSERT INTO usage_events (run_id, request_id, model, input_tokens, cache_read_tokens, cache_creation_tokens, output_tokens, cost_micros, occurred_at)
			SELECT id, $2, $3, $4, $5, $6, $7, $8, $9 FROM runs WHERE attempt = $1`,
			run, id, r.model, r.tokens[0], r.tokens[1], r.tokens[2], r.tokens[3], r.cost, r.at)
	}
	at := time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)
	newYear := time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)

	// Fixed cases: the sums are "requests/input/output/read/write/saved".
	wants := map[int]string{}
	for _, c := range []struct {
		request
		want string
	}{
		{request{"claude-haiku-5-5", at, [4]int64{2, 3546, 4168, 4}, 871}, "1/0/2/36/833/-97"},
		{request{"claude-sonnet-5-5", at, [4]int64{0, 0, 10000, 100}, 26000}, "1/0/1000/0/25000/-5000"},
		{request{"claude-opus-5-5", at, [4]int64{1000, 100000, 0, 500}, 34000}, "1/4000/10000/20000/0/380000"},
		{request{"claude-opus-5-5", at, [4]int64{1000, 100000, 0, 500}, 68000}, "1/8000/20000/40000/0/760000"},
		{request{"gpt-6.3-astra", at, [4]int64{1000, 10000, 0, 500}, 32000}, "1/8000/20000/4000/0/76000"},
		{request{"gemini-4-argon", at, [4]int64{1000, 0, 0, 0}, 50}, "-"},
		{request{"gpt-6.3-astra", at, [4]int64{0, 0, 0, 0}, 50}, "-"},
		{request{"gpt-6.3-astra", at, [4]int64{1000, 0, 0, 0}, nil}, "-"},
	} {
		n := run(1)
		add(n, "a", c.request)
		wants[n] = c.want
	}
	// Two requests of one run add up.
	two := run(3)
	add(two, "a", request{"claude-haiku-5-5", at, [4]int64{2, 3546, 4168, 4}, 871})
	add(two, "b", request{"gpt-6.3-astra", at, [4]int64{1000, 10000, 0, 500}, 32000})
	wants[two] = "2/8000/20002/4036/833/75903"
	// A run whose requests are gone, and one without usage.
	wants[run(4)] = "-"
	wants[run(nil)] = "-"

	// One request for each model and each date of the copy, and the name forms
	// the rule removes, with counts that round.
	odd := [4]int64{1_000_003, 7_000_001, 13_007, 999}
	models := []string{
		" GPT-6-Sol-20261201[1m]", "claude-fable-5-2", "claude-haiku-5-5", "claude-opus-5-6", "claude-sonnet-5-6",
		"gemini-3-flash-preview", "gemini-3.1-flash-lite", "gemini-3.1-pro-low", "gemini-3.1-pro-preview", "gemini-3.5-flash-lite",
		"gpt-5.5", "gpt-5.6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-6-astra", "gpt-6-luna", "gpt-6-sol", "gpt-6.1-sol",
		"gpt-6.1-terra", "gpt-6.2-astra", "gpt-6.2-sol", "gpt-6.3-astra",
	}
	for _, effort := range []string{"", "-low", "-medium", "-high", "-max"} {
		models = append(models, "claude-opus-5-5"+effort, "claude-sonnet-5-5"+effort)
	}
	for _, effort := range []string{"", "-low", "-medium", "-high", "-xhigh"} {
		models = append(models, "gemini-4-carbon"+effort, "gemini-4-neon"+effort, "gemini-4-hydrogen"+effort)
	}
	dated := []request{}
	for _, m := range models {
		dated = append(dated, request{model: m, at: at})
	}
	for _, m := range []string{"gemini-3.6-flash-low", "gemini-3.6-flash-high", "gemini-3.8-flash-low", "gemini-3.8-flash-high"} {
		dated = append(dated, request{model: m, at: at}, request{model: m, at: newYear})
	}
	for _, r := range dated {
		estimate, ok := provider.EstimateCost(r.model, r.at, odd[0], odd[1], odd[2], odd[3])
		if !ok {
			t.Fatalf("%q has no price", r.model)
		}
		// Above the estimate, so the writes take a rest and some costs scale.
		for _, cost := range []int64{estimate + 7919, estimate * 3} {
			s, ok := provider.SplitCost(r.model, r.at, odd[0], odd[1], odd[2], odd[3], cost)
			if !ok {
				t.Fatalf("%q has no split", r.model)
			}
			n := run(1)
			r.tokens, r.cost = odd, cost
			add(n, "a", r)
			wants[n] = fmt.Sprintf("1/%d/%d/%d/%d/%d", s.Input, s.Output, s.CacheRead, s.CacheWrite, s.Saved)
		}
	}

	if _, err := migrations.UpTo(t.Context(), version); err != nil {
		t.Fatal(err)
	}
	for n, want := range wants {
		var got string
		if err := conn.QueryRowContext(t.Context(), `SELECT COALESCE(concat_ws('/', usage_split_requests, usage_input_cost_micros,
			usage_output_cost_micros, usage_cache_read_cost_micros, usage_cache_write_cost_micros, usage_cache_saved_micros), '')
			FROM runs WHERE attempt = $1`, n).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got == "" {
			got = "-"
		}
		if got != want {
			t.Errorf("run %d: split = %s, want %s", n, got, want)
		}
	}

	if _, err := migrations.DownTo(t.Context(), before); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'runs'
		  AND (column_name = 'usage_split_requests' OR column_name LIKE 'usage\_%cost\_micros' AND column_name <> 'usage_cost_micros'
		       OR column_name = 'usage_cache_saved_micros')`).Scan(&left); err != nil || left != 0 {
		t.Errorf("columns after down = %d, %v", left, err)
	}
	var runs int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM runs`).Scan(&runs); err != nil || runs != attempt {
		t.Errorf("runs after down = %d, %v; want %d", runs, err, attempt)
	}
	if _, err := migrations.UpTo(t.Context(), version); err != nil {
		t.Fatalf("up again: %v", err)
	}
}
