// SPDX-License-Identifier: Elastic-2.0

package config_test

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/config"
)

func testKeyPEM(t *testing.T, pkcs8 bool) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	block := &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}
	if pkcs8 {
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		block = &pem.Block{Type: "PRIVATE KEY", Bytes: der}
	}
	return string(pem.EncodeToMemory(block))
}

func TestLoadIncomingOffByDefault(t *testing.T) {
	t.Parallel()

	cfg, err := config.Load(lookup(validEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Incoming.GitHub.Enabled() || cfg.Incoming.Linear.Enabled() {
		t.Error("a kind without credentials must be off")
	}
}

func TestLoadIncoming(t *testing.T) {
	t.Parallel()

	for name, pkcs8 := range map[string]bool{"pkcs1": false, "pkcs8": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			env["WINDKRAFT_GITHUB_APP_ID"] = "123"
			env["WINDKRAFT_GITHUB_APP_PRIVATE_KEY"] = testKeyPEM(t, pkcs8)
			env["WINDKRAFT_GITHUB_WEBHOOK_SECRET"] = "hook"
			env["WINDKRAFT_GITHUB_API_URL"] = "https://ghes.example.com/api/v3/"
			env["WINDKRAFT_LINEAR_API_KEY"] = "lin_api_key"
			env["WINDKRAFT_LINEAR_WEBHOOK_SECRET"] = "lin_wh"
			cfg, err := config.Load(lookup(env))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !cfg.Incoming.GitHub.Enabled() || !cfg.Incoming.Linear.Enabled() {
				t.Fatal("both kinds must be on")
			}
			if got := cfg.Incoming.GitHub.APIURL; got != "https://ghes.example.com/api/v3" {
				t.Errorf("APIURL = %q", got)
			}
			if _, err := cfg.Incoming.GitHub.Key(); err != nil {
				t.Errorf("Key: %v", err)
			}
		})
	}
}

func TestLoadIncomingKeyWithEscapedNewlines(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env["WINDKRAFT_GITHUB_APP_ID"] = "123"
	env["WINDKRAFT_GITHUB_APP_PRIVATE_KEY"] = strings.ReplaceAll(strings.TrimSpace(testKeyPEM(t, false)), "\n", `\n`)
	env["WINDKRAFT_GITHUB_WEBHOOK_SECRET"] = "hook"
	if _, err := config.Load(lookup(env)); err != nil {
		t.Fatalf("Load: %v", err)
	}
}

func TestLoadIncomingErrors(t *testing.T) {
	t.Parallel()

	good := testKeyPEM(t, false)
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"broken key", map[string]string{"WINDKRAFT_GITHUB_APP_ID": "1", "WINDKRAFT_GITHUB_APP_PRIVATE_KEY": "not a key", "WINDKRAFT_GITHUB_WEBHOOK_SECRET": "s"}, "WINDKRAFT_GITHUB_APP_PRIVATE_KEY"},
		{"missing key", map[string]string{"WINDKRAFT_GITHUB_APP_ID": "1", "WINDKRAFT_GITHUB_WEBHOOK_SECRET": "s"}, "WINDKRAFT_GITHUB_APP_ID"},
		{"missing secret", map[string]string{"WINDKRAFT_GITHUB_APP_ID": "1", "WINDKRAFT_GITHUB_APP_PRIVATE_KEY": good}, "WINDKRAFT_GITHUB_APP_ID"},
		{"linear without secret", map[string]string{"WINDKRAFT_LINEAR_API_KEY": "k"}, "WINDKRAFT_LINEAR_API_KEY"},
		{"bad github url", map[string]string{"WINDKRAFT_GITHUB_API_URL": "ftp://x"}, "WINDKRAFT_GITHUB_API_URL"},
		{"bad linear url", map[string]string{"WINDKRAFT_LINEAR_API_URL": "nope"}, "WINDKRAFT_LINEAR_API_URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			for k, v := range tt.env {
				env[k] = v
			}
			_, err := config.Load(lookup(env))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Load error = %v, want it to name %s", err, tt.want)
			}
			if strings.Contains(err.Error(), "not a key") {
				t.Errorf("the error quotes the key: %v", err)
			}
		})
	}
}

func TestLoadLinearUsers(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, raw string
		want      map[string]string
		wantErr   string
	}{
		{name: "empty", raw: ""},
		{name: "one", raw: "octocat=octocat@example.com", want: map[string]string{"octocat": "octocat@example.com"}},
		{
			name: "several, logins in lower case", raw: " Octocat = o@example.com , hubot=h@example.com ",
			want: map[string]string{"octocat": "o@example.com", "hubot": "h@example.com"},
		},
		{name: "no equals sign", raw: "octocat o@example.com", wantErr: "entry 1"},
		{name: "wrong login", raw: "octocat=o@example.com,not a login=x@example.com", wantErr: "entry 2"},
		{name: "no login", raw: "=o@example.com", wantErr: "entry 1"},
		{name: "no email address", raw: "octocat=secretname", wantErr: `"octocat" has no email address`},
		{name: "twice", raw: "octocat=o@example.com,OctoCat=p@example.com", wantErr: `"octocat" is named twice`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			env["WINDKRAFT_LINEAR_USERS"] = tt.raw

			cfg, err := config.Load(lookup(env))

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), "WINDKRAFT_LINEAR_USERS") || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want the setting and %q", err, tt.wantErr)
				}
				if strings.Contains(err.Error(), "@example.com") || strings.Contains(err.Error(), "secretname") {
					t.Errorf("error repeats the address: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if diff := cmp.Diff(tt.want, cfg.Incoming.Linear.Users); diff != "" {
				t.Errorf("users (-want +got):\n%s", diff)
			}
		})
	}
}
