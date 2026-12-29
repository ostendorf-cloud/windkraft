// SPDX-License-Identifier: Elastic-2.0

// Package metrics holds the domain metrics of the server: tasks, runs, runners
// and wait times. The gauges are read from the database when Prometheus
// scrapes, so they are right with several server processes. The histograms
// are counted in the process that saw the event: sum them over the processes.
//
// No label carries a project, task, run or runner ID or name. The labels are
// state, step status, failure, attention reason, agent type, resolution and the
// reason of a return, which are bounded.
package metrics

import (
	"context"
	"log/slog"
	"slices"
	"sync/atomic"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/brief"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// scrapeTimeout bounds the queries of one scrape.
const scrapeTimeout = 5 * time.Second

// Domain holds the histograms the engine feeds and the scrape-time collector.
// It implements engine.Observer.
type Domain struct {
	briefBytes          prometheus.Histogram
	overruns            *prometheus.CounterVec
	runDuration         *prometheus.HistogramVec
	queueWait           *prometheus.HistogramVec
	personWait          *prometheus.HistogramVec
	orchestratorStarted *prometheus.CounterVec
	orchestratorEnded   *prometheus.CounterVec
	orchestratorBrief   prometheus.Histogram
	orchestratorTokens  *prometheus.CounterVec

	opinionRounds *prometheus.CounterVec
	reworkRounds  *prometheus.CounterVec
	logger        *slog.Logger
}

var (
	_ engine.Observer             = (*Domain)(nil)
	_ engine.OrchestratorObserver = (*Domain)(nil)
	_ engine.ReturnObserver       = (*Domain)(nil)
)

// NewDomain returns the histograms. Call Register to expose them.
func NewDomain(logger *slog.Logger) *Domain {
	if logger == nil {
		logger = slog.Default()
	}
	rework := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "windkraft_rework_rounds_total",
		Help: "Results that sent a task back to an earlier step, by reason: finding, red_check, conflict, other or not_recorded. Per process.",
	}, []string{"reason"})
	for _, reason := range returnReasons {
		rework.WithLabelValues(string(reason))
	}
	overruns := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "windkraft_brief_budget_overruns_total", Help: "Task briefs above a reporting threshold by section, including total. Per process."}, []string{"section"})
	for _, section := range []string{"rules", "instruction", "task", "return", "people", "result", "total"} {
		overruns.WithLabelValues(section)
	}
	return &Domain{
		overruns: overruns, briefBytes: prometheus.NewHistogram(prometheus.HistogramOpts{Name: "windkraft_brief_bytes", Help: "Server task brief size in bytes before runner notes. Per process.", Buckets: []float64{4000, 8000, 12000, 16000, 20000, 24000, brief.ServerBytes, 40000, 64000, 128000}}),
		logger:       logger,
		reworkRounds: rework,
		runDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "windkraft_run_duration_seconds",
			Help:    "Duration of runs that ended, by agent type and final state. Per process.",
			Buckets: []float64{30, 60, 120, 300, 600, 1200, 1800, 3600, 7200, 14400},
		}, []string{"agent_type", "state"}),
		queueWait: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "windkraft_queue_wait_seconds",
			Help:    "Time a task, an opinion run, a turn of the orchestrator or a usage review waited for a runner before its run started, by agent type. Per process.",
			Buckets: []float64{1, 5, 15, 30, 60, 120, 300, 600, 1200, 1800, 3600, 7200, 14400, 28800, 86400},
		}, []string{"agent_type"}),
		personWait: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "windkraft_person_wait_seconds",
			Help:    "Time a request waited for a person, without the time it waited for the orchestrator, by resolution. Per process.",
			Buckets: []float64{60, 300, 900, 1800, 3600, 7200, 14400, 28800, 86400, 172800, 345600, 604800},
		}, []string{"resolution"}),
		orchestratorStarted: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "windkraft_orchestrator_turn_runs_started_total",
			Help: "Runs that started for a turn of the orchestrator, by stage: sort or decide. A repeat of a failed run counts again. Per process.",
		}, []string{"stage"}),
		orchestratorEnded: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "windkraft_orchestrator_turns_finished_total",
			Help: "Turns of the orchestrator that ended, by stage, by source: built_in or external, and by end: done, failed or dropped. Per process.",
		}, []string{"stage", "source", "end"}),
		orchestratorBrief: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "windkraft_orchestrator_turn_brief_bytes",
			Help:    "Size of the input of a turn of the orchestrator, in bytes. Per process.",
			Buckets: []float64{4000, 8000, 12000, 16000, 24000, 32000, 40000, 48000, 60000, 72000, 80000, 96000},
		}),
		orchestratorTokens: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "windkraft_orchestrator_turn_tokens_total",
			Help: "Tokens of the runs of turns of the orchestrator, by kind: input, output or cache_read. Per process.",
		}, []string{"kind"}),
		opinionRounds: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "windkraft_opinion_rounds_finished_total",
			Help: "Rounds of opinions that ended, by state: done, failed or canceled. Per process.",
		}, []string{"state"}),
	}
}

