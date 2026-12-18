// SPDX-License-Identifier: Elastic-2.0

package static

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// The kinds of path a request is counted under. The set is fixed, so the
// label stays bounded.
const (
	kindIndex    = "index"
	kindAsset    = "asset"
	kindConfig   = "config"
	kindHealth   = "health"
	kindNotFound = "not_found"
)

// Metrics holds the Prometheus metrics of the file server and their registry.
type Metrics struct {
	registry *prometheus.Registry
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

// NewMetrics creates the registry with the HTTP metrics and the Go and
// process collectors.
func NewMetrics() *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "windkraft_app_http_requests_total",
			Help: "HTTP requests of the app server by kind of path and status.",
		}, []string{"kind", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "windkraft_app_http_request_duration_seconds",
			Help:    "Duration of HTTP requests of the app server by kind of path.",
			Buckets: prometheus.DefBuckets,
		}, []string{"kind"}),
	}
	m.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.requests,
		m.duration,
	)
	return m
}

// Handler serves the metrics in the Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

func (m *Metrics) observe(urlPath string, status int, d time.Duration) {
	kind := pathKind(urlPath, status)
	m.requests.WithLabelValues(kind, strconv.Itoa(status)).Inc()
	m.duration.WithLabelValues(kind).Observe(d.Seconds())
}

// pathKind sorts a request into one of the fixed kinds.
func pathKind(urlPath string, status int) string {
	clean := cleanPath(urlPath)
	switch {
	case strings.HasSuffix(clean, healthPath):
		return kindHealth
	case strings.HasSuffix(clean, configPath):
		return kindConfig
	case status == http.StatusNotFound || status == http.StatusMethodNotAllowed:
		return kindNotFound
	case strings.HasPrefix(clean, "/"+hashedPrefix) || strings.Contains(lastSegment(clean), "."):
		return kindAsset
	default:
		return kindIndex
	}
}

func lastSegment(p string) string { return p[strings.LastIndex(p, "/")+1:] }

// NewMetricsServer builds the server of the metrics port.
func NewMetricsServer(addr string, m *Metrics) *http.Server {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", m.Handler())
	srv := NewServer(addr, mux)
	srv.WriteTimeout = 30 * time.Second
	return srv
}
