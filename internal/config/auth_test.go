// SPDX-License-Identifier: Elastic-2.0

package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/config"
)

func authEnv() map[string]string {
	env := validEnv()
	env["WINDKRAFT_ALLOWED_ORIGINS"] = "https://app.example.com"
	env["WINDKRAFT_ALLOWED_HOSTS"] = "api.example.com"
	env["WINDKRAFT_DATA_DIR"] = "/var/lib/windkraft"
	env["WINDKRAFT_GITHUB_CLIENT_ID"] = "Iv1.abc"
	env["WINDKRAFT_GITHUB_CLIENT_SECRET"] = "s3cret"
	env["WINDKRAFT_ALLOWED_LOGINS"] = "Octocat, hubot,octocat"
	env["WINDKRAFT_PUBLIC_API_URL"] = "https://api.example.com/"
	return env
}

func TestAPIBelowAPathPrefix(t *testing.T) {
	t.Parallel()

	env := authEnv()
	env["WINDKRAFT_PUBLIC_API_URL"] = "https://example.com/api/"
	env["WINDKRAFT_ALLOWED_ORIGINS"] = "https://example.com"
	env["WINDKRAFT_ALLOWED_HOSTS"] = "example.com"
	env["WINDKRAFT_WEB_PATH"] = "/app"
	got, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := got.ValidateServe(); err != nil {
		t.Fatalf("ValidateServe: %v", err)
	}
	// The server speaks /v1. The route in front of it removes /api. The registered callback keeps it.
	if got.Auth.CallbackURL() != "https://example.com/api/v1/auth/github/callback" {
		t.Errorf("callback = %q", got.Auth.CallbackURL())
	}
	if got.Auth.WebPath != "/app" {
		t.Errorf("web path = %q", got.Auth.WebPath)
	}
}

func TestWebPathMustBeAPath(t *testing.T) {
	t.Parallel()

	for _, bad := range []string{"app", "/app/", "/a b", "//x", "/../x", "https://example.com/app"} {
		env := authEnv()
		env["WINDKRAFT_WEB_PATH"] = bad
		if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "WEB_PATH") {
			t.Errorf("%q: error = %v", bad, err)
		}
	}
}

func TestAuthValues(t *testing.T) {
	t.Parallel()

	env := authEnv()
	env["WINDKRAFT_SESSION_LIFETIME"] = "48h"
	env["WINDKRAFT_SESSION_IDLE_TIMEOUT"] = "2h"
	env["WINDKRAFT_CLIENT_IP_HEADER"] = "cf-connecting-ip"
	got, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := got.ValidateServe(); err != nil {
		t.Fatalf("ValidateServe: %v", err)
	}
	a := got.Auth
	if diff := cmp.Diff([]string{"octocat", "hubot"}, a.AllowedLogins); diff != "" {
		t.Errorf("logins mismatch (-want +got):\n%s", diff)
	}
	if a.PublicURL != "https://api.example.com" || a.CallbackURL() != "https://api.example.com/v1/auth/github/callback" {
		t.Errorf("public URL = %q, callback = %q", a.PublicURL, a.CallbackURL())
	}
	if a.SessionLifetime != 48*time.Hour || a.SessionIdleTimeout != 2*time.Hour {
		t.Errorf("durations = %v, %v", a.SessionLifetime, a.SessionIdleTimeout)
	}
	if a.ClientIPHeader != "Cf-Connecting-Ip" {
		t.Errorf("header = %q", a.ClientIPHeader)
	}
	if a.SessionCookieName() != "__Host-session" || a.LoginCookieName("ab12") != "__Host-login-ab12" {
		t.Errorf("cookie names = %q, %q", a.SessionCookieName(), a.LoginCookieName("ab12"))
	}
	if !a.Allowed(1, "OCTOCAT") || a.Allowed(1, "mallory") {
		t.Error("Allowed ignores case wrongly")
	}
}

func TestAllowedGitHubIDs(t *testing.T) {
	t.Parallel()

	env := authEnv()
	delete(env, "WINDKRAFT_ALLOWED_LOGINS")
	env["WINDKRAFT_ALLOWED_GITHUB_IDS"] = "583231, 42,42"
	got, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := got.ValidateServe(); err != nil {
		t.Errorf("ValidateServe with IDs only: %v", err)
	}
	if diff := cmp.Diff([]int64{583231, 42}, got.Auth.AllowedGitHubIDs); diff != "" {
		t.Errorf("ids mismatch (-want +got):\n%s", diff)
	}
	if !got.Auth.Allowed(42, "anyone") || got.Auth.Allowed(43, "anyone") {
		t.Error("Allowed does not go by the ID")
	}
	for _, bad := range []string{"octocat", "-1", "0", "1.5", "007"} {
		env["WINDKRAFT_ALLOWED_GITHUB_IDS"] = bad
		if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "ALLOWED_GITHUB_IDS") {
			t.Errorf("%q: error = %v", bad, err)
		}
	}
}

