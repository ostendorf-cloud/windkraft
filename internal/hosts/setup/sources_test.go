// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The script of sourcesProblem runs in a real sh, with an apt-get that reports what apt reports.
// apt writes its errors to stderr, and the message must still hold them.
func TestSourcesProblemInShell(t *testing.T) {
	v, err := LoadVersions()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, stderr, want string }{
		{"no conflict", "W: Target Packages is configured multiple times", ""},
		{"another failure of apt", "E: Malformed entry 1 in list file", ""},
		{"conflict", "E: " + aptConflict + " regarding source https://cli.github.com/packages/ stable", "apt says: E: " + aptConflict},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bin, tmp := t.TempDir(), t.TempDir()
			stub := "#!/bin/sh\necho '" + tt.stderr + "' >&2\nexit 100\n"
			if err := os.WriteFile(filepath.Join(bin, "apt-get"), []byte(stub), 0o700); err != nil { //nolint:gosec // A program of the test.
				t.Fatal(err)
			}
			r := &shellRemote{run: true, env: []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "TMPDIR=" + tmp}}
			st := &state{h: host{r: r}, s: &Setup{v: v}}
			problem, err := st.sourcesProblem(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if (tt.want == "") != (problem == "") || !strings.Contains(problem, tt.want) {
				t.Errorf("problem = %q, want %q", problem, tt.want)
			}
			if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
				t.Errorf("temporary files stay: %v (%v)", left, err)
			}
		})
	}
}
