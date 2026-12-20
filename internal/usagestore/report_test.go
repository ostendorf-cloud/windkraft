// SPDX-License-Identifier: Elastic-2.0

package usagestore_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// world seeds projects, runners and runs for the report tests.
type world struct {
	t        *testing.T
	pool     *pgxpool.Pool
	workflow uuid.UUID
	projects map[string]uuid.UUID
	tasks    map[string]uuid.UUID
	runners  map[string]uuid.UUID
	attempt  int
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, pool: newPool(t), projects: map[string]uuid.UUID{}, tasks: map[string]uuid.UUID{}, runners: map[string]uuid.UUID{}}
	w.workflow = w.insert(`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{}]}') RETURNING id`)
	return w
}

func (w *world) insert(sql string, args ...any) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.pool.QueryRow(w.t.Context(), sql, args...).Scan(&id); err != nil {
		w.t.Fatalf("seed %q: %v", sql, err)
	}
	return id
}

// runSpec describes a run to seed.
type runSpec struct {
	project, account, model string
	state                   string
	endedAt                 time.Time
	// usage is nil for a run that reported none.
	usage *usageSpec
}

type usageSpec struct {
	requests, costed, in, out, cacheRead, cacheWrite int64
	cost                                             int64
}

func (w *world) run(s runSpec) {
	w.t.Helper()
	if s.state == "" {
		s.state = "succeeded"
	}
	if _, ok := w.projects[s.project]; !ok {
		w.projects[s.project] = w.insert(`INSERT INTO projects (name, repository_url, workflow_id) VALUES ($1, $2, $3) RETURNING id`,
			s.project, "https://github.com/o/"+s.project, w.workflow)
		w.tasks[s.project] = w.insert(`INSERT INTO tasks (project_id, title, state, created_by) VALUES ($1, 'A task', 'new', 'agent') RETURNING id`, w.projects[s.project])
	}
	if _, ok := w.runners[s.account]; !ok {
		w.runners[s.account] = w.insert(`INSERT INTO runners (name, account, enabled, token_hash) VALUES ($1::text, $1::text, true, sha256(convert_to($1::text, 'UTF8'))) RETURNING id`, s.account)
	}
	w.attempt++
	session := w.insert(`INSERT INTO sessions (task_id, step_key, step_name, runner_id, agent_profile, agent_type, model, arguments)
		VALUES ($1, $2, 'Implement', $3, 'p', 'claude', $4, '{}') RETURNING id`,
		w.tasks[s.project], fmt.Sprintf("step%d", w.attempt), w.runners[s.account], s.model)
	var ended *time.Time
	if s.state != "starting" && s.state != "running" {
		ended = &s.endedAt
	}
	run := w.insert(`INSERT INTO runs (session_id, attempt, state, ended_at) VALUES ($1, 1, $2, $3) RETURNING id`, session, s.state, ended)
	if u := s.usage; u != nil {
		if _, err := w.pool.Exec(w.t.Context(), `UPDATE runs SET usage_requests = $2, usage_costed_requests = $3, usage_input_tokens = $4,
			usage_output_tokens = $5, usage_cache_read_tokens = $6, usage_cache_creation_tokens = $7, usage_cost_micros = $8 WHERE id = $1`,
			run, u.requests, u.costed, u.in, u.out, u.cacheRead, u.cacheWrite, u.cost); err != nil {
			w.t.Fatalf("seed usage: %v", err)
		}
	}
}

func day(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, time.UTC) }

func at(y int, m time.Month, d, h, minute int) time.Time {
	return time.Date(y, m, d, h, minute, 0, 0, time.UTC)
}

func u(requests, in, out, cost int64) *usageSpec {
	return &usageSpec{requests: requests, costed: requests, in: in, out: out, cacheRead: 10, cacheWrite: 20, cost: cost}
}

func seedReport(w *world) {
	w.run(runSpec{project: "alpha", account: "acc1", model: "m1", endedAt: at(2026, 12, 1, 10, 0), usage: u(2, 100, 50, 1_000_000)})
	w.run(runSpec{project: "alpha", account: "acc2", model: "m2", endedAt: at(2026, 12, 1, 23, 59), usage: u(1, 10, 5, 500_000)})
	w.run(runSpec{project: "beta", account: "acc1", model: "m1", endedAt: at(2026, 12, 2, 0, 0), usage: u(3, 30, 15, 250_000)})
	// Partial cost: one of two requests carries a cost.
	w.run(runSpec{project: "beta", account: "acc1", model: "m1", endedAt: at(2026, 12, 2, 8, 0), usage: &usageSpec{requests: 2, costed: 1, in: 4, out: 2, cost: 100_000}})
	// No usage, live runs and a run outside the range add nothing.
	w.run(runSpec{project: "alpha", account: "acc1", model: "m1", endedAt: at(2026, 12, 2, 9, 0)})
	w.run(runSpec{project: "alpha", account: "acc1", model: "m1", state: "running"})
	w.run(runSpec{project: "alpha", account: "acc1", model: "m1", endedAt: at(2026, 11, 30, 23, 59), usage: u(9, 9, 9, 9)})
}

