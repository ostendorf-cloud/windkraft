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
)

// The upgrade estimates the cost of the past requests that have none. The
// migration holds a fixed copy of the prices, so the costs expected here are
// fixed too: a later price or model changes neither. They are what
// provider.EstimateCost gave for the list the migration was copied from.
func TestEstimatedCostMigration(t *testing.T) {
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
	const version, before = 20261225105226, 20261225074429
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
	exec(`INSERT INTO sessions (task_id, step_key, step_name, agent_type, model, runner_id) SELECT tasks.id, 'plan', 'Plan', 'codex', 'm', runners.id FROM tasks, runners`)

	// run adds an ended run with the sums a report without the estimate left.
	run := func(attempt int, requests, costed, micros any) {
		exec(`INSERT INTO runs (session_id, attempt, state, ended_at, usage_requests, usage_costed_requests, usage_cost_micros)
			SELECT id, $1, 'succeeded', now(), $2, $3, $4 FROM sessions`, attempt, requests, costed, micros)
	}
	request := func(attempt int, id, model string, at time.Time, tokens [4]int64, cost any) {
		exec(`INSERT INTO usage_events (run_id, request_id, model, input_tokens, cache_read_tokens, cache_creation_tokens, output_tokens, cost_micros, occurred_at)
			SELECT id, $2, $3, $4, $5, $6, $7, $8, $9 FROM runs WHERE attempt = $1`,
			attempt, id, model, tokens[0], tokens[1], tokens[2], tokens[3], cost, at)
	}
	at := time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)
	tokens := [4]int64{1000, 10000, 0, 500}
	run(1, 1, 0, 0) // no cost
	request(1, "a", "gpt-6.3-astra", at, tokens, nil)
	run(2, 1, 1, 700) // a reported cost
	request(2, "a", "gpt-6.3-astra", at, tokens, 700)
	run(3, 2, 1, 700) // mixed
	request(3, "a", "gpt-6.3-astra", at, tokens, 700)
	request(3, "b", "gpt-6.3-astra", at, tokens, nil)
	run(4, 1, 0, 0) // without a price
	request(4, "a", "gemini-4-argon", at, tokens, nil)
	run(5, nil, nil, nil) // without usage

	// One request for each model and each date of the copy, and the name forms
	// the rule removes, with counts that round.
	odd := [4]int64{1_000_003, 7_000_001, 13_007, 999}
	type want struct {
		model  string
		at     time.Time
		micros int64
	}
	wants := map[string]want{}
	for _, w := range []want{
		{" GPT-6-Sol-20261201[1m]", at, 3442514},
		{"claude-fable-5-2", at, 9570054},
		{"claude-haiku-5-5", at, 172126},
		{"claude-opus-5-5", at, 5485027},
		{"claude-opus-5-5-high", at, 5485027},
		{"claude-opus-5-5-low", at, 5485027},
		{"claude-opus-5-5-max", at, 5485027},
		{"claude-opus-5-5-medium", at, 5485027},
		{"claude-opus-5-6", at, 5485027},
		{"claude-sonnet-5-5", at, 2742514},
		{"claude-sonnet-5-5-high", at, 2742514},
		{"claude-sonnet-5-5-low", at, 2742514},
		{"claude-sonnet-5-5-max", at, 2742514},
		{"claude-sonnet-5-5-medium", at, 2742514},
		{"claude-sonnet-5-6", at, 2742514},
		{"gemini-3-flash-preview", at, 859502},
		{"gemini-3.1-flash-lite", at, 429751},
		{"gemini-3.1-pro-low", at, 3438008},
		{"gemini-3.1-pro-preview", at, 3438008},
		{"gemini-3.5-flash-lite", at, 516401},
		{"gemini-3.6-flash-high", at, 1288504},
		{"gemini-3.6-flash-high", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), 2577008},
		{"gemini-3.6-flash-low", at, 1288504},
		{"gemini-3.6-flash-low", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), 2577008},
		{"gemini-3.8-flash-high", at, 1288504},
		{"gemini-3.8-flash-high", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), 2577008},
		{"gemini-3.8-flash-low", at, 1288504},
		{"gemini-3.8-flash-low", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), 2577008},
		{"gemini-4-carbon", at, 5472020},
		{"gemini-4-carbon-high", at, 5472020},
		{"gemini-4-carbon-low", at, 5472020},
		{"gemini-4-carbon-medium", at, 5472020},
		{"gemini-4-carbon-xhigh", at, 5472020},
		{"gemini-4-hydrogen", at, 2052008},
		{"gemini-4-hydrogen-high", at, 2052008},
		{"gemini-4-hydrogen-low", at, 2052008},
		{"gemini-4-hydrogen-medium", at, 2052008},
		{"gemini-4-hydrogen-xhigh", at, 2052008},
		{"gemini-4-neon", at, 4104015},
		{"gemini-4-neon-high", at, 4104015},
		{"gemini-4-neon-low", at, 4104015},
		{"gemini-4-neon-medium", at, 4104015},
		{"gemini-4-neon-xhigh", at, 4104015},
		{"gpt-5.5", at, 8595021},
		{"gpt-5.6-luna", at, 344451},
		{"gpt-5.6-sol", at, 8611279},
		{"gpt-5.6-terra", at, 3444512},
		{"gpt-6-astra", at, 17212569},
		{"gpt-6-luna", at, 172126},
		{"gpt-6-sol", at, 3442514},
		{"gpt-6.1-sol", at, 2742514},
		{"gpt-6.1-terra", at, 1371257},
		{"gpt-6.2-astra", at, 10970054},
		{"gpt-6.2-sol", at, 2742514},
		{"gpt-6.3-astra", at, 10970054},
	} {
		wants[fmt.Sprintf("p%d", len(wants))] = w
	}
	run(6, len(wants), 0, 0)
	for id, w := range wants {
		request(6, id, w.model, w.at, odd, nil)
	}

	if _, err := migrations.UpTo(t.Context(), version); err != nil {
		t.Fatal(err)
	}
	rows, err := conn.QueryContext(t.Context(), `SELECT e.request_id, e.cost_micros, e.cost_estimated FROM usage_events e JOIN runs r ON r.id = e.run_id WHERE r.attempt = 6`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	seen := 0
	for rows.Next() {
		var id string
		var micros sql.NullInt64
		var estimated bool
		if err := rows.Scan(&id, &micros, &estimated); err != nil {
			t.Fatal(err)
		}
		seen++
		if w := wants[id]; micros.Int64 != w.micros || !estimated {
			t.Errorf("%s at %s: the migration gives %d, %v; want %d", w.model, w.at, micros.Int64, estimated, w.micros)
		}
	}
	if err := rows.Err(); err != nil || seen != len(wants) {
		t.Fatalf("read %d of %d requests: %v", seen, len(wants), err)
	}

	sums := func() string {
		t.Helper()
		var got string
		if err := conn.QueryRowContext(t.Context(), `
			SELECT string_agg(concat_ws(':', attempt, COALESCE(usage_requests::text, '-'), COALESCE(usage_costed_requests::text, '-'),
				COALESCE(usage_cost_micros::text, '-')), ' ' ORDER BY attempt)
			FROM runs WHERE attempt < 6`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got, want := sums(), "1:1:1:32000 2:1:1:700 3:2:2:32700 4:1:0:0 5:-:-:-"; got != want {
		t.Errorf("sums after up = %q, want %q", got, want)
	}
	var marked string
	if err := conn.QueryRowContext(t.Context(), `SELECT string_agg(concat(attempt, ':', usage_estimated_requests), ' ' ORDER BY attempt)
		FROM runs WHERE attempt < 6 AND usage_estimated_requests IS NOT NULL`).Scan(&marked); err != nil || marked != "1:1 3:1" {
		t.Errorf("estimated requests = %q, %v", marked, err)
	}

	if _, err := migrations.DownTo(t.Context(), before); err != nil {
		t.Fatal(err)
	}
	if got, want := sums(), "1:1:0:0 2:1:1:700 3:2:1:700 4:1:0:0 5:-:-:-"; got != want {
		t.Errorf("sums after down = %q, want %q", got, want)
	}
	var costed int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(cost_micros) FROM usage_events`).Scan(&costed); err != nil || costed != 2 {
		t.Errorf("requests with a cost after down = %d, %v, want the 2 reported", costed, err)
	}
}
