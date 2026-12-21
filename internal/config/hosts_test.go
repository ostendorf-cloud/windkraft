// SPDX-License-Identifier: Elastic-2.0

package config_test

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/config"
)

func TestHostsSecret(t *testing.T) {
	t.Parallel()

	good := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	short := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 16))
	file := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(file, []byte(good+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		env     map[string]string
		enabled bool
		wantErr string
	}{
		{name: "missing", env: map[string]string{}},
		{name: "direct", env: map[string]string{"WINDKRAFT_HOSTS_SECRET": good}, enabled: true},
		{name: "file", env: map[string]string{"WINDKRAFT_HOSTS_SECRET_FILE": file}, enabled: true},
		{name: "both", env: map[string]string{"WINDKRAFT_HOSTS_SECRET": good, "WINDKRAFT_HOSTS_SECRET_FILE": file}, wantErr: "not both"},
		{name: "not base64", env: map[string]string{"WINDKRAFT_HOSTS_SECRET": "!!!"}, wantErr: "32 random bytes"},
		{name: "too short", env: map[string]string{"WINDKRAFT_HOSTS_SECRET": short}, wantErr: "32 random bytes"},
		{name: "unreadable file", env: map[string]string{"WINDKRAFT_HOSTS_SECRET_FILE": filepath.Join(t.TempDir(), "none")}, wantErr: "cannot read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			for k, v := range tt.env {
				env[k] = v
			}
			cfg, err := config.Load(lookup(env))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
				if strings.Contains(err.Error(), good) {
					t.Error("the error shows the secret")
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Hosts.Enabled() != tt.enabled {
				t.Errorf("Enabled = %v, want %v", cfg.Hosts.Enabled(), tt.enabled)
			}
			if tt.enabled && len(cfg.Hosts.Key()) != 32 {
				t.Errorf("key length = %d", len(cfg.Hosts.Key()))
			}
			if !tt.enabled && cfg.Hosts.Key() != nil {
				t.Error("a key without a setting")
			}
		})
	}
}
