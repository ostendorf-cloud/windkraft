// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
)

func ptrOf[T any](v T) *T { return &v }

func (e *env) sampleRows() int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), `SELECT count(*) FROM runner_samples WHERE runner_id = $1`, e.runnerID).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) heartbeat(c *client, m *wire.Metrics) {
	e.t.Helper()
	c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat, Metrics: m})
	recv(e.t, e.handled, "the heartbeat to be handled")
}

func goodMetrics() *wire.Metrics {
	return &wire.Metrics{
		CPUPercent: ptrOf(12.5), MemoryUsedBytes: ptrOf(int64(3 << 30)), MemoryTotalBytes: ptrOf(int64(16 << 30)),
		DiskUsedBytes: ptrOf(int64(40 << 30)), DiskTotalBytes: ptrOf(int64(200 << 30)), UptimeSeconds: ptrOf(int64(90)),
	}
}

func TestHeartbeatMetricsStoreOneSampleAMinute(t *testing.T) {
	e := newEnv(t)
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	if _, ok := e.hub.RunnerMetrics(e.runnerID); ok {
		t.Fatal("a runner that sent no metrics has some")
	}
	e.heartbeat(c, goodMetrics())
	m, ok := e.hub.RunnerMetrics(e.runnerID)
	if !ok || m.Name != "r1" || m.Sample.CPUPercent == nil || *m.Sample.CPUPercent != 12.5 || !m.At.Equal(e.clock.Now()) {
		t.Fatalf("latest = %+v, %v", m, ok)
	}
	if n := e.sampleRows(); n != 1 {
		t.Fatalf("rows after the first heartbeat = %d, want 1", n)
	}

	// Heartbeats within a minute replace the latest value and store nothing.
	for range 3 {
		e.clock.Advance(15 * time.Second)
		next := goodMetrics()
		next.CPUPercent = ptrOf(50.0)
		e.heartbeat(c, next)
	}
	if n := e.sampleRows(); n != 1 {
		t.Errorf("rows within a minute = %d, want 1", n)
	}
	if m, _ := e.hub.RunnerMetrics(e.runnerID); *m.Sample.CPUPercent != 50 {
		t.Errorf("latest cpu = %v, want 50", *m.Sample.CPUPercent)
	}

	e.clock.Advance(15 * time.Second)
	e.heartbeat(c, goodMetrics())
	if n := e.sampleRows(); n != 2 {
		t.Errorf("rows after a minute = %d, want 2", n)
	}
}

func TestMetricsAreGoneAfterDisconnectAndTheHistoryStays(t *testing.T) {
	e := newEnv(t)
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	e.heartbeat(c, goodMetrics())
	_ = c.ws.Close(1000, "bye")
	recv(t, e.reports.disconnected, "RunnerDisconnected")
	if _, ok := e.hub.RunnerMetrics(e.runnerID); ok {
		t.Error("the latest value stays after the disconnect")
	}
	if got := e.hub.AllRunnerMetrics(); len(got) != 0 {
		t.Errorf("all metrics = %+v, want none", got)
	}
	if n := e.sampleRows(); n != 1 {
		t.Errorf("rows after the disconnect = %d, want 1", n)
	}
}

func TestHeartbeatWithoutOrWithBadMetricsStillWorks(t *testing.T) {
	e := newEnv(t)
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	e.heartbeat(c, nil)
	e.heartbeat(c, &wire.Metrics{})
	if _, ok := e.hub.RunnerMetrics(e.runnerID); ok || e.sampleRows() != 0 {
		t.Error("an empty heartbeat produced metrics")
	}

	bad := &wire.Metrics{
		CPUPercent: ptrOf(250.0), MemoryUsedBytes: ptrOf(int64(10)), MemoryTotalBytes: ptrOf(int64(5)),
		DiskUsedBytes: ptrOf(int64(-1)), DiskTotalBytes: ptrOf(int64(100)), UptimeSeconds: ptrOf(int64(7)),
	}
	e.heartbeat(c, bad)
	m, ok := e.hub.RunnerMetrics(e.runnerID)
	if !ok {
		t.Fatal("the values that are fine were dropped as well")
	}
	s := m.Sample
	if s.CPUPercent != nil || s.MemoryUsedBytes != nil || s.MemoryTotalBytes != nil || s.DiskUsedBytes != nil ||
		s.DiskTotalBytes == nil || s.UptimeSeconds == nil {
		t.Errorf("sample = %+v, want only disk total and uptime", s)
	}

	// The connection is still open.
	e.heartbeat(c, goodMetrics())
}

func TestExpireUsageDeletesOldSamples(t *testing.T) {
	e := newEnvWith(t, 0, func(o *runnerhub.Options) { o.UsageRetention = 48 * time.Hour })
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	e.heartbeat(c, goodMetrics())
	e.clock.Advance(72 * time.Hour)
	e.heartbeat(c, goodMetrics())
	if n := e.sampleRows(); n != 2 {
		t.Fatalf("rows = %d, want 2", n)
	}
	if err := e.hub.ExpireUsage(t.Context()); err != nil {
		t.Fatalf("ExpireUsage: %v", err)
	}
	if n := e.sampleRows(); n != 1 {
		t.Errorf("rows after the expiry = %d, want 1", n)
	}
}

func TestMetricsCollectorGivesGaugesWithLabels(t *testing.T) {
	e := newEnv(t)
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	partial := goodMetrics()
	partial.DiskUsedBytes, partial.DiskTotalBytes = nil, nil
	e.heartbeat(c, partial)

	id := e.runnerID.String()
	want := `
# HELP windkraft_runner_cpu_usage_ratio CPU usage of the host of the runner, from 0 to 1.
# TYPE windkraft_runner_cpu_usage_ratio gauge
windkraft_runner_cpu_usage_ratio{runner="r1",runner_id="` + id + `"} 0.125
# HELP windkraft_runner_memory_total_bytes Memory of the host of the runner.
# TYPE windkraft_runner_memory_total_bytes gauge
windkraft_runner_memory_total_bytes{runner="r1",runner_id="` + id + `"} 1.7179869184e+10
# HELP windkraft_runner_memory_used_bytes Memory in use on the host of the runner.
# TYPE windkraft_runner_memory_used_bytes gauge
windkraft_runner_memory_used_bytes{runner="r1",runner_id="` + id + `"} 3.221225472e+09
# HELP windkraft_runner_uptime_seconds Seconds since the runner process started.
# TYPE windkraft_runner_uptime_seconds gauge
windkraft_runner_uptime_seconds{runner="r1",runner_id="` + id + `"} 90
`
	col := runnerhub.NewMetricsCollector(e.hub)
	if err := testutil.CollectAndCompare(col, strings.NewReader(want)); err != nil {
		t.Errorf("gauges differ: %v", err)
	}

	_ = c.ws.Close(1000, "bye")
	recv(t, e.reports.disconnected, "RunnerDisconnected")
	if n := testutil.CollectAndCount(col); n != 0 {
		t.Errorf("series after the disconnect = %d, want 0", n)
	}
}
