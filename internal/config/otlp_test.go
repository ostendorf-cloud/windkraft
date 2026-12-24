// SPDX-License-Identifier: Elastic-2.0

package config_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/config"
)

func TestLoadOTLPMetrics(t *testing.T) {
	t.Parallel()

	const (
		general = "OTEL_EXPORTER_OTLP_ENDPOINT"
		metrics = "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT"
		proto   = "OTEL_EXPORTER_OTLP_PROTOCOL"
		mProto  = "OTEL_EXPORTER_OTLP_METRICS_PROTOCOL"
	)
	on := func(target string) config.OTLPMetrics { return config.OTLPMetrics{Enabled: true, Target: target} }

	tests := []struct {
		name    string
		env     map[string]string
		want    config.OTLPMetrics
		wantErr string
	}{
		{name: "without a variable"},
		{name: "empty values", env: map[string]string{general: " ", metrics: ""}},
		{name: "only the traces endpoint", env: map[string]string{"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": "http://traces:4318"}},
		{name: "a protocol without an endpoint", env: map[string]string{proto: "grpc"}},
		{name: "the general endpoint", env: map[string]string{general: "http://collector:4318"}, want: on("http://collector:4318")},
		{name: "the metrics endpoint", env: map[string]string{metrics: "https://user:hunter2@prom/api/v1/otlp/v1/metrics"}, want: on("https://prom")}, //nolint:gosec // an invented password that no error may hold
		{name: "the metrics endpoint wins", env: map[string]string{general: "not a url", metrics: "http://prom:9090"}, want: on("http://prom:9090")},
		{name: "http/protobuf", env: map[string]string{general: "http://c", proto: "http/protobuf"}, want: on("http://c")},
		{name: "the metrics protocol wins", env: map[string]string{general: "http://c", proto: "grpc", mProto: "http/protobuf"}, want: on("http://c")},
		{name: "no scheme", env: map[string]string{general: "user:hunter2@collector:4318"}, wantErr: general},
		{name: "no host", env: map[string]string{metrics: "http://:4318"}, wantErr: metrics},
		{name: "another scheme", env: map[string]string{general: "grpc://user:hunter2@c"}, wantErr: general}, //nolint:gosec // an invented password that no error may hold
		{name: "not a URL", env: map[string]string{general: "http://user:hunter2@[c"}, wantErr: general},
		{name: "grpc", env: map[string]string{general: "http://c", proto: "grpc"}, wantErr: proto + ": the server sends OTLP over HTTP only"},
		{name: "http/json", env: map[string]string{general: "http://c", mProto: "http/json"}, wantErr: mProto + ": the server sends OTLP over HTTP only"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			maps.Copy(env, tt.env)

			got, err := config.Load(lookup(env))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Load error = %v, want one with %q", err, tt.wantErr)
				}
				if strings.Contains(err.Error(), "hunter2") {
					t.Errorf("the error holds the password: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if diff := cmp.Diff(tt.want, got.OTLPMetrics); diff != "" {
				t.Errorf("OTLPMetrics mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
