// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// TestProviderAccountsMigrationBackfillsTheExistingRunners migrates to the version before
// the provider accounts, adds runners the way an old installation holds them, and checks
// what the migration made of them: one account per name with unknown billing, the family
// from the agent types, the account on each capacity and public projects, which every account serves.
func TestProviderAccountsMigrationBackfillsTheExistingRunners(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 50); err != nil {
		t.Fatalf("migrate to 50: %v", err)
	}
	for _, q := range []string{
		`INSERT INTO runners (name, account, enabled, token_hash) SELECT n, a, true, sha256(n::bytea) FROM (VALUES ('a', 'work'), ('b', 'work'), ('c', 'mixed'), ('d', 'solo')) v(n, a)`,
		`INSERT INTO runner_capacities (runner_id, agent_type, slots) SELECT id, 'claude', 1 FROM runners WHERE name IN ('a', 'b')`,
		`INSERT INTO runner_capacities (runner_id, agent_type, slots) SELECT id, t, 1 FROM runners, unnest(ARRAY['claude', 'codex']) t WHERE name = 'c'`,
		`INSERT INTO runner_capacities (runner_id, agent_type, slots) SELECT id, 'codex', 2 FROM runners WHERE name = 'd'`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("seed %q: %v", q, err)
		}
	}
	// Later migrations move the mixed account apart, so this stops before them.
	if _, err := provider.UpTo(t.Context(), 66); err != nil {
		t.Fatalf("migrate to 66: %v", err)
	}

	want := map[string]string{"work": "anthropic", "mixed": "other", "solo": "openai"}
	rows, err := conn.QueryContext(t.Context(), `SELECT name, family, billing, reserve_percent, public_projects FROM provider_accounts`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	got := map[string]string{}
	for rows.Next() {
		var name, family, billing string
		var reserve int
		var public bool
		if err := rows.Scan(&name, &family, &billing, &reserve, &public); err != nil {
			t.Fatal(err)
		}
		got[name] = family
		if billing != "unknown" || reserve != 20 || !public {
			t.Errorf("account %s: billing %s, reserve %d, public %v; want unknown, 20, true", name, billing, reserve, public)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("accounts = %v, want %v", got, want)
	}
	for name, family := range want {
		if got[name] != family {
			t.Errorf("account %s has the family %q, want %q", name, got[name], family)
		}
	}

	var wrong int
	err = conn.QueryRowContext(t.Context(), `SELECT count(*) FROM runner_capacities c JOIN runners r ON r.id = c.runner_id WHERE c.account <> r.account`).Scan(&wrong)
	if err != nil || wrong != 0 {
		t.Errorf("capacities with another account than their runner: %d, %v", wrong, err)
	}
	var private int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM projects WHERE private`).Scan(&private); err != nil || private != 0 {
		t.Errorf("private projects after the migration: %d, %v", private, err)
	}
	// antigravity is a valid agent type now.
	if _, err := conn.ExecContext(t.Context(), `INSERT INTO runner_capacities (runner_id, agent_type, slots, account) SELECT id, 'antigravity', 1, account FROM runners WHERE name = 'a'`); err != nil {
		t.Errorf("a capacity of antigravity: %v", err)
	}
}

// seedRunner adds a runner of the account `claude` with capacities of "program slots sign_in account".
func seedRunner(name string, capacities ...string) []string {
	out := []string{fmt.Sprintf(`INSERT INTO runners (name, account, enabled, token_hash) VALUES ('%[1]s', 'claude', true, sha256('%[1]s'::bytea))`, name)}
	for _, c := range capacities {
		f := strings.Fields(c)
		out = append(out, fmt.Sprintf(`INSERT INTO runner_capacities (runner_id, agent_type, slots, sign_in_state, account) SELECT id, '%s', %s, '%s', '%s' FROM runners WHERE name = '%s'`, f[0], f[1], f[2], f[3], name))
	}
	return out
}

func seedAccount(name, family string) string {
	return fmt.Sprintf(`INSERT INTO provider_accounts (name, family) VALUES ('%s', '%s')`, name, family)
}

// TestCapacityAccountsMigrationGivesEveryAccountOneProgram migrates to the version before, seeds
// capacities under the account of another program and checks what is left of them.
func TestCapacityAccountsMigrationGivesEveryAccountOneProgram(t *testing.T) {
	t.Parallel()
	production := func(family string) []string {
		out := []string{seedAccount("claude", family)}
		out = append(out, seedRunner("hetzner-cx23", "claude 2 unknown claude", "codex 0 unknown claude", "opencode 0 unknown claude")...)
		return append(out, seedRunner("oracle-free", "claude 4 unknown claude", "codex 0 signed_out claude", "opencode 0 unknown claude")...)
	}
	productionWant := []string{"hetzner-cx23 claude 2 unknown claude", "oracle-free claude 4 unknown claude"}
	long := strings.Repeat("a", 60)
	cut := strings.Repeat("a", 54) + "-codex"
	cut2 := strings.Repeat("a", 52) + "-codex-2"

	tests := []struct {
		name string
		seed []string
		// capacities are "runner program slots sign_in account", accounts "name family billing reserve public".
		capacities, accounts []string
		// values are queries with one text result.
		values map[string]string
	}{
		{
			name: "production with the family anthropic", seed: production("anthropic"),
			capacities: productionWant, accounts: []string{"claude anthropic unknown 20 true"},
		},
		{
			name: "production with the family other", seed: production("other"),
			capacities: productionWant, accounts: []string{"claude anthropic unknown 20 true"},
		},
		{
			name: "working capacities move to accounts of their own",
			seed: append([]string{
				`INSERT INTO provider_accounts (name, family, billing, reserve_percent, public_projects) VALUES ('work', 'other', 'subscription', 35, false)`,
				seedAccount("anthro", "anthropic"),
			}, append(seedRunner("a", "claude 1 unknown work", "codex 2 unknown work", "opencode 3 unknown anthro"),
				seedRunner("b", "codex 0 signed_in work", "antigravity 0 unknown work")...)...),
			capacities: []string{
				"a claude 1 unknown work", "a codex 2 unknown work-codex", "a opencode 3 unknown anthro-opencode",
				"b codex 0 signed_in work-codex",
			},
			accounts: []string{
				"anthro anthropic unknown 20 true", "anthro-opencode other unknown 20 true",
				"work anthropic subscription 35 false", "work-codex openai subscription 35 false",
			},
		},
		{
			name: "budget, pause and choices go with a moved pair",
			seed: append([]string{
				`INSERT INTO provider_accounts (name, family, billing) VALUES ('work', 'anthropic', 'api')`,
				`INSERT INTO account_budgets (account, monthly_cost_micros, daily_cost_micros) VALUES ('work', 700, 30)`,
				`INSERT INTO limit_pauses (account, agent_type, paused_until) VALUES ('work', 'codex', '2030-01-01'), ('work', 'claude', '2030-01-01')`,
				`INSERT INTO workflows (name, document) VALUES ('w', '{"shape": 1, "steps": [
					{"key": "a", "agent": {"run": {"provider": "codex", "account": "work", "model": "m"}, "fallbacks": [{"provider": "claude", "account": "work"}, {"provider": "codex", "account": "work"}]}},
					{"key": "b", "agent": {"run": {"provider": "claude", "account": "work"}}},
					{"key": "c", "human": {"kind": "approval"}}]}')`,
				`UPDATE settings SET default_run = '{"provider": "codex", "account": "work"}', initiative_run = '{"provider": "codex", "account": "work", "model": "m"}'`,
			}, seedRunner("a", "claude 1 unknown work", "codex 1 unknown work")...),
			capacities: []string{"a claude 1 unknown work", "a codex 1 unknown work-codex"},
			accounts:   []string{"work anthropic api 20 true", "work-codex openai api 20 true"},
			values: map[string]string{
				`SELECT string_agg(concat_ws(' ', account, monthly_cost_micros, daily_cost_micros), ', ' ORDER BY account) FROM account_budgets`: "work 700 30, work-codex 700 30",
				`SELECT string_agg(concat_ws(' ', account, agent_type), ', ' ORDER BY account) FROM limit_pauses`:                                "work claude, work-codex codex",
				`SELECT concat_ws(' ', document #>> '{steps,0,agent,run,account}', document #>> '{steps,0,agent,run,model}', document #>> '{steps,0,agent,fallbacks,0,account}',
					document #>> '{steps,0,agent,fallbacks,1,account}', document #>> '{steps,1,agent,run,account}', document #>> '{steps,2,human,kind}') FROM workflows WHERE name = 'w'`: "work-codex m work work-codex work approval",
				`SELECT concat_ws(' ', default_run ->> 'account', initiative_run ->> 'account', initiative_run ->> 'model') FROM settings`: "work-codex work-codex m",
			},
		},
		{
			name: "the new name is taken",
			seed: append([]string{seedAccount("work", "anthropic"), seedAccount("work-codex", "openai")},
				seedRunner("a", "claude 1 unknown work", "codex 1 unknown work")...),
			capacities: []string{"a claude 1 unknown work", "a codex 1 unknown work-codex-2"},
			accounts:   []string{"work anthropic unknown 20 true", "work-codex openai unknown 20 true", "work-codex-2 openai unknown 20 true"},
		},
		{
			name:       "an account name of 60 characters",
			seed:       append([]string{seedAccount(long, "anthropic")}, seedRunner("a", "codex 1 unknown "+long, "claude 1 unknown "+long)...),
			capacities: []string{"a claude 1 unknown " + long, "a codex 1 unknown " + cut},
			accounts:   []string{cut + " openai unknown 20 true", long + " anthropic unknown 20 true"},
		},
		{
			name:       "a taken name of 60 characters",
			seed:       append([]string{seedAccount(long, "anthropic"), seedAccount(cut, "openai")}, seedRunner("a", "codex 1 unknown "+long)...),
			capacities: []string{"a codex 1 unknown " + cut2},
			accounts:   []string{cut2 + " openai unknown 20 true", cut + " openai unknown 20 true", long + " anthropic unknown 20 true"},
		},
		{
			name:       "an account without a row",
			seed:       seedRunner("a", "claude 1 unknown gone", "codex 0 unknown lost", "antigravity 0 signed_in seen"),
			capacities: []string{"a antigravity 0 signed_in seen", "a claude 1 unknown gone"},
			accounts:   []string{"gone anthropic unknown 20 true", "seen google unknown 20 true"},
		},
		{
			name: "correct data stays",
			seed: append([]string{seedAccount("claude", "anthropic"), seedAccount("open", "other"), seedAccount("claude-codex", "openai")},
				seedRunner("a", "claude 2 signed_in claude", "codex 0 unknown claude-codex", "opencode 1 unknown open")...),
			capacities: []string{"a claude 2 signed_in claude", "a codex 0 unknown claude-codex", "a opencode 1 unknown open"},
			accounts:   []string{"claude anthropic unknown 20 true", "claude-codex openai unknown 20 true", "open other unknown 20 true"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
			if _, err := provider.UpTo(t.Context(), 68); err != nil {
				t.Fatalf("migrate to 68: %v", err)
			}
			for _, q := range tt.seed {
				if _, err := conn.ExecContext(t.Context(), q); err != nil {
					t.Fatalf("seed %q: %v", q, err)
				}
			}
			text := func(query string) string {
				var s string
				if err := conn.QueryRowContext(t.Context(), query).Scan(&s); err != nil {
					t.Fatalf("query %q: %v", query, err)
				}
				return s
			}
			const slots = `SELECT COALESCE(sum(slots), 0)::text FROM runner_capacities`
			before := text(slots)
			if _, err := provider.Up(t.Context()); err != nil {
				t.Fatalf("migrate up: %v", err)
			}
			if after := text(slots); after != before {
				t.Errorf("slots = %s, before %s", after, before)
			}
			got := text(`SELECT string_agg(concat_ws(' ', r.name, c.agent_type, c.slots, c.sign_in_state, c.account), ', ' ORDER BY r.name, c.agent_type)
				FROM runner_capacities c JOIN runners r ON r.id = c.runner_id`)
			if want := strings.Join(tt.capacities, ", "); got != want {
				t.Errorf("capacities =\n%s\nwant\n%s", got, want)
			}
			got = text(`SELECT string_agg(concat_ws(' ', name, family, billing, reserve_percent, public_projects::text), ', ' ORDER BY name COLLATE "C") FROM provider_accounts`)
			if want := strings.Join(tt.accounts, ", "); got != want {
				t.Errorf("accounts =\n%s\nwant\n%s", got, want)
			}
			for query, want := range tt.values {
				if got := text(query); got != want {
					t.Errorf("%s = %q, want %q", query, got, want)
				}
			}
			pool, err := db.Connect(t.Context(), url)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pool.Close)
			listed, err := sqlcgen.New(pool).ListAccountRunners(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			seen := map[string]bool{}
			for _, r := range listed {
				key := r.Account + " " + r.RunnerName
				if seen[key] {
					t.Errorf("an account lists a runner twice: %s", key)
				}
				seen[key] = true
			}
		})
	}
}
