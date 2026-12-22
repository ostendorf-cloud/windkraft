// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// MetricsCollector exposes the latest sample of each connected runner as
// gauges. A value the runner did not send, and a runner that is not connected,
// have no series.
type MetricsCollector struct {
	hub    *Hub
	cpu    *prometheus.Desc
	memUse *prometheus.Desc
	memTot *prometheus.Desc
	dskUse *prometheus.Desc
	dskTot *prometheus.Desc
	uptime *prometheus.Desc
	refuse *prometheus.Desc
	signed *prometheus.Desc
}

// NewMetricsCollector returns a collector over the metrics of a hub.
func NewMetricsCollector(h *Hub) *MetricsCollector {
	labels := []string{"runner_id", "runner"}
	desc := func(name, help string) *prometheus.Desc {
		return prometheus.NewDesc("windkraft_runner_"+name, help, labels, nil)
	}
	return &MetricsCollector{
		hub:    h,
		cpu:    desc("cpu_usage_ratio", "CPU usage of the host of the runner, from 0 to 1."),
		memUse: desc("memory_used_bytes", "Memory in use on the host of the runner."),
		memTot: desc("memory_total_bytes", "Memory of the host of the runner."),
		dskUse: desc("disk_used_bytes", "Used bytes of the volume of the workspace directory of the runner."),
		dskTot: desc("disk_total_bytes", "Size of the volume of the workspace directory of the runner."),
		uptime: desc("uptime_seconds", "Seconds since the runner process started."),
		refuse: prometheus.NewDesc("windkraft_runner_refused_runs_total",
			"Runs a runner refused to start because its host or the repository failed the preflight. Per process.", []string{"runner"}, nil),
		signed: prometheus.NewDesc("windkraft_runner_signed_in",
			"Whether the host of the runner is signed in to an agent program: 1 or 0. No series while the state is unknown.", []string{"runner", "agent_type", "account"}, nil),
	}
}

// Describe implements prometheus.Collector.
func (c *MetricsCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{c.cpu, c.memUse, c.memTot, c.dskUse, c.dskTot, c.uptime, c.refuse, c.signed} {
		ch <- d
	}
}

// Collect implements prometheus.Collector.
func (c *MetricsCollector) Collect(ch chan<- prometheus.Metric) {
	for name, n := range c.hub.refusedCounts() {
		ch <- prometheus.MustNewConstMetric(c.refuse, prometheus.CounterValue, n, name)
	}
	for _, s := range c.hub.SignInStatuses() {
		switch s.State {
		case wire.SignedIn:
			ch <- prometheus.MustNewConstMetric(c.signed, prometheus.GaugeValue, 1, s.Runner, s.AgentType, s.Account)
		case wire.SignedOut:
			ch <- prometheus.MustNewConstMetric(c.signed, prometheus.GaugeValue, 0, s.Runner, s.AgentType, s.Account)
		}
	}
	for _, m := range c.hub.AllRunnerMetrics() {
		id, name := m.RunnerID.String(), m.Name
		gauge := func(d *prometheus.Desc, v float64) {
			ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, id, name)
		}
		s := m.Sample
		if s.CPUPercent != nil {
			gauge(c.cpu, *s.CPUPercent/100)
		}
		for _, g := range []struct {
			d *prometheus.Desc
			v *int64
		}{
			{c.memUse, s.MemoryUsedBytes},
			{c.memTot, s.MemoryTotalBytes},
			{c.dskUse, s.DiskUsedBytes},
			{c.dskTot, s.DiskTotalBytes},
			{c.uptime, s.UptimeSeconds},
		} {
			if g.v != nil {
				gauge(g.d, float64(*g.v))
			}
		}
	}
}
