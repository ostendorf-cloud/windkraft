// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package setup_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
)

// The search for Match blocks runs with a real shell on files as sshd reads them.
func TestMatchBlocksAreFoundInEveryFileOfSSHD(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		// want is the file that is named, or "" for none.
		want string
	}{
		{name: "no block", files: map[string]string{"sshd_config": "Include sshd_config.d/*.conf\n#Match User bob\nPasswordAuthentication yes\n", "sshd_config.d/10.conf": "Port 22\n"}},
		{name: "in the main file", files: map[string]string{"sshd_config": "Match User bob\n  AuthenticationMethods publickey,password\n"}, want: "sshd_config"},
		{name: "in an included file, relative", files: map[string]string{"sshd_config": "include sshd_config.d/*.conf # all\n", "sshd_config.d/50.conf": "  match Address 10.0.0.0/8\n"}, want: "sshd_config.d/50.conf"},
		{name: "in a file of a file, absolute and quoted", files: map[string]string{"sshd_config": "Include \"ROOT/a.conf\"\n", "a.conf": "Include=ROOT/b.conf\n", "b.conf": "Match=User bob\n"}, want: "b.conf"},
		{name: "a file that includes itself", files: map[string]string{"sshd_config": "Include sshd_config\n"}},
		{name: "a keyword that only starts alike", files: map[string]string{"sshd_config": "MatchSomething yes\n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			for name, content := range tt.files {
				p := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(strings.ReplaceAll(content, "ROOT", root)), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			out, err := exec.CommandContext(t.Context(), "sh", "-c", setup.MatchScript(filepath.Join(root, "sshd_config"))).CombinedOutput() //nolint:gosec // The script of the setup on files of the test.
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			got, _, _ := strings.Cut(string(out), "\n")
			want := ""
			if tt.want != "" {
				want = filepath.Join(root, tt.want)
			}
			if got != want {
				t.Errorf("named %q, want %q (output %q)", got, want, out)
			}
		})
	}
}
