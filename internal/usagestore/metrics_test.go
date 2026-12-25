// SPDX-License-Identifier: Elastic-2.0

package usagestore_test

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

func TestCollector(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	now := time.Now().UTC()
	w.run(runSpec{project: "alpha", account: "api", model: "m1", startedAt: now.Add(-90 * time.Second), endedAt: now, usage: u(2, 100, 50, 1_500_000)})
	w.run(runSpec{project: "alpha", account: "api", model: "m1", state: "failed", endedAt: now, usage: u(1, 10, 5, 500_000)})
	w.run(runSpec{project: "alpha", account: "api", model: "m1", state: "running"})
	w.run(runSpec{project: "beta", account: "sub", model: "m2", endedAt: now})
	// A sorting of a message has no project and, here, no account.
	message := w.insert(`WITH m AS (INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at)
			VALUES (uuidv7(), 1, 'octocat', 'https://example.com/a.png', now(), now()) RETURNING id)
		INSERT INTO messages (body, created_by_user_id) SELECT 'm', id FROM m RETURNING id`)
	session := w.insert(`INSERT INTO sessions (message_id, step_key, step_name, runner_id, account, agent_type, model)
		VALUES ($1, 'sort', 'Sort', $2, 'api', 'claude', 'm3') RETURNING id`, message, w.runner)
	w.insert(`INSERT INTO runs (session_id, attempt, state, ended_at) VALUES ($1, 1, 'succeeded', $2) RETURNING id`, session, now)
	if err := usagestore.New(w.pool).ReplaceBudgets(t.Context(), []usagestore.Budget{{Account: "api", MonthlyMicros: ptr(10_000_000), DailyMicros: ptr(5_000_000)}}); err != nil {
		t.Fatal(err)
	}

	// A task that stopped at a limit.
	if _, err := w.pool.Exec(t.Context(), `UPDATE tasks SET state = 'needs_attention', attention_reason = 'limit_reached' WHERE id = $1`, w.tasks["alpha"]); err != nil {
		t.Fatal(err)
	}

	reg := prometheus.NewPedanticRegistry()
	reg.MustRegister(usagestore.NewCollector(w.pool, slog.New(slog.DiscardHandler)))

	want := `
# HELP windkraft_account_budget_daily_usd Daily budget of an account in estimated US dollars. Accounts without a daily budget have no series.
# TYPE windkraft_account_budget_daily_usd gauge
windkraft_account_budget_daily_usd{account="api"} 5
# HELP windkraft_account_budget_spent_today_usd Estimated cost in US dollars an account with a budget spent in the current UTC day.
# TYPE windkraft_account_budget_spent_today_usd gauge
windkraft_account_budget_spent_today_usd{account="api"} 2
# HELP windkraft_account_budget_spent_usd Estimated cost in US dollars an account with a budget spent in the current UTC month.
# TYPE windkraft_account_budget_spent_usd gauge
windkraft_account_budget_spent_usd{account="api"} 2
# HELP windkraft_account_budget_usd Monthly budget of an account in estimated US dollars. Accounts without a monthly budget have no series.
# TYPE windkraft_account_budget_usd gauge
windkraft_account_budget_usd{account="api"} 10
# HELP windkraft_run_cost_usd_total Estimated cost in US dollars at list price of the ended runs. windkraft estimates the cost an agent does not report. A run may have only part of its cost. The values come from the database.
# TYPE windkraft_run_cost_usd_total counter
windkraft_run_cost_usd_total{account="",agent_type="claude",model="m3",project=""} 0
windkraft_run_cost_usd_total{account="api",agent_type="claude",model="m1",project="alpha"} 2
windkraft_run_cost_usd_total{account="sub",agent_type="claude",model="m2",project="beta"} 0
# HELP windkraft_run_seconds_total Seconds between start and end of the ended runs that started. The values come from the database.
# TYPE windkraft_run_seconds_total counter
windkraft_run_seconds_total{account="",agent_type="claude",model="m3",project=""} 0
windkraft_run_seconds_total{account="api",agent_type="claude",model="m1",project="alpha"} 90
windkraft_run_seconds_total{account="sub",agent_type="claude",model="m2",project="beta"} 0
# HELP windkraft_run_tokens_total Tokens of the ended runs by type. The runner reports them with the end of a run. The values come from the database.
# TYPE windkraft_run_tokens_total counter
windkraft_run_tokens_total{account="",agent_type="claude",model="m3",project="",type="cache_creation"} 0
windkraft_run_tokens_total{account="",agent_type="claude",model="m3",project="",type="cache_read"} 0
windkraft_run_tokens_total{account="",agent_type="claude",model="m3",project="",type="input"} 0
windkraft_run_tokens_total{account="",agent_type="claude",model="m3",project="",type="output"} 0
windkraft_run_tokens_total{account="api",agent_type="claude",model="m1",project="alpha",type="cache_creation"} 40
windkraft_run_tokens_total{account="api",agent_type="claude",model="m1",project="alpha",type="cache_read"} 20
windkraft_run_tokens_total{account="api",agent_type="claude",model="m1",project="alpha",type="input"} 110
windkraft_run_tokens_total{account="api",agent_type="claude",model="m1",project="alpha",type="output"} 55
windkraft_run_tokens_total{account="sub",agent_type="claude",model="m2",project="beta",type="cache_creation"} 0
windkraft_run_tokens_total{account="sub",agent_type="claude",model="m2",project="beta",type="cache_read"} 0
windkraft_run_tokens_total{account="sub",agent_type="claude",model="m2",project="beta",type="input"} 0
windkraft_run_tokens_total{account="sub",agent_type="claude",model="m2",project="beta",type="output"} 0
# HELP windkraft_tasks_limit_reached Tasks that stopped at their cost, run or run time limit and wait for a person.
# TYPE windkraft_tasks_limit_reached gauge
windkraft_tasks_limit_reached{project="alpha"} 1
# HELP windkraft_usage_metrics_scrape_error 1 when the usage metrics could not be read from the database for this scrape, otherwise 0.
# TYPE windkraft_usage_metrics_scrape_error gauge
windkraft_usage_metrics_scrape_error 0
# HELP windkraft_runs_live Runs that are starting or running now.
# TYPE windkraft_runs_live gauge
windkraft_runs_live{account="",agent_type="claude",model="m3",project=""} 0
windkraft_runs_live{account="api",agent_type="claude",model="m1",project="alpha"} 1
windkraft_runs_live{account="sub",agent_type="claude",model="m2",project="beta"} 0
# HELP windkraft_runs_total Runs that ended by final state: succeeded, failed, stopped or lost.
# TYPE windkraft_runs_total counter
windkraft_runs_total{account="",agent_type="claude",model="m3",project="",state="succeeded"} 1
windkraft_runs_total{account="api",agent_type="claude",model="m1",project="alpha",state="failed"} 1
windkraft_runs_total{account="api",agent_type="claude",model="m1",project="alpha",state="succeeded"} 1
windkraft_runs_total{account="sub",agent_type="claude",model="m2",project="beta",state="succeeded"} 1
`
	if err := testutil.GatherAndCompare(reg, strings.NewReader(want)); err != nil {
		t.Error(err)
	}
}

func TestCollectorSaysItFailedAndEmitsNoUsageSeries(t *testing.T) {
	t.Parallel()
	pool := newPool(t)
	pool.Close()
	reg := prometheus.NewPedanticRegistry()
	reg.MustRegister(usagestore.NewCollector(pool, slog.New(slog.DiscardHandler)))
	want := `
# HELP windkraft_usage_metrics_scrape_error 1 when the usage metrics could not be read from the database for this scrape, otherwise 0.
# TYPE windkraft_usage_metrics_scrape_error gauge
windkraft_usage_metrics_scrape_error 1
`
	if err := testutil.GatherAndCompare(reg, strings.NewReader(want)); err != nil {
		t.Error(err)
	}
}