func TestAuthRequiredForServe(t *testing.T) {
	t.Parallel()

	env := authEnv()
	for _, name := range []string{"GITHUB_CLIENT_ID", "GITHUB_CLIENT_SECRET", "ALLOWED_LOGINS", "PUBLIC_API_URL"} {
		delete(env, "WINDKRAFT_"+name)
	}
	cfg, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	err = cfg.ValidateServe()
	if err == nil {
		t.Fatal("ValidateServe succeeded without the sign-in settings")
	}
	for _, name := range []string{"GITHUB_CLIENT_ID", "GITHUB_CLIENT_SECRET", "ALLOWED_LOGINS", "PUBLIC_API_URL"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
}

func TestAuthSecretFromFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte("from-file\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	env := authEnv()
	delete(env, "WINDKRAFT_GITHUB_CLIENT_SECRET")
	env["WINDKRAFT_GITHUB_CLIENT_SECRET_FILE"] = path
	got, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Auth.GitHubClientSecret.Reveal() != "from-file" {
		t.Error("the secret was not read from the file")
	}
}

func TestAuthInvalid(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mutate  func(map[string]string)
		wantErr string
	}{
		{"bad login", func(e map[string]string) { e["WINDKRAFT_ALLOWED_LOGINS"] = "octo cat" }, "ALLOWED_LOGINS"},
		{"login with slash", func(e map[string]string) { e["WINDKRAFT_ALLOWED_LOGINS"] = "a/b" }, "ALLOWED_LOGINS"},
		{"public url with query", func(e map[string]string) { e["WINDKRAFT_PUBLIC_API_URL"] = "https://a.example.com/?x=1" }, "PUBLIC_API_URL"},
		{"public url without scheme", func(e map[string]string) { e["WINDKRAFT_PUBLIC_API_URL"] = "api.example.com" }, "PUBLIC_API_URL"},
		{"public url over http", func(e map[string]string) { e["WINDKRAFT_PUBLIC_API_URL"] = "http://api.example.com" }, "https"},
		{"session lifetime", func(e map[string]string) { e["WINDKRAFT_SESSION_LIFETIME"] = "forever" }, "SESSION_LIFETIME"},
		{"session lifetime too short", func(e map[string]string) { e["WINDKRAFT_SESSION_LIFETIME"] = "1s" }, "SESSION_LIFETIME"},
		{"idle longer than lifetime", func(e map[string]string) {
			e["WINDKRAFT_SESSION_LIFETIME"] = "1h"
			e["WINDKRAFT_SESSION_IDLE_TIMEOUT"] = "2h"
		}, "SESSION_IDLE_TIMEOUT"},
		{"token url over http to a public host", func(e map[string]string) {
			e["WINDKRAFT_ALLOWED_ORIGINS"] = "http://localhost:3000"
			e["WINDKRAFT_PUBLIC_API_URL"] = "http://localhost:8080"
			e["WINDKRAFT_INSECURE_COOKIES"] = "true"
			e["WINDKRAFT_GITHUB_TOKEN_URL"] = "http://github.example.com/token"
		}, "GITHUB_TOKEN_URL"},
		{"token url over http", func(e map[string]string) { e["WINDKRAFT_GITHUB_TOKEN_URL"] = "http://github.example.com/token" }, "GITHUB_TOKEN_URL"},
		{"user url not a url", func(e map[string]string) { e["WINDKRAFT_GITHUB_USER_URL"] = "nonsense" }, "GITHUB_USER_URL"},
		{"bad bool", func(e map[string]string) { e["WINDKRAFT_INSECURE_COOKIES"] = "maybe" }, "INSECURE_COOKIES"},
		{"bad client id", func(e map[string]string) { e["WINDKRAFT_GITHUB_CLIENT_ID"] = "a b" }, "GITHUB_CLIENT_ID"},
		{"bad header", func(e map[string]string) { e["WINDKRAFT_CLIENT_IP_HEADER"] = "X Forwarded" }, "CLIENT_IP_HEADER"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := authEnv()
			tt.mutate(env)
			_, err := config.Load(lookup(env))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Load error = %v, want it to contain %q", err, tt.wantErr)
			}
			if err != nil && strings.Contains(err.Error(), "s3cret") {
				t.Error("the error holds the client secret")
			}
		})
	}
}

