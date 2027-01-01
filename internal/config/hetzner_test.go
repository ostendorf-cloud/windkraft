// SPDX-License-Identifier: Elastic-2.0

package config_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/config"
)

func TestHetznerToken(t *testing.T) {
	t.Parallel()
	const token = "canary-hetzner-token-4711" //nolint:gosec // A made-up value of the test.
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		env     map[string]string
		want    string
		wantErr string
	}{
		{name: "missing", env: map[string]string{}},
		{name: "direct", env: map[string]string{"WINDKRAFT_HCLOUD_TOKEN": token}, want: token},
		{name: "file", env: map[string]string{"WINDKRAFT_HCLOUD_TOKEN_FILE": file}, want: token},
		{name: "both", env: map[string]string{"WINDKRAFT_HCLOUD_TOKEN": token, "WINDKRAFT_HCLOUD_TOKEN_FILE": file}, wantErr: "not both"},
		{name: "two words", env: map[string]string{"WINDKRAFT_HCLOUD_TOKEN": token + " x"}, wantErr: "without spaces"},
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
				if strings.Contains(err.Error(), token) {
					t.Error("the error shows the token")
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got := cfg.Hetzner.Token.Reveal(); got != tt.want {
				t.Errorf("token = %q, want %q", got, tt.want)
			}
			if tt.want != "" && strings.Contains(fmt.Sprintf("%v %+v %#v", cfg.Hetzner, cfg.Hetzner, cfg.Hetzner), token) {
				t.Error("the settings print the token")
			}
		})
	}
}
