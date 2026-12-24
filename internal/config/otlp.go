// SPDX-License-Identifier: Elastic-2.0

package config

import (
	"fmt"
	"net/url"
)

// OTLPMetrics holds what the server itself needs to know about the export of
// its metrics over OTLP. The libraries of OpenTelemetry read the endpoint,
// headers, interval and every other OTEL_ variable themselves.
type OTLPMetrics struct {
	// Enabled is true when an endpoint for the metrics is set.
	Enabled bool
	// Target is the scheme and host of the endpoint, for the log. It never
	// holds a credential or a path.
	Target string
}

// loadOTLPMetrics turns the export on when an endpoint is set. The errors name
// the variable and never quote the value: a URL can hold a password.
func loadOTLPMetrics(r *reader) OTLPMetrics {
	// The first variable that is set wins, as in the libraries.
	first := func(names ...string) (string, string) {
		for _, name := range names {
			if v := r.env(name); v != "" {
				return name, v
			}
		}
		return "", ""
	}
	name, endpoint := first("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", "OTEL_EXPORTER_OTLP_ENDPOINT")
	if endpoint == "" {
		return OTLPMetrics{}
	}
	out := OTLPMetrics{Enabled: true}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		r.errs = append(r.errs, fmt.Errorf("%s: must be an http:// or https:// URL with a host", name))
	} else {
		out.Target = u.Scheme + "://" + u.Host
	}
	if name, protocol := first("OTEL_EXPORTER_OTLP_METRICS_PROTOCOL", "OTEL_EXPORTER_OTLP_PROTOCOL"); protocol != "" && protocol != "http/protobuf" {
		r.errs = append(r.errs, fmt.Errorf("%s: the server sends OTLP over HTTP only, leave it empty or set http/protobuf", name))
	}
	return out
}
