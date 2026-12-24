// SPDX-License-Identifier: Elastic-2.0

// Package telemetry sends the metrics of the server over OTLP. It reads them
// from the Prometheus registry that also serves /metrics, so both ways hold
// the same names and labels.
package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	bridge "go.opentelemetry.io/contrib/bridges/prometheus"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"

	"github.com/ostendorf-cloud/windkraft/internal/config"
)

// FlushTimeout is the time the last export has when the server stops: 5
// seconds for the slowest read of the database and 3 to send.
const FlushTimeout = 8 * time.Second

// serviceName is the default of service.name.
const serviceName = "windkraft"

// Start sends the metrics of gatherer over OTLP in an interval, until the
// returned stop sends them one last time. Without an endpoint it does nothing.
// The OTEL_ variables set the endpoint, headers, interval, timeouts,
// compression and certificates.
//
// It sets the error handler and the logger of OpenTelemetry, which are global.
func Start(ctx context.Context, cfg config.OTLPMetrics, gatherer prometheus.Gatherer, logger *slog.Logger) (stop func(context.Context), err error) {
	return start(ctx, cfg, gatherer, logger, FlushTimeout)
}

func start(ctx context.Context, cfg config.OTLPMetrics, gatherer prometheus.Gatherer, logger *slog.Logger, flushTimeout time.Duration) (func(context.Context), error) {
	if !cfg.Enabled {
		return func(context.Context) {}, nil
	}
	logger = logger.With("target", cfg.Target)

	// What the libraries report themselves goes to the same log.
	otel.SetLogger(logr.FromSlogHandler(logger.Handler()))
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		if !errors.Is(err, context.Canceled) {
			logger.Warn("opentelemetry", "reason", reason(err))
		}
	}))

	// The order matters: OTEL_SERVICE_NAME and OTEL_RESOURCE_ATTRIBUTES win.
	// This must run before the SDK builds its default resource, which would
	// log a malformed value.
	res, err := resource.New(ctx,
		resource.WithService(),
		resource.WithAttributes(attribute.String("service.name", serviceName)),
		resource.WithFromEnv(),
	)
	if err != nil {
		// The error quotes the value of the variable.
		return nil, errors.New("OTEL_RESOURCE_ATTRIBUTES: must be a list like key=value,key=value")
	}

	otlp, err := otlpmetrichttp.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("build the OTLP exporter: %s", reason(err))
	}
	exp := &exporter{Exporter: otlp, logger: logger}
	reader := sdkmetric.NewPeriodicReader(exp, sdkmetric.WithProducer(
		bridge.NewMetricProducer(bridge.WithGatherer(&source{next: gatherer, logger: logger})),
	))
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(reader))

	return func(ctx context.Context) {
		// The context of the server is canceled when it stops.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), flushTimeout)
		defer cancel()
		// A failed export already has its line.
		if err := provider.Shutdown(ctx); err != nil && !exp.failing.Load() {
			logger.WarnContext(ctx, "stop the export of the metrics", "reason", reason(err))
		}
	}, nil
}

// exporter logs a failed export once per streak.
type exporter struct {
	sdkmetric.Exporter
	logger  *slog.Logger
	failing atomic.Bool
}

// Export sends the metrics. It returns no error, because the reader would log
// it a second time, with the URL and the answer of the collector.
func (e *exporter) Export(ctx context.Context, metrics *metricdata.ResourceMetrics) error {
	err := e.Exporter.Export(ctx, metrics)
	switch {
	case err == nil:
		e.failing.Store(false)
	case errors.Is(err, context.Canceled):
		// The server stops while an export runs.
	case !e.failing.Swap(true):
		e.logger.WarnContext(ctx, "export the metrics over OTLP", "reason", reason(err))
	}
	return nil
}

// source logs a failed read of the registry once per streak.
type source struct {
	next    prometheus.Gatherer
	logger  *slog.Logger
	failing atomic.Bool
}

// Gather returns no metrics and no error on a failure, because the bridge
// would report the error at every interval.
func (s *source) Gather() ([]*dto.MetricFamily, error) {
	families, err := s.next.Gather()
	if err != nil {
		if !s.failing.Swap(true) {
			s.logger.Warn("read the metrics for the export", "reason", reason(err))
		}
		return nil, nil
	}
	s.failing.Store(false)
	return families, nil
}
