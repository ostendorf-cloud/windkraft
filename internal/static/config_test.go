// SPDX-License-Identifier: Elastic-2.0

package static_test

import (
	"log/slog"
	"net"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/static"
)

func lookupFrom(env map[string]string) static.Lookup {
	return func(name string) (string, bool) {
		v, ok := env[name]
		return v, ok
	}
}

func TestLoad(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		env     map[string]string
		want    static.Config
		wantErr string
	}{
		{
			name: "defaults",
			env:  map[string]string{"WINDKRAFT_APP_API_URL": "https://api.example.com"},
			want: static.Config{ListenAddr: ":3000", MetricsAddr: ":9091", Dir: "/public", APIURL: "https://api.example.com", LogLevel: slog.LevelInfo},
		},
		{
			name: "everything set",
			env: map[string]string{
				"WINDKRAFT_APP_LISTEN_ADDR":         "127.0.0.1:4000",
				"WINDKRAFT_APP_DIR":                 "/srv/app",
				"WINDKRAFT_APP_METRICS_LISTEN_ADDR": "127.0.0.1:4001",
				"WINDKRAFT_APP_API_URL":             "HTTP://API.Example.com:8080/",
				"WINDKRAFT_APP_BEHIND_TLS_PROXY":    "true",
				"WINDKRAFT_APP_LOG_LEVEL":           "debug",
			},
			want: static.Config{
				ListenAddr: "127.0.0.1:4000", MetricsAddr: "127.0.0.1:4001", Dir: "/srv/app", APIURL: "http://api.example.com:8080",
				BehindTLSProxy: true, LogLevel: slog.LevelDebug,
			},
		},
		{
			name: "site mode needs no API URL",
			env:  map[string]string{"WINDKRAFT_APP_MODE": "site"},
			want: static.Config{ListenAddr: ":3000", MetricsAddr: ":9091", Dir: "/public", Site: true, LogLevel: slog.LevelInfo},
		},
		{
			name: "site mode takes an API URL",
			env:  map[string]string{"WINDKRAFT_APP_MODE": "Site", "WINDKRAFT_APP_API_URL": "https://api.example.com/"},
			want: static.Config{ListenAddr: ":3000", MetricsAddr: ":9091", Dir: "/public", Site: true, APIURL: "https://api.example.com", LogLevel: slog.LevelInfo},
		},
		{
			name: "a docs address",
			env:  map[string]string{"WINDKRAFT_APP_API_URL": "https://a.example.com", "WINDKRAFT_APP_DOCS_URL": "HTTPS://Docs.Example.com/guide/"},
			want: static.Config{ListenAddr: ":3000", MetricsAddr: ":9091", Dir: "/public", APIURL: "https://a.example.com", DocsURL: "https://docs.example.com/guide", LogLevel: slog.LevelInfo},
		},
		{name: "a docs address with a query", env: map[string]string{"WINDKRAFT_APP_API_URL": "https://a.example.com", "WINDKRAFT_APP_DOCS_URL": "https://d.example.com/?x=1"}, wantErr: "WINDKRAFT_APP_DOCS_URL"},
		{name: "a docs address without a scheme", env: map[string]string{"WINDKRAFT_APP_API_URL": "https://a.example.com", "WINDKRAFT_APP_DOCS_URL": "docs.example.com"}, wantErr: "WINDKRAFT_APP_DOCS_URL"},
		{name: "unknown mode", env: map[string]string{"WINDKRAFT_APP_MODE": "wiki", "WINDKRAFT_APP_API_URL": "https://a.example.com"}, wantErr: "WINDKRAFT_APP_MODE: must be app or site"},
		{name: "API URL with a percent escape in the host", env: map[string]string{"WINDKRAFT_APP_API_URL": "https://a%2eexample.com"}, wantErr: "percent escape or a non-ASCII"},
		{name: "API URL with a non-ASCII host", env: map[string]string{"WINDKRAFT_APP_API_URL": "https://bücher.example"}, wantErr: "percent escape or a non-ASCII"},
		{
			name:    "metrics on the same address",
			env:     map[string]string{"WINDKRAFT_APP_API_URL": "https://a.example.com", "WINDKRAFT_APP_METRICS_LISTEN_ADDR": ":3000"},
			wantErr: "must differ",
		},
		{name: "no API URL", env: map[string]string{}, wantErr: "WINDKRAFT_APP_API_URL: is required"},
		{
			name: "API URL with a path",
			env:  map[string]string{"WINDKRAFT_APP_API_URL": "https://a.example.com/api/"},
			want: static.Config{ListenAddr: ":3000", MetricsAddr: ":9091", Dir: "/public", APIURL: "https://a.example.com/api", LogLevel: slog.LevelInfo},
		},
		{
			name: "a public URL with a path",
			env: map[string]string{
				"WINDKRAFT_APP_API_URL": "https://a.example.com", "WINDKRAFT_APP_PUBLIC_URL": "HTTPS://Example.com/app/",
				"WINDKRAFT_APP_WEBAPP_URL": "https://example.com/app",
			},
			want: static.Config{
				ListenAddr: ":3000", MetricsAddr: ":9091", Dir: "/public", APIURL: "https://a.example.com", LogLevel: slog.LevelInfo,
				PublicURL: "https://example.com/app", PublicOrigin: "https://example.com", BasePath: "/app", WebAppURL: "https://example.com/app",
			},
		},
		{name: "a public URL with a dot segment", env: map[string]string{"WINDKRAFT_APP_API_URL": "https://a.example.com", "WINDKRAFT_APP_PUBLIC_URL": "https://example.com/a/../b"}, wantErr: "WINDKRAFT_APP_PUBLIC_URL"},
		{name: "a public URL with a query", env: map[string]string{"WINDKRAFT_APP_API_URL": "https://a.example.com", "WINDKRAFT_APP_PUBLIC_URL": "https://example.com/?a=b"}, wantErr: "WINDKRAFT_APP_PUBLIC_URL"},
		{name: "a public URL with a percent escape in the path", env: map[string]string{"WINDKRAFT_APP_API_URL": "https://a.example.com", "WINDKRAFT_APP_PUBLIC_URL": "https://example.com/%2e%2e"}, wantErr: "WINDKRAFT_APP_PUBLIC_URL"},
		{name: "API URL without a scheme", env: map[string]string{"WINDKRAFT_APP_API_URL": "api.example.com"}, wantErr: "WINDKRAFT_APP_API_URL"},
		{name: "API URL that breaks the policy", env: map[string]string{"WINDKRAFT_APP_API_URL": "https://a.example.com; script-src *"}, wantErr: "WINDKRAFT_APP_API_URL"},
		{
			name:    "bad address",
			env:     map[string]string{"WINDKRAFT_APP_API_URL": "https://a.example.com", "WINDKRAFT_APP_LISTEN_ADDR": "nonsense"},
			wantErr: "WINDKRAFT_APP_LISTEN_ADDR",
		},
		{
			name:    "bad port",
			env:     map[string]string{"WINDKRAFT_APP_API_URL": "https://a.example.com", "WINDKRAFT_APP_LISTEN_ADDR": ":99999"},
			wantErr: "WINDKRAFT_APP_LISTEN_ADDR",
		},
		{
			name:    "bad level",
			env:     map[string]string{"WINDKRAFT_APP_API_URL": "https://a.example.com", "WINDKRAFT_APP_LOG_LEVEL": "loud"},
			wantErr: "WINDKRAFT_APP_LOG_LEVEL",
		},
		{
			name:    "bad bool",
			env:     map[string]string{"WINDKRAFT_APP_API_URL": "https://a.example.com", "WINDKRAFT_APP_BEHIND_TLS_PROXY": "maybe"},
			wantErr: "WINDKRAFT_APP_BEHIND_TLS_PROXY",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := static.Load(lookupFrom(tc.env))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want one with %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.want.PublicURL == "" {
				// The default is the local address with the port of the listen address.
				_, port, _ := net.SplitHostPort(tc.want.ListenAddr)
				tc.want.PublicURL = "http://localhost:" + port
				tc.want.PublicOrigin = tc.want.PublicURL
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("config differs (-want +got):\n%s", diff)
			}
		})
	}
}

func TestLoadListenAddr(t *testing.T) {
	t.Parallel()
	got, err := static.LoadListenAddr(lookupFrom(map[string]string{}))
	if err != nil || got != ":3000" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := static.LoadListenAddr(lookupFrom(map[string]string{"WINDKRAFT_APP_LISTEN_ADDR": "x"})); err == nil {
		t.Fatal("want an error for a bad address")
	}
}
