// SPDX-License-Identifier: Elastic-2.0

package config

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"
)

func checksKeyPEM(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}

func TestGitHubChecksApp(t *testing.T) {
	t.Parallel()
	key := checksKeyPEM(t)
	// with adds the App to the settings.
	with := func(env map[string]string) map[string]string {
		env["GITHUB_CHECKS_APP_ID"], env["GITHUB_CHECKS_APP_PRIVATE_KEY"] = "123", key
		return env
	}
	load := func(env map[string]string, insecure bool) (GitHubChecksApp, []error) {
		r := reader{lookup: func(name string) (string, bool) { v, ok := env[strings.TrimPrefix(name, Prefix)]; return v, ok }}
		g := loadGitHubChecksApp(&r, insecure)
		return g, r.errs
	}
	tests := []struct {
		name     string
		env      map[string]string
		insecure bool
		enabled  bool
		want     string
	}{
		{name: "off", env: nil},
		{name: "on", env: map[string]string{"GITHUB_CHECKS_APP_ID": "123", "GITHUB_CHECKS_APP_PRIVATE_KEY": key}, enabled: true},
		{name: "no key", env: map[string]string{"GITHUB_CHECKS_APP_ID": "123"}, want: "GITHUB_CHECKS_APP_PRIVATE_KEY"},
		{name: "no id", env: map[string]string{"GITHUB_CHECKS_APP_PRIVATE_KEY": key}, want: "GITHUB_CHECKS_APP_ID"},
		{name: "secret alone", env: map[string]string{"GITHUB_CHECKS_APP_WEBHOOK_SECRET": "s"}, want: "GITHUB_CHECKS_APP_ID"},
		{name: "bad key", env: map[string]string{"GITHUB_CHECKS_APP_ID": "123", "GITHUB_CHECKS_APP_PRIVATE_KEY": "not-a-key"}, want: "GITHUB_CHECKS_APP_PRIVATE_KEY"},
		{name: "plain http", env: with(map[string]string{"GITHUB_API_URL": "http://api.example.com"}), insecure: true, want: "GITHUB_API_URL"},
		{name: "stand-in", env: with(map[string]string{"GITHUB_API_URL": "http://github-stub:8081"}), insecure: true, enabled: true},
		{name: "stand-in without insecure", env: with(map[string]string{"GITHUB_API_URL": "http://github-stub:8081"}), want: "GITHUB_API_URL"},
		{name: "plain http without the App", env: map[string]string{"GITHUB_API_URL": "http://ghes.example.com/api/v3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g, errs := load(tt.env, tt.insecure)
			if g.Enabled() != tt.enabled && tt.want == "" {
				t.Errorf("enabled = %v, want %v", g.Enabled(), tt.enabled)
			}
			if tt.want == "" {
				if len(errs) != 0 {
					t.Fatalf("errors = %v", errs)
				}
				return
			}
			if len(errs) == 0 || !strings.Contains(errs[0].Error(), tt.want) {
				t.Fatalf("errors = %v, want one about %s", errs, tt.want)
			}
			for _, err := range errs {
				if strings.Contains(err.Error(), "not-a-key") || strings.Contains(err.Error(), "PRIVATE KEY-----") {
					t.Errorf("the error holds the key: %v", err)
				}
			}
		})
	}
}
