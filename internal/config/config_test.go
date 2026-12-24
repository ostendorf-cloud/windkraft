// SPDX-License-Identifier: Elastic-2.0

package config_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/ostendorf-cloud/windkraft/internal/config"
)

func lookup(env map[string]string) config.Lookup {
	return func(name string) (string, bool) {
		v, ok := env[name]
		return v, ok
	}
}

func validEnv() map[string]string {
	return map[string]string{
		"WINDKRAFT_DATABASE_URL": "postgres://db:5432/w",
	}
}

func TestLoadDefaults(t *testing.T) {
	t.Parallel()

	got, err := config.Load(lookup(validEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := config.Config{
		ListenAddr:   ":8080",
		MetricsAddr:  ":9090",
		DatabaseURL:  "postgres://db:5432/w",
		DatabaseWait: time.Minute,
		LogLevel:     slog.LevelInfo,
		Recordings:   config.Recordings{Retention: config.DefaultRecordingRetention},
		Usage:        config.Usage{Retention: config.DefaultUsageRetention},
		Alert:        config.Alert{WaitThreshold: config.DefaultAlertWaitThreshold},
		Incoming: config.Incoming{
			GitHub: config.GitHubApp{APIURL: config.DefaultGitHubAPIURL},
			Linear: config.Linear{APIURL: config.DefaultLinearAPIURL},
		},
		GitHubChecksApp: config.GitHubChecksApp{APIURL: config.DefaultGitHubAPIURL},
		Auth: config.Auth{ //nolint:gosec // The URLs are public endpoints, not credentials.
			SessionLifetime:    config.DefaultSessionLifetime,
			SessionIdleTimeout: config.DefaultSessionIdleTimeout,
			GitHubAuthorizeURL: "https://github.com/login/oauth/authorize",
			GitHubTokenURL:     "https://github.com/login/oauth/access_token",
			GitHubUserURL:      "https://api.github.com/user",
		},
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("config mismatch (-want +got):\n%s", diff)
	}
}

func TestLoadValues(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env["WINDKRAFT_LISTEN_ADDR"] = "127.0.0.1:9000"
	env["WINDKRAFT_METRICS_ADDR"] = "127.0.0.1:9001"
	env["WINDKRAFT_ALLOWED_ORIGINS"] = "https://App.Example.com, http://localhost:3000/"
	env["WINDKRAFT_ALLOWED_HOSTS"] = "API.example.com,localhost:8080"
	env["WINDKRAFT_LOG_LEVEL"] = "debug"
	env["WINDKRAFT_DATA_DIR"] = "/var/lib/windkraft"
	env["WINDKRAFT_GITHUB_CLIENT_ID"] = "client"
	env["WINDKRAFT_GITHUB_CLIENT_SECRET"] = "secret"
	env["WINDKRAFT_ALLOWED_LOGINS"] = "Octocat"
	env["WINDKRAFT_PUBLIC_API_URL"] = "https://api.example.com"

	got, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if diff := cmp.Diff([]string{"https://app.example.com", "http://localhost:3000"}, got.AllowedOrigins); diff != "" {
		t.Errorf("origins mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"api.example.com", "localhost:8080"}, got.AllowedHosts); diff != "" {
		t.Errorf("hosts mismatch (-want +got):\n%s", diff)
	}
	if got.LogLevel != slog.LevelDebug || got.ListenAddr != "127.0.0.1:9000" || got.MetricsAddr != "127.0.0.1:9001" {
		t.Errorf("unexpected values: %+v", got)
	}
	if err := got.ValidateServe(); err != nil {
		t.Errorf("ValidateServe: %v", err)
	}
}

func TestLoadInvalid(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mutate  func(map[string]string)
		wantErr string
	}{
		{"missing database url", func(e map[string]string) { delete(e, "WINDKRAFT_DATABASE_URL") }, "WINDKRAFT_DATABASE_URL: is required"},
		{"wrong database scheme", func(e map[string]string) { e["WINDKRAFT_DATABASE_URL"] = "mysql://x" }, "not a valid PostgreSQL connection string"},
		{"bad listen address", func(e map[string]string) { e["WINDKRAFT_LISTEN_ADDR"] = "nonsense" }, "WINDKRAFT_LISTEN_ADDR"},
		{"same addresses", func(e map[string]string) { e["WINDKRAFT_METRICS_ADDR"] = ":8080" }, "must differ"},
		{"origin with path", func(e map[string]string) { e["WINDKRAFT_ALLOWED_ORIGINS"] = "https://a.example.com/app" }, "WINDKRAFT_ALLOWED_ORIGINS"},
		{"origin without scheme", func(e map[string]string) { e["WINDKRAFT_ALLOWED_ORIGINS"] = "a.example.com" }, "WINDKRAFT_ALLOWED_ORIGINS"},
		{"host with scheme", func(e map[string]string) { e["WINDKRAFT_ALLOWED_HOSTS"] = "https://a.example.com" }, "WINDKRAFT_ALLOWED_HOSTS"},
		{"origin with default https port", func(e map[string]string) { e["WINDKRAFT_ALLOWED_ORIGINS"] = "https://a.example.com:443" }, "default port"},
		{"origin with default http port", func(e map[string]string) { e["WINDKRAFT_ALLOWED_ORIGINS"] = "http://a.example.com:80" }, "default port"},
		{"origin with trailing dot", func(e map[string]string) { e["WINDKRAFT_ALLOWED_ORIGINS"] = "https://a.example.com." }, "trailing dot"},
		{"host with trailing dot", func(e map[string]string) { e["WINDKRAFT_ALLOWED_HOSTS"] = "a.example.com." }, "WINDKRAFT_ALLOWED_HOSTS"},
		{"host with path", func(e map[string]string) { e["WINDKRAFT_ALLOWED_HOSTS"] = "a.example.com/x" }, "WINDKRAFT_ALLOWED_HOSTS"},
		{"host with bad port", func(e map[string]string) { e["WINDKRAFT_ALLOWED_HOSTS"] = "a.example.com:99999" }, "WINDKRAFT_ALLOWED_HOSTS"},
		{"host with underscore", func(e map[string]string) { e["WINDKRAFT_ALLOWED_HOSTS"] = "a_b.example.com" }, "WINDKRAFT_ALLOWED_HOSTS"},
		{"host with leading hyphen", func(e map[string]string) { e["WINDKRAFT_ALLOWED_HOSTS"] = "-a.example.com" }, "WINDKRAFT_ALLOWED_HOSTS"},
		{"unclosed ipv6", func(e map[string]string) { e["WINDKRAFT_ALLOWED_HOSTS"] = "[::1" }, "WINDKRAFT_ALLOWED_HOSTS"},
		{"only a public vapid key", func(e map[string]string) { e["WINDKRAFT_VAPID_PUBLIC_KEY"] = "abc" }, "set both"},
		{"vapid keys without a subject", func(e map[string]string) {
			e["WINDKRAFT_VAPID_PUBLIC_KEY"], e["WINDKRAFT_VAPID_PRIVATE_KEY"] = "abc", "def"
		}, "WINDKRAFT_VAPID_SUBJECT"},
		{"alert url without a scheme", func(e map[string]string) { e["WINDKRAFT_ALERT_WEBHOOK_URL"] = "hooks.example.com/x" }, "WINDKRAFT_ALERT_WEBHOOK_URL"},
		{"alert url with another scheme", func(e map[string]string) { e["WINDKRAFT_ALERT_WEBHOOK_URL"] = "ftp://hooks.example.com/x" }, "http:// or https://"},
		{"alert secret without a url", func(e map[string]string) { e["WINDKRAFT_ALERT_WEBHOOK_SECRET"] = "s" }, "only allowed together"},
		{"alert threshold too short", func(e map[string]string) { e["WINDKRAFT_ALERT_WAIT_THRESHOLD"] = "30s" }, "WINDKRAFT_ALERT_WAIT_THRESHOLD"},
		{"alert threshold too long", func(e map[string]string) { e["WINDKRAFT_ALERT_WAIT_THRESHOLD"] = "169h" }, "WINDKRAFT_ALERT_WAIT_THRESHOLD"},
		{"alert threshold not a duration", func(e map[string]string) { e["WINDKRAFT_ALERT_WAIT_THRESHOLD"] = "soon" }, "WINDKRAFT_ALERT_WAIT_THRESHOLD"},
		{"bad log level", func(e map[string]string) { e["WINDKRAFT_LOG_LEVEL"] = "loud" }, "WINDKRAFT_LOG_LEVEL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			tt.mutate(env)
			_, err := config.Load(lookup(env))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Load error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestLoadVAPID(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env["WINDKRAFT_VAPID_PUBLIC_KEY"] = "public"
	env["WINDKRAFT_VAPID_PRIVATE_KEY"] = "private"
	env["WINDKRAFT_VAPID_SUBJECT"] = "mailto:ops@example.com"
	got, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !got.VAPID.Enabled() || got.VAPID.PublicKey != "public" || got.VAPID.PrivateKey.Reveal() != "private" {
		t.Errorf("VAPID = %+v", got.VAPID)
	}
	if strings.Contains(fmt.Sprint(got.VAPID), "private") {
		t.Error("the private key is printed")
	}
}

func TestLoadAlertDefaults(t *testing.T) {
	t.Parallel()

	got, err := config.Load(lookup(validEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Alert.WebhookURL.Reveal() != "" || got.Alert.WebhookSecret.Reveal() != "" || got.Alert.WaitThreshold != 15*time.Minute {
		t.Errorf("Alert = %+v", got.Alert)
	}
}

func TestLoadAlert(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	urlFile, secretFile := filepath.Join(dir, "url"), filepath.Join(dir, "secret")
	if err := os.WriteFile(urlFile, []byte("https://hooks.example.com/x?token=abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretFile, []byte("shh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := validEnv()
	env["WINDKRAFT_ALERT_WEBHOOK_URL_FILE"] = urlFile
	env["WINDKRAFT_ALERT_WEBHOOK_SECRET_FILE"] = secretFile
	env["WINDKRAFT_ALERT_WAIT_THRESHOLD"] = "1m"
	got, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Alert.WebhookURL.Reveal() != "https://hooks.example.com/x?token=abc" || got.Alert.WebhookSecret.Reveal() != "shh" || got.Alert.WaitThreshold != time.Minute {
		t.Errorf("Alert = %+v", got.Alert)
	}
	if s := fmt.Sprint(got.Alert); strings.Contains(s, "token=abc") || strings.Contains(s, "shh") {
		t.Errorf("a secret is printed: %s", s)
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	t.Parallel()

	_, err := config.Load(lookup(map[string]string{"WINDKRAFT_LOG_LEVEL": "loud", "WINDKRAFT_LISTEN_ADDR": "x"}))
	if err == nil {
		t.Fatal("Load succeeded")
	}
	for _, name := range []string{"DATABASE_URL", "LOG_LEVEL", "LISTEN_ADDR"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not mention %s", err, name)
		}
	}
}

func TestValidateServe(t *testing.T) {
	t.Parallel()

	cfg, err := config.Load(lookup(validEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	err = cfg.ValidateServe()
	if err == nil || !strings.Contains(err.Error(), "ALLOWED_ORIGINS") || !strings.Contains(err.Error(), "ALLOWED_HOSTS") || !strings.Contains(err.Error(), "DATA_DIR") {
		t.Errorf("ValidateServe = %v, want both settings named", err)
	}
}

// A pass of the scheduler holds one connection and needs a second one.
func TestValidateServeRefusesAPoolThatIsTooSmall(t *testing.T) {
	t.Parallel()
	for conns, refused := range map[string]bool{"": false, "?pool_max_conns=1": true, "?pool_max_conns=2": false} {
		env := validEnv()
		env["WINDKRAFT_DATABASE_URL"] = "postgres://user:s3cr3t@db/w" + conns
		cfg, err := config.Load(lookup(env))
		if err != nil {
			t.Fatalf("Load %q: %v", conns, err)
		}
		err = cfg.ValidateServe() // The other required settings are missing.
		if err == nil || strings.Contains(err.Error(), "pool_max_conns is 1, the server needs at least 2") != refused || strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("%q: ValidateServe = %v, refused = %v", conns, err, refused)
		}
	}
}

func TestSecretFromFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "db")
	if err := os.WriteFile(path, []byte("postgres://db/w?from=file\n"), 0o600); err != nil {
		t.Fatalf("write secret file: %v", err)
	}
	got, err := config.Load(lookup(map[string]string{"WINDKRAFT_DATABASE_URL_FILE": path}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.DatabaseURL.Reveal() != "postgres://db/w?from=file" {
		t.Errorf("secret from file was not read and trimmed")
	}
}

func TestSecretErrors(t *testing.T) {
	t.Parallel()

	t.Run("both set", func(t *testing.T) {
		t.Parallel()
		env := validEnv()
		env["WINDKRAFT_DATABASE_URL_FILE"] = "/x"
		if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "not both") {
			t.Errorf("Load error = %v, want 'not both'", err)
		}
	})
	t.Run("missing file", func(t *testing.T) {
		t.Parallel()
		_, err := config.Load(lookup(map[string]string{"WINDKRAFT_DATABASE_URL_FILE": "/does/not/exist"}))
		if err == nil || !strings.Contains(err.Error(), "WINDKRAFT_DATABASE_URL_FILE") {
			t.Errorf("Load error = %v, want the file setting named", err)
		}
	})
}

func TestSecretNeverPrints(t *testing.T) {
	t.Parallel()

	s := config.Secret("hunter2")
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("test", "secret", s)

	outputs := map[string]string{
		"%s":   s.String(),
		"%v":   fmt.Sprintf("%v", s),
		"%#v":  fmt.Sprintf("%#v", s),
		"slog": buf.String(),
	}
	for name, out := range outputs {
		if strings.Contains(out, "hunter2") {
			t.Errorf("%s leaks the secret: %s", name, out)
		}
	}
}

func TestValidHostsAccepted(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env["WINDKRAFT_ALLOWED_HOSTS"] = "localhost,127.0.0.1:8080,[::1],[::1]:8080,api-1.example.com:8443"
	got, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(got.AllowedHosts) != 5 {
		t.Errorf("hosts = %v", got.AllowedHosts)
	}
}

func TestBlankValueUsesDefault(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env["WINDKRAFT_LISTEN_ADDR"] = "   "
	env["WINDKRAFT_DATABASE_URL_FILE"] = "  "
	got, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.ListenAddr != ":8080" {
		t.Errorf("ListenAddr = %q, want the default", got.ListenAddr)
	}
}

func TestLoadListenAddrNeedsNoDatabase(t *testing.T) {
	t.Parallel()

	if got, err := config.LoadListenAddr(lookup(nil)); err != nil || got != ":8080" {
		t.Errorf("LoadListenAddr = %q, %v", got, err)
	}
	if _, err := config.LoadListenAddr(lookup(map[string]string{"WINDKRAFT_LISTEN_ADDR": "x"})); err == nil {
		t.Error("LoadListenAddr accepted a bad address")
	}
}

func TestConfigAsJSONHidesSecret(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env["WINDKRAFT_DATABASE_URL"] = "postgres://user:hunter2@db:5432/w"
	cfg, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	out, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if strings.Contains(string(out), "hunter2") || !strings.Contains(string(out), "[redacted]") {
		t.Errorf("config JSON = %s", out)
	}
}

func TestDatabaseWait(t *testing.T) {
	t.Parallel()

	got, err := config.Load(lookup(validEnv()))
	if err != nil || got.DatabaseWait.Seconds() != 60 {
		t.Fatalf("default = %v, %v", got.DatabaseWait, err)
	}
	env := validEnv()
	env["WINDKRAFT_DATABASE_WAIT"] = "0s"
	if got, err := config.Load(lookup(env)); err != nil || got.DatabaseWait != 0 {
		t.Errorf("0s = %v, %v", got.DatabaseWait, err)
	}
	for _, bad := range []string{"-1s", "soon", "11m"} {
		env["WINDKRAFT_DATABASE_WAIT"] = bad
		if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "DATABASE_WAIT") {
			t.Errorf("%q: error = %v", bad, err)
		}
	}
}

func TestShutdownDrainDelay(t *testing.T) {
	t.Parallel()

	got, err := config.Load(lookup(validEnv()))
	if err != nil || got.ShutdownDrainDelay != 0 {
		t.Fatalf("default = %v, %v", got.ShutdownDrainDelay, err)
	}
	env := validEnv()
	env["WINDKRAFT_SHUTDOWN_DRAIN_DELAY"] = "10s"
	if got, err := config.Load(lookup(env)); err != nil || got.ShutdownDrainDelay.Seconds() != 10 {
		t.Errorf("10s = %v, %v", got.ShutdownDrainDelay, err)
	}
	for _, bad := range []string{"-1s", "soon", "10m"} {
		env["WINDKRAFT_SHUTDOWN_DRAIN_DELAY"] = bad
		if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "SHUTDOWN_DRAIN_DELAY") {
			t.Errorf("%q: error = %v", bad, err)
		}
	}
}

func TestDemoDataIsOffUnlessAskedFor(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		value   string
		want    bool
		wantErr bool
	}{
		{"", false, false}, {"false", false, false}, {"true", true, false}, {"maybe", false, true},
	} {
		t.Run(c.value, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			if c.value != "" {
				env["WINDKRAFT_DEMO_DATA"] = c.value
			}
			got, err := config.Load(lookup(env))
			if (err != nil) != c.wantErr {
				t.Fatalf("Load error = %v, want error: %v", err, c.wantErr)
			}
			if err == nil && got.DemoData != c.want {
				t.Errorf("DemoData = %v, want %v", got.DemoData, c.want)
			}
		})
	}
}

func TestLoadInstance(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, label, color string
		want               config.Instance
		wantErr            string
	}{
		{name: "unset"},
		{name: "label alone", label: "stage", want: config.Instance{Label: "stage", Color: "gray"}},
		{name: "both", label: "stage", color: "orange", want: config.Instance{Label: "stage", Color: "orange"}},
		{name: "trimmed", label: "  dev \n", color: " red ", want: config.Instance{Label: "dev", Color: "red"}},
		{name: "20 characters", label: strings.Repeat("a", 20), want: config.Instance{Label: strings.Repeat("a", 20), Color: "gray"}},
		{name: "20 umlauts", label: strings.Repeat("ü", 20), want: config.Instance{Label: strings.Repeat("ü", 20), Color: "gray"}},
		{name: "21 characters", label: strings.Repeat("a", 21), wantErr: "WINDKRAFT_INSTANCE_LABEL: must have at most 20"},
		{name: "21 umlauts", label: strings.Repeat("ü", 21), wantErr: "WINDKRAFT_INSTANCE_LABEL: must have at most 20"},
		{name: "control character", label: "st\x1bage", wantErr: "WINDKRAFT_INSTANCE_LABEL: must hold printable"},
		{name: "not UTF-8", label: "st\xffage", wantErr: "WINDKRAFT_INSTANCE_LABEL: must hold printable"},
		{name: "unknown color", label: "stage", color: "pink", wantErr: "WINDKRAFT_INSTANCE_COLOR: must be one of gray"},
		{name: "color alone", color: "blue", wantErr: "WINDKRAFT_INSTANCE_COLOR: needs WINDKRAFT_INSTANCE_LABEL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			env["WINDKRAFT_INSTANCE_LABEL"], env["WINDKRAFT_INSTANCE_COLOR"] = tc.label, tc.color
			cfg, err := config.Load(lookup(env))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || cfg.Instance != tc.want {
				t.Errorf("instance = %+v, %v; want %+v", cfg.Instance, err, tc.want)
			}
		})
	}
}

func TestLoadResumeSessions(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		value string
		want  bool
	}{{"", false}, {"false", false}, {"true", true}, {"1", true}, {"no", false}} {
		env := validEnv()
		if tt.value != "" {
			env["WINDKRAFT_RESUME_SESSIONS"] = tt.value
		}
		got, err := config.Load(lookup(env))
		if err != nil {
			t.Fatalf("Load with %q: %v", tt.value, err)
		}
		if got.ResumeSessions != tt.want {
			t.Errorf("RESUME_SESSIONS=%q: ResumeSessions = %v, want %v", tt.value, got.ResumeSessions, tt.want)
		}
	}

	env := validEnv()
	env["WINDKRAFT_RESUME_SESSIONS"] = "sometimes"
	if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "RESUME_SESSIONS") {
		t.Errorf("a value that is no boolean: err = %v", err)
	}
}