func localEnv() map[string]string {
	env := authEnv()
	env["WINDKRAFT_ALLOWED_ORIGINS"] = "http://localhost:3000"
	env["WINDKRAFT_ALLOWED_HOSTS"] = "localhost"
	env["WINDKRAFT_PUBLIC_API_URL"] = "http://localhost:8080"
	env["WINDKRAFT_GITHUB_AUTHORIZE_URL"] = "http://localhost:8081/login/oauth/authorize"
	env["WINDKRAFT_GITHUB_TOKEN_URL"] = "http://github-stub:8081/login/oauth/access_token"
	env["WINDKRAFT_GITHUB_USER_URL"] = "http://github-stub:8081/user"
	env["WINDKRAFT_INSECURE_COOKIES"] = "true"
	return env
}

func TestInsecureCookiesOnLoopback(t *testing.T) {
	t.Parallel()

	got, err := config.Load(lookup(localEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Auth.SessionCookieName() != "windkraft_session" || got.Auth.LoginCookieName("x") != "windkraft_login-x" || !got.Auth.InsecureCookies {
		t.Errorf("auth = %+v", got.Auth)
	}
}

func TestInsecureCookiesRefusedOffLoopback(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		mutate func(map[string]string)
	}{
		{"one origin is public", func(e map[string]string) {
			e["WINDKRAFT_ALLOWED_ORIGINS"] = "http://localhost:3000,https://app.example.com"
		}},
		{"only origin is public", func(e map[string]string) { e["WINDKRAFT_ALLOWED_ORIGINS"] = "http://app.example.com" }},
		{"public api url is public", func(e map[string]string) { e["WINDKRAFT_PUBLIC_API_URL"] = "http://api.example.com" }},
		{"lookalike host", func(e map[string]string) { e["WINDKRAFT_ALLOWED_ORIGINS"] = "http://localhost.example.com" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := localEnv()
			tt.mutate(env)
			_, err := config.Load(lookup(env))
			if err == nil || !strings.Contains(err.Error(), "INSECURE_COOKIES") {
				t.Errorf("Load error = %v, want INSECURE_COOKIES refused", err)
			}
		})
	}
}

func TestLoopbackAddressesAreAccepted(t *testing.T) {
	t.Parallel()

	env := localEnv()
	env["WINDKRAFT_ALLOWED_ORIGINS"] = "http://127.0.0.1:3000,http://[::1]:3000,http://localhost:3000"
	env["WINDKRAFT_PUBLIC_API_URL"] = "http://127.0.0.1:8080"
	if _, err := config.Load(lookup(env)); err != nil {
		t.Errorf("Load: %v", err)
	}
}

func TestPlainHTTPHostsForGitHub(t *testing.T) {
	t.Parallel()

	tests := []struct {
		host string
		ok   bool
	}{
		{"github-stub:8081", true},
		{"stub", true},
		{"localhost:8081", true},
		{"127.0.0.1:8081", true},
		{"[::1]:8081", true},
		{"123:8081", false},
		{"1-2:8081", false},
		{"localhost.evil:8081", false},
		{"github.example.com", false},
		{"-stub", false},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			t.Parallel()
			env := localEnv()
			env["WINDKRAFT_GITHUB_TOKEN_URL"] = "http://" + tt.host + "/token"
			_, err := config.Load(lookup(env))
			if (err == nil) != tt.ok {
				t.Errorf("Load error = %v, want ok = %v", err, tt.ok)
			}
		})
	}
}

func TestRecordings(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env["WINDKRAFT_DATA_DIR"] = "/var/lib/windkraft"
	env["WINDKRAFT_RECORDING_RETENTION"] = "48h"
	got, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Recordings.DataDir != "/var/lib/windkraft" || got.Recordings.Retention != 48*time.Hour {
		t.Errorf("recordings = %+v", got.Recordings)
	}
	for _, bad := range []string{"soon", "1m", "-5h", "999999h"} {
		env["WINDKRAFT_RECORDING_RETENTION"] = bad
		if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "RECORDING_RETENTION") {
			t.Errorf("%q: error = %v", bad, err)
		}
	}
}

func TestUsageRetention(t *testing.T) {
	t.Parallel()

	env := validEnv()
	got, err := config.Load(lookup(env))
	if err != nil || got.Usage.Retention != 365*24*time.Hour {
		t.Fatalf("default: %+v, %v", got.Usage, err)
	}
	env["WINDKRAFT_USAGE_RETENTION"] = "48h"
	if got, err = config.Load(lookup(env)); err != nil || got.Usage.Retention != 48*time.Hour {
		t.Fatalf("48h: %+v, %v", got.Usage, err)
	}
	for _, ok := range []string{"1h", "87600h"} {
		env["WINDKRAFT_USAGE_RETENTION"] = ok
		if _, err := config.Load(lookup(env)); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"soon", "59m", "-5h", "87601h", "0"} {
		env["WINDKRAFT_USAGE_RETENTION"] = bad
		if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "USAGE_RETENTION") {
			t.Errorf("%q: error = %v", bad, err)
		}
	}
}