func TestReportGroups(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	seedReport(w)
	store := usagestore.New(w.pool)
	from, to := day(12, 1), day(12, 3)

	type got struct {
		Day         string
		Key, Label  string
		Runs, Reqs  int64
		Costed      int64
		In, CostMic int64
	}
	rows := func(g usagestore.Group) []got {
		t.Helper()
		rep, err := store.Report(t.Context(), from, to, g)
		if err != nil {
			t.Fatalf("Report(%q): %v", g, err)
		}
		var out []got
		for _, r := range rep.Rows {
			out = append(out, got{r.Day.Format(time.DateOnly), r.Key, r.Label, r.Runs, r.Requests, r.CostedRequests, r.InputTokens, r.CostMicros})
		}
		return out
	}

	t.Run("by day", func(t *testing.T) {
		want := []got{
			{"2026-12-01", "", "", 2, 3, 3, 110, 1_500_000},
			{"2026-12-02", "", "", 2, 5, 4, 34, 350_000},
		}
		if d := cmp.Diff(want, rows(usagestore.GroupNone)); d != "" {
			t.Errorf("rows (-want +got):\n%s", d)
		}
	})
	t.Run("by project", func(t *testing.T) {
		g := rows(usagestore.GroupProject)
		if len(g) != 2 {
			t.Fatalf("rows = %+v, want 2", g)
		}
		if g[0].Day != "2026-12-01" || g[0].Label != "alpha" || g[0].Key != w.projects["alpha"].String() || g[0].Runs != 2 || g[0].CostMic != 1_500_000 {
			t.Errorf("first row = %+v", g[0])
		}
		if g[1].Day != "2026-12-02" || g[1].Label != "beta" || g[1].Key != w.projects["beta"].String() || g[1].Runs != 2 || g[1].Reqs != 5 || g[1].Costed != 4 {
			t.Errorf("beta row = %+v", g[1])
		}
	})
	t.Run("by account", func(t *testing.T) {
		g := rows(usagestore.GroupAccount)
		want := []got{
			{"2026-12-01", "acc1", "acc1", 1, 2, 2, 100, 1_000_000},
			{"2026-12-01", "acc2", "acc2", 1, 1, 1, 10, 500_000},
			{"2026-12-02", "acc1", "acc1", 2, 5, 4, 34, 350_000},
		}
		if d := cmp.Diff(want, g); d != "" {
			t.Errorf("rows (-want +got):\n%s", d)
		}
	})
	t.Run("by model", func(t *testing.T) {
		g := rows(usagestore.GroupModel)
		if len(g) != 3 || g[0].Key != "m1" || g[1].Key != "m2" || g[2].Key != "m1" || g[2].Day != "2026-12-02" {
			t.Errorf("rows = %+v", g)
		}
	})
	t.Run("totals", func(t *testing.T) {
		rep, err := store.Report(t.Context(), from, to, usagestore.GroupNone)
		if err != nil {
			t.Fatal(err)
		}
		want := usagestore.Sums{Runs: 4, Requests: 8, CostedRequests: 7, InputTokens: 144, OutputTokens: 72, CacheReadTokens: 30, CacheCreationTokens: 60, CostMicros: 1_850_000}
		if d := cmp.Diff(want, rep.Totals); d != "" {
			t.Errorf("totals (-want +got):\n%s", d)
		}
	})
}

func TestReportUTCDayBoundary(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	// The last minute of the day and the first of the next one fall on two days,
	// whatever the time zone of the database session.
	w.run(runSpec{project: "p", account: "a", model: "m", endedAt: at(2026, 12, 1, 23, 59), usage: u(1, 1, 1, 1)})
	w.run(runSpec{project: "p", account: "a", model: "m", endedAt: at(2026, 12, 2, 0, 0), usage: u(1, 1, 1, 1)})
	// The upper bound is exclusive.
	w.run(runSpec{project: "p", account: "a", model: "m", endedAt: at(2026, 12, 3, 0, 0), usage: u(1, 1, 1, 1)})
	if _, err := w.pool.Exec(t.Context(), `SET timezone = 'America/Los_Angeles'`); err != nil {
		t.Fatal(err)
	}
	rep, err := usagestore.New(w.pool).Report(t.Context(), day(12, 1), day(12, 3), usagestore.GroupNone)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Rows) != 2 || rep.Rows[0].Day != day(12, 1) || rep.Rows[1].Day != day(12, 2) {
		t.Errorf("rows = %+v, want 2026-12-01 and 2026-12-02", rep.Rows)
	}
}

