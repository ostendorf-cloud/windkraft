// SPDX-License-Identifier: Elastic-2.0

package usagestore

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// scrapeTimeout bounds the queries of one scrape.
const scrapeTimeout = 5 * time.Second

var (
	labels                                = []string{"project", "account", "agent_type", "model"}
	tokensDesc                            = prometheus.NewDesc("windkraft_run_tokens_total", "Tokens of the ended runs by type. The runner reports them with the end of a run. The values come from the database.", append(append([]string{}, labels...), "type"), nil)
	costDesc                              = prometheus.NewDesc("windkraft_run_cost_usd_total", "Estimated cost in US dollars at list price of the ended runs. windkraft estimates the cost an agent does not report. A run may have only part of its cost. The values come from the database.", labels, nil)
	runsDesc                              = prometheus.NewDesc("windkraft_runs_total", "Runs that ended by final state: succeeded, failed, stopped or lost.", append(append([]string{}, labels...), "state"), nil)
	liveDesc                              = prometheus.NewDesc("windkraft_runs_live", "Runs that are starting or running now.", labels, nil)
	errorDesc                             = prometheus.NewDesc("windkraft_usage_metrics_scrape_error", "1 when the usage metrics could not be read from the database for this scrape, otherwise 0.", nil, nil)
	runSecondsDesc                        = prometheus.NewDesc("windkraft_run_seconds_total", "Seconds between start and end of the ended runs that started. The values come from the database.", labels, nil)
	budgetDesc                            = prometheus.NewDesc("windkraft_account_budget_usd", "Monthly budget of an account in estimated US dollars. Accounts without a monthly budget have no series.", []string{"account"}, nil)
	budgetDaily                           = prometheus.NewDesc("windkraft_account_budget_daily_usd", "Daily budget of an account in estimated US dollars. Accounts without a daily budget have no series.", []string{"account"}, nil)
	budgetSpentToday                      = prometheus.NewDesc("windkraft_account_budget_spent_today_usd", "Estimated cost in US dollars an account with a budget spent in the current UTC day.", []string{"account"}, nil)
	limitReachedDesc                      = prometheus.NewDesc("windkraft_tasks_limit_reached", "Tasks that stopped at their cost, run or run time limit and wait for a person.", []string{"project"}, nil)
	budgetSpent                           = prometheus.NewDesc("windkraft_account_budget_spent_usd", "Estimated cost in US dollars an account with a budget spent in the current UTC month.", []string{"account"}, nil)
	tokenTypes                            = []string{"input", "output", "cache_read", "cache_creation"}
	liveStates                            = map[string]bool{"starting": true, "running": true}
	_                prometheus.Collector = (*Collector)(nil)
)

// Collector reads the usage metrics from the database on each scrape, so they
// survive a restart and agree between replicas. The labels are the current
// project name, the account, the agent type and the model of the session: no
// id of a task or a run.
type Collector struct {
	pool   *pgxpool.Pool
	store  *Store
	logger *slog.Logger
}

// NewCollector returns a collector on a pool.
func NewCollector(pool *pgxpool.Pool, logger *slog.Logger) *Collector {
	if logger == nil {
		logger = slog.Default()
	}
	return &Collector{pool: pool, store: New(pool), logger: logger}
}

// Describe sends the descriptions of the metrics.
func (c *Collector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{tokensDesc, costDesc, runSecondsDesc, runsDesc, liveDesc, budgetDesc, budgetSpent, budgetDaily, budgetSpentToday, limitReachedDesc, errorDesc} {
		ch <- d
	}
}

// Collect runs the queries and sends the metrics. On an error it logs and
// sends no usage series, so a failed scrape is not read as a drop to zero. The
// gauge windkraft_usage_metrics_scrape_error says whether the scrape failed.
func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), scrapeTimeout)
	defer cancel()
	metrics, err := c.collect(ctx)
	if err != nil {
		c.logger.ErrorContext(ctx, "collect the usage metrics", "error", err)
		ch <- prometheus.MustNewConstMetric(errorDesc, prometheus.GaugeValue, 1)
		return
	}
	ch <- prometheus.MustNewConstMetric(errorDesc, prometheus.GaugeValue, 0)
	for _, m := range metrics {
		ch <- m
	}
}

func (c *Collector) collect(ctx context.Context) ([]prometheus.Metric, error) {
	q := sqlcgen.New(c.pool)
	usageRows, err := q.UsageMetrics(ctx)
	if err != nil {
		return nil, err
	}
	runRows, err := q.RunCountsForMetrics(ctx)
	if err != nil {
		return nil, err
	}
	limitRows, err := q.LimitReachedTasksByProject(ctx)
	if err != nil {
		return nil, err
	}
	budgets, err := c.store.Budgets(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	var out []prometheus.Metric
	add := func(d *prometheus.Desc, t prometheus.ValueType, v float64, l ...string) {
		out = append(out, prometheus.MustNewConstMetric(d, t, v, l...))
	}
	for _, r := range usageRows {
		l := []string{r.Project, r.Account, r.AgentType, r.Model}
		values := [...]int64{r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheCreationTokens}
		for i, ty := range tokenTypes {
			add(tokensDesc, prometheus.CounterValue, float64(values[i]), append(append([]string{}, l...), ty)...)
		}
		add(costDesc, prometheus.CounterValue, usd(r.CostMicros), l...)
		add(runSecondsDesc, prometheus.CounterValue, r.RunSeconds, l...)
	}
	type key struct{ project, account, agentType, model string }
	live := map[key]int64{}
	var keys []key // the groups in the order of the rows, each once
	for _, r := range runRows {
		k := key{r.Project, r.Account, r.AgentType, r.Model}
		if _, seen := live[k]; !seen {
			live[k] = 0
			keys = append(keys, k)
		}
		if liveStates[r.State] {
			live[k] += r.Runs
			continue
		}
		add(runsDesc, prometheus.CounterValue, float64(r.Runs), r.Project, r.Account, r.AgentType, r.Model, r.State)
	}
	for _, k := range keys {
		add(liveDesc, prometheus.GaugeValue, float64(live[k]), k.project, k.account, k.agentType, k.model)
	}
	for _, b := range budgets {
		if b.MonthlyMicros != nil {
			add(budgetDesc, prometheus.GaugeValue, usd(*b.MonthlyMicros), b.Account)
			add(budgetSpent, prometheus.GaugeValue, usd(b.SpentMicros), b.Account)
		}
		if b.DailyMicros != nil {
			add(budgetDaily, prometheus.GaugeValue, usd(*b.DailyMicros), b.Account)
			add(budgetSpentToday, prometheus.GaugeValue, usd(b.SpentTodayMicros), b.Account)
		}
	}
	for _, r := range limitRows {
		add(limitReachedDesc, prometheus.GaugeValue, float64(r.Tasks), r.Project)
	}
	return out, nil
}