// OrchestratorTurnStarted implements engine.OrchestratorObserver.
func (d *Domain) OrchestratorTurnStarted(stage string, bytes int) {
	d.orchestratorStarted.WithLabelValues(stage).Inc()
	d.orchestratorBrief.Observe(float64(bytes))
}

// OrchestratorTurnEnded implements engine.OrchestratorObserver.
func (d *Domain) OrchestratorTurnEnded(stage, source, end string) {
	d.orchestratorEnded.WithLabelValues(stage, source, end).Inc()
}

// OrchestratorTokens implements engine.OrchestratorObserver.
func (d *Domain) OrchestratorTokens(input, output, cacheRead int64) {
	d.orchestratorTokens.WithLabelValues("input").Add(float64(max(input, 0)))
	d.orchestratorTokens.WithLabelValues("output").Add(float64(max(output, 0)))
	d.orchestratorTokens.WithLabelValues("cache_read").Add(float64(max(cacheRead, 0)))
}

// OpinionRoundFinished implements engine.OpinionObserver.
func (d *Domain) OpinionRoundFinished(state string) { d.opinionRounds.WithLabelValues(state).Inc() }

// returnReasons are the values of the label reason of the rework rounds.
var returnReasons = []gen.ReturnReason{
	gen.ReturnReasonFinding, gen.ReturnReasonRedCheck, gen.ReturnReasonConflict, gen.ReturnReasonOther, gen.ReturnReasonNotRecorded,
}

// TaskReturned implements engine.ReturnObserver.
func (d *Domain) TaskReturned(reason string) {
	if !slices.Contains(returnReasons, gen.ReturnReason(reason)) {
		reason = string(gen.ReturnReasonOther)
	}
	d.reworkRounds.WithLabelValues(reason).Inc()
}

// RunEnded implements engine.Observer.
func (d *Domain) RunEnded(agentType, state string, dur time.Duration) {
	d.runDuration.WithLabelValues(agentType, state).Observe(dur.Seconds())
}

// RunStarted implements engine.Observer.
func (d *Domain) RunStarted(agentType string, queueWait time.Duration) {
	d.queueWait.WithLabelValues(agentType).Observe(queueWait.Seconds())
}

// PersonWaitEnded implements engine.Observer.
func (d *Domain) PersonWaitEnded(resolution string, dur time.Duration) {
	d.personWait.WithLabelValues(resolution).Observe(dur.Seconds())
}

// DescribeHistograms and CollectHistograms expose the histograms alone, for a
// test without a database.
func (d *Domain) DescribeHistograms(ch chan<- *prometheus.Desc) {
	d.runDuration.Describe(ch)
	d.queueWait.Describe(ch)
	d.personWait.Describe(ch)
	d.orchestratorStarted.Describe(ch)
	d.orchestratorEnded.Describe(ch)
	d.briefBytes.Describe(ch)
	d.overruns.Describe(ch)
	d.orchestratorBrief.Describe(ch)
	d.orchestratorTokens.Describe(ch)
	d.opinionRounds.Describe(ch)
	d.reworkRounds.Describe(ch)
}

// CollectHistograms is the other half of DescribeHistograms.
func (d *Domain) CollectHistograms(ch chan<- prometheus.Metric) {
	d.runDuration.Collect(ch)
	d.queueWait.Collect(ch)
	d.personWait.Collect(ch)
	d.orchestratorStarted.Collect(ch)
	d.orchestratorEnded.Collect(ch)
	d.briefBytes.Collect(ch)
	d.overruns.Collect(ch)
	d.orchestratorBrief.Collect(ch)
	d.orchestratorTokens.Collect(ch)
	d.opinionRounds.Collect(ch)
	d.reworkRounds.Collect(ch)
}

// Register adds the histograms and the scrape-time collector to the registry.
// connected lists the runners with a live connection in this process.
func (d *Domain) Register(reg prometheus.Registerer, pool *pgxpool.Pool, connected func() []engine.ConnectedRunner) {
	reg.MustRegister(d.briefBytes, d.overruns, d.runDuration, d.queueWait, d.personWait, d.orchestratorStarted, d.orchestratorEnded, d.orchestratorBrief, d.orchestratorTokens, d.opinionRounds, d.reworkRounds, newCollector(pool, connected, d.logger))
}

