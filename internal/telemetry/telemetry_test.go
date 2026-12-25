// SPDX-License-Identifier: Elastic-2.0

package telemetry

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"

	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

// clearOTEL removes every inherited OTEL_ variable for the time of the test.
func clearOTEL(t *testing.T) {
	t.Helper()
	for _, entry := range os.Environ() {
		if name, value, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "OTEL_") {
			t.Setenv(name, value) // restores the value at the end
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// buffer is a log that several goroutines write.
type buffer struct {
	mu   sync.Mutex
	text strings.Builder
}

func (b *buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}

func (b *buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

func newLogger() (*slog.Logger, *buffer) {
	out := &buffer{}
	return slog.New(slog.NewJSONHandler(out, nil)), out
}

// receiver is a collector that keeps what it gets.
type receiver struct {
	*httptest.Server
	mu       sync.Mutex
	requests []*metricspb.MetricsData
}

// newReceiver starts a collector. answer returns the status of a request.
func newReceiver(t *testing.T, answer func(*http.Request) int) *receiver {
	t.Helper()
	r := &receiver{}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return // The client cut the request off, as the stop does with a running export.
		}
		if req.Header.Get("Content-Encoding") == "gzip" {
			zr, err := gzip.NewReader(bytes.NewReader(raw))
			if err != nil {
				t.Errorf("gzip: %v", err)
				return
			}
			if raw, err = io.ReadAll(zr); err != nil {
				t.Errorf("gzip: %v", err)
				return
			}
		}
		data := &metricspb.MetricsData{}
		if err := proto.Unmarshal(raw, data); err != nil {
			t.Errorf("read the request: %v", err)
		}
		r.mu.Lock()
		r.requests = append(r.requests, data)
		r.mu.Unlock()
		status := http.StatusOK
		if answer != nil {
			status = answer(req)
		}
		w.WriteHeader(status)
		if status != http.StatusOK {
			_, _ = io.WriteString(w, "answer-of-the-collector")
		}
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *receiver) received() []*metricspb.MetricsData {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.requests)
}

// enabled is the configuration of an export to the address.
func enabled(address string) config.OTLPMetrics {
	return config.OTLPMetrics{Enabled: true, Target: address}
}

func number(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

func line(name string, labels []string, value float64) string {
	sort.Strings(labels)
	return name + "{" + strings.Join(labels, ",") + "} " + number(value)
}

// scraped writes every series of a registry as one line.
func scraped(t *testing.T, families []*dto.MetricFamily) []string {
	t.Helper()
	var out []string
	for _, f := range families {
		for _, m := range f.GetMetric() {
			labels := func() []string {
				var l []string
				for _, p := range m.GetLabel() {
					l = append(l, p.GetName()+"="+p.GetValue())
				}
				return l
			}
			switch f.GetType() {
			case dto.MetricType_GAUGE:
				out = append(out, line(f.GetName(), labels(), m.GetGauge().GetValue()))
			case dto.MetricType_COUNTER:
				out = append(out, line(f.GetName(), labels(), m.GetCounter().GetValue()))
			case dto.MetricType_HISTOGRAM:
				h := m.GetHistogram()
				out = append(out, line(f.GetName()+"_count", labels(), float64(h.GetSampleCount())),
					line(f.GetName()+"_sum", labels(), h.GetSampleSum()))
				for _, b := range h.GetBucket() {
					out = append(out, line(f.GetName()+"_bucket", append(labels(), "le="+number(b.GetUpperBound())), float64(b.GetCumulativeCount())))
				}
			case dto.MetricType_SUMMARY:
				s := m.GetSummary()
				out = append(out, line(f.GetName()+"_count", labels(), float64(s.GetSampleCount())),
					line(f.GetName()+"_sum", labels(), s.GetSampleSum()))
				for _, q := range s.GetQuantile() {
					out = append(out, line(f.GetName(), append(labels(), "quantile="+number(q.GetQuantile())), q.GetValue()))
				}
			case dto.MetricType_UNTYPED, dto.MetricType_GAUGE_HISTOGRAM:
				t.Fatalf("metric %s has the type %s", f.GetName(), f.GetType())
			}
		}
	}
	sort.Strings(out)
	return out
}

// exported writes every series of a request the same way.
func exported(t *testing.T, data *metricspb.MetricsData) []string {
	t.Helper()
	labels := func(attributes []*commonpb.KeyValue) []string {
		var l []string
		for _, a := range attributes {
			l = append(l, a.GetKey()+"="+a.GetValue().GetStringValue())
		}
		return l
	}
	var out []string
	for _, rm := range data.GetResourceMetrics() {
		for _, sm := range rm.GetScopeMetrics() {
			for _, m := range sm.GetMetrics() {
				var points []*metricspb.NumberDataPoint
				points = append(points, m.GetGauge().GetDataPoints()...)
				points = append(points, m.GetSum().GetDataPoints()...)
				for _, p := range points {
					out = append(out, line(m.GetName(), labels(p.GetAttributes()), p.GetAsDouble()))
				}
				for _, p := range m.GetHistogram().GetDataPoints() {
					out = append(out, line(m.GetName()+"_count", labels(p.GetAttributes()), float64(p.GetCount())),
						line(m.GetName()+"_sum", labels(p.GetAttributes()), p.GetSum()))
					var sum uint64
					for i, bound := range p.GetExplicitBounds() {
						sum += p.GetBucketCounts()[i]
						out = append(out, line(m.GetName()+"_bucket", append(labels(p.GetAttributes()), "le="+number(bound)), float64(sum)))
					}
				}
				for _, p := range m.GetSummary().GetDataPoints() {
					out = append(out, line(m.GetName()+"_count", labels(p.GetAttributes()), float64(p.GetCount())),
						line(m.GetName()+"_sum", labels(p.GetAttributes()), p.GetSum()))
					for _, q := range p.GetQuantileValues() {
						out = append(out, line(m.GetName(), append(labels(p.GetAttributes()), "quantile="+number(q.GetQuantile())), q.GetValue()))
					}
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// snapshot keeps the first read of a registry, because the Go and process
// metrics change between two reads.
type snapshot struct {
	gatherer prometheus.Gatherer
	mu       sync.Mutex
	families []*dto.MetricFamily
	reads    int
}

func (s *snapshot) Gather() ([]*dto.MetricFamily, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	if s.families != nil {
		return s.families, nil
	}
	families, err := s.gatherer.Gather()
	s.families = families
	return families, err
}

// A stop cuts off a running export. The collector does not count that request
// and does not fail the test.
func TestReceiverSkipsACutOffRequest(t *testing.T) {
	r := newReceiver(t, nil)
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", r.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(conn, "POST / HTTP/1.1\r\nHost: collector\r\nContent-Length: 10\r\n\r\ncut"); err != nil {
		t.Fatal(err)
	}
	if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	// The answer comes after the handler is over.
	answer, err := io.ReadAll(conn)
	if err != nil || len(answer) == 0 {
		t.Fatalf("answer = %q, %v, want one", answer, err)
	}
	if n := len(r.received()); n != 0 {
		t.Errorf("%d requests, want 0", n)
	}
}

func TestEverythingArrivesUnchanged(t *testing.T) {
	clearOTEL(t)
	r := newReceiver(t, nil)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", r.URL)

	metrics := httpserver.NewMetrics()
	gauge := prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "windkraft_test_gauge", Help: "g"}, []string{"project", "empty"})
	gauge.WithLabelValues("a project", "").Set(3)
	counter := prometheus.NewCounter(prometheus.CounterOpts{Name: "windkraft_test_total", Help: "c"})
	counter.Add(7)
	histogram := prometheus.NewHistogram(prometheus.HistogramOpts{Name: "windkraft_test_seconds", Help: "h", Buckets: []float64{0.5, 30}})
	histogram.Observe(1)
	histogram.Observe(100)
	summary := prometheus.NewSummary(prometheus.SummaryOpts{Name: "windkraft_test_summary", Help: "s", Objectives: map[float64]float64{0.5: 0.05}})
	summary.Observe(2)
	metrics.Registry().MustRegister(gauge, counter, histogram, summary)
	source := &snapshot{gatherer: metrics.Registry()}

	logger, log := newLogger()
	stop, err := Start(t.Context(), enabled(r.URL), source, logger)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	stop(t.Context())

	requests := r.received()
	if len(requests) != 1 {
		t.Fatalf("%d requests, want 1; log: %s", len(requests), log)
	}
	want := scraped(t, source.families)
	if diff := cmp.Diff(want, exported(t, requests[0])); diff != "" {
		t.Errorf("series differ (-scrape +OTLP):\n%s", diff)
	}
	for _, name := range []string{"windkraft_test_gauge{empty=,project=a project} 3", "go_goroutines{}"} {
		if !slices.ContainsFunc(want, func(s string) bool { return strings.HasPrefix(s, name) }) {
			t.Errorf("the registry holds no %q", name)
		}
	}
}

func TestNothingWithoutAnEndpoint(t *testing.T) {
	clearOTEL(t)
	r := newReceiver(t, nil)
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", r.URL)
	cfg, err := config.Load(func(name string) (string, bool) {
		if name == "WINDKRAFT_DATABASE_URL" {
			return "postgres://db:5432/w", true
		}
		return os.LookupEnv(name)
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	source := &snapshot{gatherer: httpserver.NewMetrics().Registry()}

	logger, log := newLogger()
	stop, err := Start(t.Context(), cfg.OTLPMetrics, source, logger)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	stop(t.Context())

	if n := len(r.received()); n != 0 || source.reads != 0 || log.String() != "" {
		t.Errorf("requests = %d, reads = %d, log = %q, want nothing", n, source.reads, log)
	}
}

// secretEndpoint sets an endpoint with a password and a path, and a header
// with a token. It returns what no log line may hold.
func secretEndpoint(t *testing.T, address string) []string {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("user", "hunter2")
	u.Path = "/secret-path"
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", u.String())
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "Authorization=Bearer%20top-token")
	return []string{"hunter2", "secret-path", "top-token", "answer-of-the-collector"}
}

func assertNoSecret(t *testing.T, log string, secrets []string) {
	t.Helper()
	for _, secret := range secrets {
		if strings.Contains(log, secret) {
			t.Errorf("the log holds %q: %s", secret, log)
		}
	}
}

func TestOneLinePerStreak(t *testing.T) {
	clearOTEL(t)
	var mu sync.Mutex
	status := http.StatusBadRequest
	r := newReceiver(t, func(*http.Request) int {
		mu.Lock()
		defer mu.Unlock()
		return status
	})
	secrets := secretEndpoint(t, r.URL)
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "10")

	logger, log := newLogger()
	stop, err := Start(t.Context(), enabled(r.URL), httpserver.NewMetrics().Registry(), logger)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { stop(context.Background()) })

	// waitFor returns after further exports arrived and the one before the
	// last of them is over.
	waitFor := func(more int) {
		t.Helper()
		target := len(r.received()) + more
		deadline := time.After(10 * time.Second)
		for len(r.received()) < target {
			select {
			case <-deadline:
				t.Fatalf("no export; log: %s", log)
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	set := func(s int) {
		mu.Lock()
		status = s
		mu.Unlock()
	}
	lines := func() int { return strings.Count(log.String(), "export the metrics over OTLP") }

	waitFor(4)
	if got := lines(); got != 1 {
		t.Fatalf("%d lines while the exports fail, want 1: %s", got, log)
	}
	set(http.StatusOK)
	waitFor(3)
	set(http.StatusBadRequest)
	waitFor(4)
	if got := lines(); got != 2 {
		t.Errorf("%d lines after a success and new failures, want 2: %s", got, log)
	}
	assertNoSecret(t, log.String(), secrets)
	if !strings.Contains(log.String(), `"target":"`+r.URL+`"`) || !strings.Contains(log.String(), "400 Bad Request") {
		t.Errorf("the line lacks the target or the reason: %s", log)
	}
}

func TestSlowCollector(t *testing.T) {
	clearOTEL(t)
	release := make(chan struct{})
	arrived := make(chan struct{}, 100)
	r := newReceiver(t, func(*http.Request) int {
		arrived <- struct{}{}
		<-release
		return http.StatusOK
	})
	// Runs before the server closes.
	t.Cleanup(func() { close(release) })
	secrets := secretEndpoint(t, r.URL)
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "10")

	metrics := httpserver.NewMetrics()
	logger, log := newLogger()
	const limit = 200 * time.Millisecond
	stop, err := start(t.Context(), enabled(r.URL), metrics.Registry(), logger, limit)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	<-arrived

	scrape := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(scrape, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil))
	if scrape.Code != http.StatusOK {
		t.Errorf("/metrics = %d, want 200", scrape.Code)
	}

	// The context of the server is canceled already when it stops.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	begin := time.Now()
	stop(ctx)
	if took := time.Since(begin); took < limit || took > limit+2*time.Second {
		t.Errorf("stop took %s, want about %s", took, limit)
	}
	// The running export was canceled, which is no failure. The last one is.
	if got := strings.Count(log.String(), `"level":"WARN"`); got != 1 {
		t.Errorf("%d warnings, want 1: %s", got, log)
	}
	assertNoSecret(t, log.String(), secrets)
}

func TestUnreachableCollectorAtStop(t *testing.T) {
	clearOTEL(t)
	r := newReceiver(t, nil)
	secrets := secretEndpoint(t, r.URL)
	r.Close()

	logger, log := newLogger()
	stop, err := start(t.Context(), enabled(r.URL), httpserver.NewMetrics().Registry(), logger, time.Second)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	stop(t.Context())

	if got := strings.Count(log.String(), `"level":"WARN"`); got != 1 {
		t.Errorf("%d warnings, want 1: %s", got, log)
	}
	assertNoSecret(t, log.String(), secrets)
}

func TestFailedReadOfTheRegistry(t *testing.T) {
	clearOTEL(t)
	logger, log := newLogger()
	fail := true
	s := &source{logger: logger, next: prometheus.GathererFunc(func() ([]*dto.MetricFamily, error) {
		if fail {
			return []*dto.MetricFamily{{}}, errors.New(`duplicate series of "a project"`)
		}
		return nil, nil
	})}
	for _, failing := range []bool{true, true, false, true} {
		fail = failing
		if families, err := s.Gather(); families != nil || err != nil {
			t.Errorf("Gather = %v, %v, want nothing", families, err)
		}
	}
	if got := strings.Count(log.String(), "\n"); got != 2 {
		t.Errorf("%d lines, want 2: %s", got, log)
	}
	assertNoSecret(t, log.String(), []string{"a project"})
}

func TestReason(t *testing.T) {
	t.Parallel()
	const address = "https://user:hunter2@collector:4318/secret-path?key=top-token" //nolint:gosec // an invented password that must not reach the log
	tests := []struct {
		err  error
		want string
	}{
		{&url.Error{Op: "Post", URL: address, Err: errors.New("dial tcp: connection refused")}, "dial tcp: connection refused"},
		{errors.New("failed to send metrics to " + address + ": 400 Bad Request (body: top-token)"), "failed to send metrics to https://collector:4318: 400 Bad Request"},
		{errors.New("max retry time would elapse: retry-able request failure: body: top-token"), "max retry time would elapse: retry-able request failure"},
		{errors.New("OTLP partial success: top-token (3 metric data points rejected)"), "OTLP the collector rejected a part of the data"},
		{&url.Error{Op: "Post", URL: address, Err: errors.New(`net/http: HTTP/1.x transport connection broken: malformed HTTP response "top-token"`)}, "net/http: HTTP/1.x transport connection broken: malformed answer of the collector"},
		{errors.New(`failed to parse Location header "` + address + `"`), `failed to parse Location header "…"`},
	}
	for _, tt := range tests {
		if got := reason(tt.err); got != tt.want {
			t.Errorf("reason(%q) = %q, want %q", tt.err, got, tt.want)
		}
	}
}

func TestResource(t *testing.T) {
	tests := []struct{ name, variable, value, want string }{
		{name: "the default", want: "windkraft"},
		{name: "OTEL_SERVICE_NAME", variable: "OTEL_SERVICE_NAME", value: "other", want: "other"},
		{name: "OTEL_RESOURCE_ATTRIBUTES", variable: "OTEL_RESOURCE_ATTRIBUTES", value: "service.name=third", want: "third"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearOTEL(t)
			r := newReceiver(t, nil)
			t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", r.URL)
			if tt.variable != "" {
				t.Setenv(tt.variable, tt.value)
			}
			logger, _ := newLogger()
			stop, err := Start(t.Context(), enabled(r.URL), httpserver.NewMetrics().Registry(), logger)
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			stop(t.Context())

			requests := r.received()
			if len(requests) != 1 {
				t.Fatalf("%d requests, want 1", len(requests))
			}
			got := map[string]string{}
			for _, a := range requests[0].GetResourceMetrics()[0].GetResource().GetAttributes() {
				got[a.GetKey()] = a.GetValue().GetStringValue()
			}
			if got["service.name"] != tt.want || got["service.instance.id"] == "" {
				t.Errorf("resource = %v, want service.name %q and an instance ID", got, tt.want)
			}
		})
	}
}

func TestMalformedResourceAttributes(t *testing.T) {
	clearOTEL(t)
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "top-token")
	logger, log := newLogger()
	_, err := Start(t.Context(), enabled("http://collector"), prometheus.NewRegistry(), logger)
	if err == nil || !strings.Contains(err.Error(), "OTEL_RESOURCE_ATTRIBUTES") || strings.Contains(err.Error()+log.String(), "top-token") {
		t.Errorf("Start error = %v, log = %q: want the name of the variable and no value", err, log)
	}
}