func TestReportLimits(t *testing.T) {
	t.Parallel()
	store := usagestore.New(newPool(t))
	from := day(1, 1)
	for name, c := range map[string]struct {
		from, to time.Time
		group    usagestore.Group
	}{
		"empty":         {from, from, ""},
		"reversed":      {from.AddDate(0, 0, 1), from, ""},
		"too long":      {from, from.AddDate(0, 0, usagestore.MaxReportDays+1), ""},
		"unknown group": {from, from.AddDate(0, 0, 1), "runner"},
	} {
		if _, err := store.Report(t.Context(), c.from, c.to, c.group); !errors.Is(err, usagestore.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := store.Report(t.Context(), from, from.AddDate(0, 0, usagestore.MaxReportDays), ""); err != nil {
		t.Errorf("the longest range: %v", err)
	}
}

func TestBudgets(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	store := usagestore.New(w.pool)
	now := at(2026, 12, 20, 12, 0)

	w.run(runSpec{project: "p", account: "api", model: "m", endedAt: at(2026, 12, 1, 0, 0), usage: u(1, 1, 1, 3_000_000)})
	w.run(runSpec{project: "p", account: "api", model: "m", endedAt: at(2026, 12, 19, 0, 0), usage: u(1, 1, 1, 2_000_000)})
	// The month before, a run without cost and a run of another account do not count.
	w.run(runSpec{project: "p", account: "api", model: "m", endedAt: at(2026, 11, 30, 23, 59), usage: u(1, 1, 1, 7_000_000)})
	w.run(runSpec{project: "p", account: "api", model: "m", endedAt: at(2026, 12, 5, 0, 0)})
	w.run(runSpec{project: "p", account: "sub", model: "m", endedAt: at(2026, 12, 5, 0, 0), usage: u(1, 1, 1, 9_000_000)})

	if err := store.ReplaceBudgets(t.Context(), []usagestore.Budget{{Account: "sub", MonthlyMicros: 20_000_000}, {Account: "api", MonthlyMicros: 5_000_000}}); err != nil {
		t.Fatalf("ReplaceBudgets: %v", err)
	}
	got, err := store.Budgets(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	want := []usagestore.Budget{{Account: "api", MonthlyMicros: 5_000_000, SpentMicros: 5_000_000}, {Account: "sub", MonthlyMicros: 20_000_000, SpentMicros: 9_000_000}}
	if d := cmp.Diff(want, got); d != "" {
		t.Errorf("budgets (-want +got):\n%s", d)
	}
	over, err := store.OverBudget(t.Context(), now)
	if err != nil || !over["api"] || over["sub"] {
		t.Errorf("OverBudget = %v, %v, want only api", over, err)
	}
	// A new month starts at zero.
	over, err = store.OverBudget(t.Context(), at(2027, 1, 1, 0, 0))
	if err != nil || len(over) != 0 {
		t.Errorf("OverBudget in January = %v, %v, want none", over, err)
	}

	// Replacing drops the accounts that are not in the new list.
	if err := store.ReplaceBudgets(t.Context(), []usagestore.Budget{{Account: "api", MonthlyMicros: 6_000_000}}); err != nil {
		t.Fatal(err)
	}
	if got, _ = store.Budgets(t.Context(), now); len(got) != 1 || got[0].Account != "api" || got[0].MonthlyMicros != 6_000_000 {
		t.Errorf("budgets after the second replace = %+v", got)
	}
	if err := store.ReplaceBudgets(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if got, _ = store.Budgets(t.Context(), now); len(got) != 0 {
		t.Errorf("budgets after an empty list = %+v", got)
	}
}

func TestReplaceBudgetsRejects(t *testing.T) {
	t.Parallel()
	store := usagestore.New(newPool(t))
	keep := []usagestore.Budget{{Account: "keep", MonthlyMicros: 1}}
	if err := store.ReplaceBudgets(t.Context(), keep); err != nil {
		t.Fatal(err)
	}
	for name, list := range map[string][]usagestore.Budget{
		"duplicate":     {{Account: "a", MonthlyMicros: 1}, {Account: "a", MonthlyMicros: 2}},
		"zero":          {{Account: "a", MonthlyMicros: 0}},
		"negative":      {{Account: "a", MonthlyMicros: -1}},
		"upper case":    {{Account: "A", MonthlyMicros: 1}},
		"empty account": {{Account: "", MonthlyMicros: 1}},
		"too long":      {{Account: string(make([]byte, 61)), MonthlyMicros: 1}},
	} {
		if err := store.ReplaceBudgets(t.Context(), list); !errors.Is(err, usagestore.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	// A refused list changes nothing.
	got, err := store.Budgets(t.Context(), time.Now())
	if err != nil || len(got) != 1 || got[0].Account != "keep" {
		t.Errorf("budgets = %+v, %v, want the first list", got, err)
	}
}