var (
	descTasks = prometheus.NewDesc("windkraft_tasks",
		"Tasks by state and step status. The step status is empty outside active.", []string{"state", "step_status"}, nil)
	descAttention = prometheus.NewDesc("windkraft_tasks_needing_attention",
		"Tasks that need attention, by reason.", []string{"reason"}, nil)
	descRuns = prometheus.NewDesc("windkraft_runs",
		"All stored runs by state and failure. The failure is empty except for failed runs. Use increase() for rates.",
		[]string{"state", "failure"}, nil)
	descRunners = prometheus.NewDesc("windkraft_runners",
		"Registered runners by enabled.", []string{"enabled"}, nil)
	descConnected = prometheus.NewDesc("windkraft_runners_connected",
		"Runners connected to this process. Sum it over the server processes.", nil, nil)
	descDisconnected = prometheus.NewDesc("windkraft_runners_disconnected",
		"Runners that take work and have had no connection for more than 10 minutes.", nil, nil)
	descOldest = prometheus.NewDesc("windkraft_oldest_waiting_task_age_seconds",
		"Age of the oldest active task in the step status, 0 when there is none.", []string{"step_status"}, nil)
	descScrapeError = prometheus.NewDesc("windkraft_metrics_scrape_error",
		"1 when the database could not be read for the last scrape.", nil, nil)
)

// collector reads the gauges from the database at scrape time.
type collector struct {
	pool      *pgxpool.Pool
	connected func() []engine.ConnectedRunner
	logger    *slog.Logger
	// failing is true while scrapes fail, so the log gets one line for a streak.
	failing atomic.Bool
}

func newCollector(pool *pgxpool.Pool, connected func() []engine.ConnectedRunner, logger *slog.Logger) *collector {
	return &collector{pool: pool, connected: connected, logger: logger}
}

// Describe implements prometheus.Collector.
func (c *collector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{descTasks, descAttention, descRuns, descRunners, descConnected, descDisconnected, descOldest, descScrapeError} {
		ch <- d
	}
}

// Collect implements prometheus.Collector.
func (c *collector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), scrapeTimeout)
	defer cancel()
	failed := 0.0
	if err := c.collect(ctx, ch); err != nil {
		failed = 1
		if !c.failing.Swap(true) {
			c.logger.Warn("metrics: read the database", "error", err)
		}
	} else {
		c.failing.Store(false)
	}
	ch <- prometheus.MustNewConstMetric(descScrapeError, prometheus.GaugeValue, failed)
	n := 0
	if c.connected != nil {
		n = len(c.connected())
	}
	ch <- prometheus.MustNewConstMetric(descConnected, prometheus.GaugeValue, float64(n))
}

// collect reads every query before it sends a metric, so a failed scrape
// sends no half-filled gauges.
func (c *collector) collect(ctx context.Context, ch chan<- prometheus.Metric) error {
	q := sqlcgen.New(c.pool)
	tasks, err := q.CountTasksByState(ctx)
	if err != nil {
		return err
	}
	attention, err := q.CountTasksNeedingAttention(ctx)
	if err != nil {
		return err
	}
	runs, err := q.CountRunsByState(ctx)
	if err != nil {
		return err
	}
	runners, err := q.CountRunnersByEnabled(ctx)
	if err != nil {
		return err
	}
	oldest, err := q.OldestWaitingTasks(ctx)
	if err != nil {
		return err
	}

	gauge := func(d *prometheus.Desc, v float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, labels...)
	}
	for _, r := range tasks {
		gauge(descTasks, float64(r.Total), r.State, r.StepStatus)
	}
	for _, r := range attention {
		gauge(descAttention, float64(r.Total), r.Reason)
	}
	for _, r := range runs {
		gauge(descRuns, float64(r.Total), r.State, r.Failure)
	}
	counts := map[bool]float64{false: 0, true: 0}
	disconnected := int64(0)
	for _, r := range runners {
		counts[r.Enabled] = float64(r.Total)
		disconnected += r.Disconnected
	}
	gauge(descRunners, counts[true], "true")
	gauge(descRunners, counts[false], "false")
	gauge(descDisconnected, float64(disconnected))
	ages := map[string]float64{"waiting": 0, "waiting_for_person": 0}
	for _, r := range oldest {
		ages[r.StepStatus] = max(r.AgeSeconds, 0)
	}
	for _, status := range []string{"waiting", "waiting_for_person"} {
		gauge(descOldest, ages[status], status)
	}
	return nil
}

// BriefBuilt counts server bytes and threshold crossings before runner additions.
func (d *Domain) BriefBuilt(size int, overruns []brief.Overrun) {
	d.briefBytes.Observe(float64(size))
	for _, o := range overruns {
		switch o.Section {
		case "rules", "instruction", "task", "return", "people", "result", "total":
			d.overruns.WithLabelValues(o.Section).Inc()
		}
	}
}
