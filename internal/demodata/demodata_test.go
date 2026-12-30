// SPDX-License-Identifier: Elastic-2.0

package demodata_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/activity"
	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/demodata"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Run(m))
}

// newPool opens a migrated database that has the built-in workflows, like a server that started once.
func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := t.Context()
	pool, err := db.Connect(ctx, dbtest.NewMigrated(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := workflow.Install(ctx, pool, slog.New(slog.DiscardHandler), "dev"); err != nil {
		t.Fatalf("install the workflows: %v", err)
	}
	return pool
}

func count(t *testing.T, pool *pgxpool.Pool, table string) int {
	t.Helper()
	// The table name is a constant of the test, never input.
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil { //nolint:gosec // see above
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func values(t *testing.T, pool *pgxpool.Pool, query string) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), query)
	if err != nil {
		t.Fatalf("query %q: %v", query, err)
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
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	return out
}

func mustLoad(t *testing.T, pool *pgxpool.Pool) demodata.Summary {
	t.Helper()
	got, err := demodata.Load(t.Context(), pool, true)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return got
}

func TestLoadFillsTheDatabase(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	got := mustLoad(t, pool)

	for name, n := range map[string]int64{
		"users": got.Users, "projects": got.Projects, "tasks": got.Tasks, "sessions": got.Sessions,
		"runs": got.Runs, "comments": got.Comments, "human requests": got.HumanRequests,
		"checks":  got.Checks,
		"runners": got.Runners, "hosts": got.Hosts, "host operations": got.HostOperations,
		"usage events": got.UsageEvents, "provider accounts": got.ProviderAccounts,
		"notifications": got.Notifications,
	} {
		if n == 0 {
			t.Errorf("the summary has no %s", name)
		}
	}
	if int64(count(t, pool, "tasks")) != got.Tasks {
		t.Errorf("the summary says %d tasks, the table has %d", got.Tasks, count(t, pool, "tasks"))
	}
}

// The demo review shows the card of the waits for a person.
func TestLoadGivesTheReviewItsWaits(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	mustLoad(t, pool)
	if n := count(t, pool, `usage_reviews WHERE jsonb_array_length(numbers::jsonb -> 'person_wait' -> 'tasks') = 3`); n != 1 {
		t.Errorf("reviews with the waits of three tasks = %d, want 1", n)
	}
}

func TestLoadCoversEveryState(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	mustLoad(t, pool)

	for _, c := range []struct {
		name  string
		query string
		want  []string
	}{
		{
			"task state", "SELECT DISTINCT state FROM tasks ORDER BY 1",
			[]string{"active", "backlog", "canceled", "done", "needs_attention", "new"},
		},
		{
			"step status", "SELECT DISTINCT step_status FROM tasks WHERE step_status IS NOT NULL ORDER BY 1",
			[]string{"checking", "running", "waiting", "waiting_for_person"},
		},
		{
			"deferred state", "SELECT DISTINCT deferred_state FROM tasks WHERE deferred_state IS NOT NULL ORDER BY 1",
			[]string{"active", "needs_attention"},
		},
		{
			"attention reason", "SELECT DISTINCT attention_reason FROM tasks WHERE attention_reason IS NOT NULL ORDER BY 1",
			[]string{"agent_blocked", "check_error", "check_timeout", "limit_reached", "run_failed", "runner_lost", "step_missing", "stopped", "visit_limit"},
		},
		{
			"run state", "SELECT DISTINCT state FROM runs ORDER BY 1",
			[]string{"failed", "lost", "running", "starting", "stopped", "succeeded"},
		},
		{
			"run failure", "SELECT DISTINCT failure FROM runs WHERE failure IS NOT NULL ORDER BY 1",
			[]string{"exit_code", "invalid_result", "no_result", "runner_error", "timeout", "usage_limit"},
		},
		{
			"message state", "SELECT DISTINCT state FROM messages ORDER BY 1",
			[]string{"failed", "pending", "running", "sorted"},
		},
		{
			"message action", "SELECT DISTINCT action FROM messages WHERE action IS NOT NULL ORDER BY 1",
			[]string{"task"},
		},
		{
			"check state", "SELECT DISTINCT state FROM checks ORDER BY 1",
			[]string{"canceled", "finished", "pending"},
		},
		{
			"check outcome", "SELECT DISTINCT outcome FROM checks WHERE outcome IS NOT NULL ORDER BY 1",
			[]string{"error", "failed", "ok", "timeout"},
		},
		{
			"host operation state", "SELECT DISTINCT state FROM host_operations ORDER BY 1",
			[]string{"failed", "running", "succeeded"},
		},
		{
			"human request kind", "SELECT DISTINCT kind FROM human_requests ORDER BY 1",
			[]string{"answers", "approval"},
		},
		{
			"question kind", "SELECT DISTINCT kind FROM human_request_questions ORDER BY 1",
			[]string{"multiple", "single", "text"},
		},
		{
			"comment kind", "SELECT DISTINCT kind FROM comments ORDER BY 1",
			[]string{"comment", "response", "result", "system"},
		},
		{
			"sign-in state", "SELECT DISTINCT sign_in_state FROM runner_capacities ORDER BY 1",
			[]string{"signed_in", "signed_out", "unknown"},
		},
		{
			"delivery status", "SELECT DISTINCT status FROM notification_deliveries ORDER BY 1",
			[]string{"delivered", "failed", "pending"},
		},
		{
			"priority", "SELECT DISTINCT priority FROM tasks ORDER BY 1",
			[]string{"high", "low", "normal", "urgent"},
		},
	} {
		got := values(t, pool, c.query)
		if diff := cmp.Diff(c.want, got); diff != "" {
			t.Errorf("%s (-want +got):\n%s", c.name, diff)
		}
	}
}

func TestLoadHasTheShapesThatBreakALayout(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	mustLoad(t, pool)

	for _, c := range []struct{ name, query string }{
		{"a task title at the limit", "SELECT 'x' FROM tasks WHERE char_length(title) = 200 LIMIT 1"},
		{"a title without a space", "SELECT 'x' FROM tasks WHERE char_length(title) > 100 AND position(' ' IN title) = 0 LIMIT 1"},
		{"a description of 300 characters or more", "SELECT 'x' FROM tasks WHERE char_length(description) >= 300 LIMIT 1"},
		{"a comment of 300 characters or more", "SELECT 'x' FROM comments WHERE char_length(body) >= 300 LIMIT 1"},
		{"a German title with umlauts and ß", "SELECT 'x' FROM tasks WHERE title ~ '[äöüÄÖÜ]' AND description ~ 'ß' LIMIT 1"},
		{"a project without tasks", "SELECT 'x' FROM projects p WHERE NOT EXISTS (SELECT 1 FROM tasks t WHERE t.project_id = p.id) AND NOT archived LIMIT 1"},
		{"an archived project", "SELECT 'x' FROM projects WHERE archived LIMIT 1"},
		{"a failed run with a message", "SELECT 'x' FROM runs WHERE state = 'failed' AND failure_detail <> '' LIMIT 1"},
		{"a failed check with a message", "SELECT 'x' FROM checks WHERE outcome IN ('failed', 'error', 'timeout') AND detail <> '' LIMIT 1"},
		{"a runner that is online", "SELECT 'x' FROM runners WHERE last_seen_at > now() - interval '1 minute' LIMIT 1"},
		{"a runner that is offline", "SELECT 'x' FROM runners WHERE last_seen_at < now() - interval '1 day' LIMIT 1"},
		{"a runner that is refused", "SELECT 'x' FROM runners WHERE refused_until > now() LIMIT 1"},
		{"a runner that holds off a project with a long name", "SELECT 'x' FROM runner_project_refusals f JOIN projects p ON p.id = f.project_id WHERE f.refused_until > now() AND char_length(p.name) >= 60 AND position(' ' IN p.name) = 0 LIMIT 1"},
		{"a task that waits for a runner that is not ready", "SELECT 'x' FROM tasks t JOIN runners r ON r.id = t.runner_id WHERE r.not_ready_since IS NOT NULL AND t.step_status = 'waiting' LIMIT 1"},
		{"a limit pause", "SELECT 'x' FROM limit_pauses WHERE paused_until > now() LIMIT 1"},
		{"a task that waits for a person", "SELECT 'x' FROM tasks t JOIN human_requests h ON h.task_id = t.id AND h.closed_at IS NULL WHERE t.step_status = 'waiting_for_person' LIMIT 1"},
		{"a login that GitHub forbids", "SELECT 'x' FROM users WHERE github_id < 0 AND github_login LIKE '%\\_%' LIMIT 1"},
	} {
		if got := values(t, pool, c.query); len(got) == 0 {
			t.Errorf("no row: %s", c.name)
		}
	}
	if got := values(t, pool, "SELECT github_login FROM users WHERE github_id >= 0 OR github_login NOT LIKE 'demo\\_%'"); len(got) != 0 {
		t.Errorf("a user that is not a demo user: %v", got)
	}
}

// The tables that stay empty on purpose: people who sign in, files, the
// migrations, the orchestrator, which is off, and the tables of the old chats,
// which take no writes any more.
var emptyOnPurpose = []string{
	"task_publications", // The demo has no approved outgoing publication.
	"initiative_messages", "initiative_questions", "initiative_rounds", "initiative_turns",
	"initiative_version_projects", "initiative_versions", "initiatives", "login_attempts", "orchestrator", "orchestrator_authority", "run_recordings", "web_sessions",
}

func TestEveryTableHasRowsOrAReason(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	mustLoad(t, pool)

	tables := values(t, pool, "SELECT tablename FROM pg_tables WHERE schemaname = 'public' AND tablename <> 'goose_db_version' ORDER BY 1")
	if len(tables) < 30 {
		t.Fatalf("only %d tables: %v", len(tables), tables)
	}
	for _, table := range tables {
		if slices.Contains(emptyOnPurpose, table) {
			continue
		}
		if count(t, pool, table) == 0 {
			t.Errorf("the table %s has no demo rows: add some in demo.sql, or list it as empty on purpose", table)
		}
	}
}

func TestASecondLoadIsRefusedAndInsertsNothing(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	mustLoad(t, pool)
	tasks, comments := count(t, pool, "tasks"), count(t, pool, "comments")

	_, err := demodata.Load(t.Context(), pool, true)
	var notEmpty *demodata.NotEmptyError
	if !errors.As(err, &notEmpty) {
		t.Fatalf("second Load error = %v, want a NotEmptyError", err)
	}
	if !slices.Contains(notEmpty.Tables, "projects") || !slices.Contains(notEmpty.Tables, "tasks") {
		t.Errorf("the error names %v, want projects and tasks", notEmpty.Tables)
	}
	if got := count(t, pool, "tasks"); got != tasks {
		t.Errorf("tasks = %d after the refusal, want %d", got, tasks)
	}
	if got := count(t, pool, "comments"); got != comments {
		t.Errorf("comments = %d after the refusal, want %d", got, comments)
	}
}

func TestADatabaseWithOneProjectIsRefused(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO projects (name, repository_url, workflow_id)
		SELECT 'Mine', 'https://github.com/example-org/mine', id FROM workflows WHERE name = 'Default'`); err != nil {
		t.Fatalf("insert a project: %v", err)
	}

	_, err := demodata.Load(ctx, pool, true)
	var notEmpty *demodata.NotEmptyError
	if !errors.As(err, &notEmpty) {
		t.Fatalf("Load error = %v, want a NotEmptyError", err)
	}
	if diff := cmp.Diff([]string{"projects"}, notEmpty.Tables); diff != "" {
		t.Errorf("tables (-want +got):\n%s", diff)
	}
	for _, table := range []string{"users", "tasks", "runners", "comments"} {
		if got := count(t, pool, table); got != 0 {
			t.Errorf("%s has %d rows, want none", table, got)
		}
	}
}

func TestWithoutTheOptInNothingHappens(t *testing.T) {
	t.Parallel()
	pool := newPool(t)

	_, err := demodata.Load(t.Context(), pool, false)
	if !errors.Is(err, demodata.ErrDisabled) {
		t.Fatalf("Load error = %v, want ErrDisabled", err)
	}
	if got := count(t, pool, "projects"); got != 0 {
		t.Errorf("projects = %d, want none", got)
	}
	if !errors.Is(demodata.Enabled(false), demodata.ErrDisabled) || demodata.Enabled(true) != nil {
		t.Error("Enabled does not follow its argument")
	}
}

func TestAPersonThatSignedInDoesNotCount(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, github_id, github_login, name, avatar_url, created_at, updated_at)
		VALUES (uuidv7(), 583231, 'octocat', 'The Octocat', '', now(), now())`); err != nil {
		t.Fatalf("insert a user: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO web_sessions (id, token_hash, user_id, last_seen_at, expires_at, created_at, updated_at)
		SELECT uuidv7(), sha256('x'), id, now(), now() + interval '1 day', now(), now() FROM users`); err != nil {
		t.Fatalf("insert a web session: %v", err)
	}

	mustLoad(t, pool)
	if got := count(t, pool, "users"); got != 5 {
		t.Errorf("users = %d, want the 4 demo users and the real one", got)
	}
	if got := count(t, pool, "web_sessions"); got != 1 {
		t.Errorf("web_sessions = %d, want the one that was there", got)
	}
}

// A source is only its owner's to see, so a person who signed in before the
// load owns the demo sources, and else a demo person does.
func TestLoadGivesTheSourcesToThePerson(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name     string
		signedIn []string
		want     string
	}{
		{"nobody signed in", nil, "demo_anna"},
		{"the first who signed in", []string{"octocat", "hubot"}, "octocat"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pool := newPool(t)
			for i, login := range tt.signedIn {
				if _, err := pool.Exec(t.Context(), `INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at)
					VALUES (uuidv7(), $1, $2, '', now() + make_interval(secs => $3), now())`, i+1, login, i+1); err != nil {
					t.Fatalf("insert %s: %v", login, err)
				}
			}
			mustLoad(t, pool)
			got := values(t, pool, `SELECT DISTINCT u.github_login FROM users u
				JOIN (SELECT owner_user_id FROM sources UNION ALL SELECT owner_user_id FROM incoming_items) o ON o.owner_user_id = u.id`)
			if len(got) != 1 || got[0] != tt.want {
				t.Errorf("owners = %v, want %s", got, tt.want)
			}
		})
	}
}

func TestAnErrorRollsEverythingBack(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	ctx := t.Context()
	// An account budget is not in the guard, and the script inserts the same account: the insert
	// fails in the middle of the script, after the users and the provider accounts.
	if _, err := pool.Exec(ctx, "INSERT INTO account_budgets (account, daily_cost_micros) VALUES ('team-anthropic', 1)"); err != nil {
		t.Fatalf("insert a budget: %v", err)
	}

	if _, err := demodata.Load(ctx, pool, true); err == nil {
		t.Fatal("Load did not fail")
	}
	for _, table := range []string{"users", "provider_accounts", "projects", "tasks", "runners"} {
		if got := count(t, pool, table); got != 0 {
			t.Errorf("%s has %d rows after the error, want none", table, got)
		}
	}
	if got := count(t, pool, "account_budgets"); got != 1 {
		t.Errorf("account_budgets = %d, want the one row that was there", got)
	}
}

func TestTwoLoadsAtOnceInsertOnce(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	ctx := context.WithoutCancel(t.Context())

	errs := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := demodata.Load(ctx, pool, true)
			errs <- err
		}()
	}
	var failed int
	for range 2 {
		if err := <-errs; err != nil {
			var notEmpty *demodata.NotEmptyError
			if !errors.As(err, &notEmpty) {
				t.Errorf("unexpected error: %v", err)
			}
			failed++
		}
	}
	if failed != 1 {
		t.Errorf("%d loads were refused, want exactly one", failed)
	}
	if got := count(t, pool, "projects"); got != 5 {
		t.Errorf("projects = %d, want 5", got)
	}
}

// The page Usage of a test instance shows weeks with resets, a gap, and newest values that are those of
// the accounts.
func TestLoadFillsTheHistoryOfTheLimits(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	mustLoad(t, pool)
	now := time.Now()
	week := "week"
	got, err := activity.New(pool, 0).Limits(t.Context(), now.Add(-15*24*time.Hour), now, nil, &week, now)
	if err != nil {
		t.Fatalf("Limits: %v", err)
	}
	resets, gaps := map[string]int{}, map[string]int{}
	for _, a := range got.Accounts {
		spans := a.Windows[0].Spans
		for i := 1; i < len(spans); i++ {
			if spans[i].LeftPercent > spans[i-1].LeftPercent {
				resets[a.Account]++
			} else if spans[i].From.After(spans[i-1].To) {
				gaps[a.Account]++
			}
		}
	}
	if diff := cmp.Diff(map[string]int{"second-openai": 1, "team-anthropic": 2}, resets); diff != "" {
		t.Errorf("resets (-want +got):\n%s", diff)
	}
	if gaps["team-anthropic"] == 0 {
		t.Error("no gap in the week of team-anthropic")
	}
	if got := values(t, pool, `SELECT a.name || ' ' || l."window" FROM provider_account_limits l
		JOIN provider_accounts a ON a.id = l.account_id
		WHERE l.left_percent IS NOT NULL AND l.left_percent IS DISTINCT FROM (
			SELECT r.left_percent FROM provider_limit_readings r
			WHERE r.account_id = l.account_id AND r."window" = l."window" AND r.last_observed_at = l.observed_at)
		ORDER BY 1`); len(got) != 0 {
		t.Errorf("the newest reading differs from the account: %v", got)
	}
}

// The page Activity of a test instance shows every kind, a gap in the quota, a change of the slots and a
// finding.
func TestLoadFillsTheHoldUpsOfADay(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	mustLoad(t, pool)
	now := time.Now()
	store := activity.New(pool, 90*24*time.Hour)
	span := activity.Span{From: now.Add(-24 * time.Hour), To: now, Bucket: "1h"}

	tasks, err := store.TaskActivity(t.Context(), span, "UTC", nil, now)
	if err != nil {
		t.Fatalf("Tasks: %v", err)
	}
	kinds := map[gen.TaskActivityKind]bool{}
	for _, p := range tasks.Points {
		kinds[p.Kind] = true
	}
	if len(kinds) != 8 {
		t.Errorf("kinds = %v, want all eight", kinds)
	}

	resources, err := store.Resources(t.Context(), span, nil, nil, now)
	if err != nil {
		t.Fatalf("Resources: %v", err)
	}
	var gap, change bool
	for _, a := range resources.Accounts {
		if len(a.Points) < 24 {
			gap = true
		}
	}
	for _, r := range resources.Runners {
		seen := map[int]bool{}
		for _, p := range r.Points {
			if p.Slots != nil {
				seen[*p.Slots] = true
			}
		}
		change = change || len(seen) > 1
	}
	if !gap || !change {
		t.Errorf("gap in the quota = %t, change of the slots = %t, want both", gap, change)
	}

	reading, err := store.Reading(t.Context(), span, now)
	if err != nil {
		t.Fatalf("Reading: %v", err)
	}
	var keys []gen.ActivityFindingKey
	for _, f := range reading.Findings {
		keys = append(keys, f.Key)
	}
	if len(keys) == 0 || slices.Contains(keys, gen.ActivityFindingKeyTooLittleHistory) ||
		slices.Contains(keys, gen.ActivityFindingKeyNothingStandsOut) {
		t.Errorf("findings = %v, want at least one cause", keys)
	}
	t.Log(keys)
}
