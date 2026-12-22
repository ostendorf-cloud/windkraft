// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"encoding/json"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestRunChoicesMigrationTurnsProfilesIntoChoices migrates to the version before the
// choices, seeds profiles, a workflow that names them in every form, the setting of the
// conversation and a session, and checks what the migration made of them.
func TestRunChoicesMigrationTurnsProfilesIntoChoices(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 64); err != nil {
		t.Fatalf("migrate to 64: %v", err)
	}
	doc, err := json.Marshal(map[string]any{"name": "flow", "steps": []map[string]any{
		{"key": "a", "name": "A", "type": "agent", "agent": map[string]any{"agent_profile": "opus", "instruction": "x"}},
		{"key": "b", "name": "B", "type": "agent", "agent": map[string]any{"agent_profile": "opus", "agent_profiles": []string{"opus", "ghost", "gpt", "tuned", "extra", "five"}}},
		{"key": "c", "name": "C", "type": "queue"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO agent_profiles (name, agent_type, model) VALUES ('opus', 'claude', 'opus'), ('gpt', 'codex', 'gpt-5.5'), ('tuned', 'claude', 'a model with spaces')`, nil},
		{`INSERT INTO agent_profiles (name, agent_type, model, arguments) VALUES ('extra', 'claude', 'sonnet', '{--foo}'), ('five', 'claude', 'haiku', '{}')`, nil},
		{`INSERT INTO workflows (name, document) VALUES ('flow', $1::jsonb)`, []any{string(doc)}},
		{`UPDATE settings SET initiative_agent_profile = 'gpt'`, nil},
		{`INSERT INTO runners (name, account, enabled, token_hash) VALUES ('r', 'work', true, sha256('r'::bytea))`, nil},
		{`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'shop', 'https://github.com/example/shop', id FROM workflows`, nil},
		{`INSERT INTO tasks (project_id, title, state, step_key, step_status, created_by) SELECT id, 't', 'active', 'a', 'waiting', 'agent' FROM projects`, nil},
		{`INSERT INTO sessions (task_id, step_key, step_name, runner_id, agent_profile, agent_type, model, arguments)
		  SELECT t.id, 'a', 'A', r.id, 'opus', 'claude', 'opus', '{--x}' FROM tasks t, runners r`, nil},
	} {
		if _, err := conn.ExecContext(t.Context(), q.sql, q.args...); err != nil {
			t.Fatalf("seed %q: %v", q.sql, err)
		}
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("migrate up: %v", err)
	}

	var raw []byte
	if err := conn.QueryRowContext(t.Context(), `SELECT document FROM workflows WHERE name = 'flow'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Steps []struct {
			Key   string `json:"key"`
			Agent map[string]any
		} `json:"steps"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Steps) != 3 {
		t.Fatalf("steps = %s", raw)
	}
	if a := got.Steps[0].Agent; !jsonEqual(a["run"], map[string]any{"provider": "claude", "model": "opus"}) || a["fallbacks"] != nil || a["agent_profile"] != nil || a["instruction"] != "x" {
		t.Errorf("step a = %v", a)
	}
	// The run, then ghost is dropped, and the rest follow: at most a run and three fallbacks.
	b := got.Steps[1].Agent
	wantFallbacks := []any{
		map[string]any{"provider": "codex", "model": "gpt-5.5"},
		map[string]any{"provider": "claude"},
		map[string]any{"provider": "claude", "model": "sonnet"},
	}
	if !jsonEqual(b["run"], map[string]any{"provider": "claude", "model": "opus"}) || !jsonEqual(b["fallbacks"], wantFallbacks) || b["agent_profiles"] != nil {
		t.Errorf("step b = %v", b)
	}

	var turns bool
	var run []byte
	if err := conn.QueryRowContext(t.Context(), `SELECT initiative_turns, initiative_run FROM settings`).Scan(&turns, &run); err != nil {
		t.Fatal(err)
	}
	var runValue any
	if err := json.Unmarshal(run, &runValue); err != nil || !turns || !jsonEqual(runValue, map[string]any{"provider": "codex", "model": "gpt-5.5"}) {
		t.Errorf("turns = %v, run = %s, %v", turns, run, err)
	}
	var defaultRun []byte
	if err := conn.QueryRowContext(t.Context(), `SELECT default_run FROM settings`).Scan(&defaultRun); err != nil || defaultRun != nil {
		t.Errorf("default_run = %s, %v, want none", defaultRun, err)
	}

	var count int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM information_schema.tables WHERE table_name = 'agent_profiles'`).Scan(&count); err != nil || count != 0 {
		t.Errorf("agent_profiles still exists: %d, %v", count, err)
	}
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM information_schema.columns WHERE table_name = 'sessions' AND column_name IN ('agent_profile', 'arguments')`).Scan(&count); err != nil || count != 0 {
		t.Errorf("sessions keep a profile column: %d, %v", count, err)
	}
	var account string
	if err := conn.QueryRowContext(t.Context(), `SELECT account FROM sessions`).Scan(&account); err != nil || account != "" {
		t.Errorf("a session without a run has the account %q, %v", account, err)
	}
}

func jsonEqual(a, b any) bool {
	x, errA := json.Marshal(a)
	y, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(x) == string(y)
}

// TestSessionThinkingMigrationGivesTheDefaultAndChecksTheLevels migrates to the version before the
// column, seeds a session, and checks that it has the default level and that the column takes no other level.
func TestSessionThinkingMigrationGivesTheDefaultAndChecksTheLevels(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 65); err != nil {
		t.Fatalf("migrate to 65: %v", err)
	}
	for _, q := range []string{
		`INSERT INTO workflows (name, document) VALUES ('flow', '{"shape":1,"steps":[{"key":"plan"}]}'::jsonb)`,
		`INSERT INTO runners (name, account, enabled, token_hash) VALUES ('r', 'work', true, sha256('r'::bytea))`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'shop', 'https://github.com/example/shop', id FROM workflows`,
		`INSERT INTO tasks (project_id, title, state, step_key, step_status, created_by) SELECT id, 't', 'active', 'a', 'waiting', 'agent' FROM projects`,
		`INSERT INTO sessions (task_id, step_key, step_name, runner_id, agent_type, model)
		 SELECT t.id, 'a', 'A', r.id, 'claude', 'opus' FROM tasks t, runners r`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("seed %q: %v", q, err)
		}
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("migrate up: %v", err)
	}

	var level string
	if err := conn.QueryRowContext(t.Context(), `SELECT thinking FROM sessions`).Scan(&level); err != nil || level != "" {
		t.Errorf("thinking of an existing session = %q, %v, want the default", level, err)
	}
	for _, ok := range []string{"", "low", "medium", "high"} {
		if _, err := conn.ExecContext(t.Context(), `UPDATE sessions SET thinking = $1`, ok); err != nil {
			t.Errorf("thinking %q is refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"max", "xhigh", "none", "High"} {
		if _, err := conn.ExecContext(t.Context(), `UPDATE sessions SET thinking = $1`, bad); err == nil {
			t.Errorf("thinking %q is accepted", bad)
		}
	}
}
