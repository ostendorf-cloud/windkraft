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

// The read of the key files runs with a real shell.
func TestKeyScriptReadsTheFilesOfAnAccount(t *testing.T) {
	const two = "ssh-ed25519 owner\nssh-ed25519 windkraft"
	tests := []struct {
		name string
		// files are the contents of authorized_keys and authorized_keys2, nil when it is missing.
		files [2]*string
		mode  os.FileMode
		// broken is a command that fails when its last argument is authorized_keys.
		broken string
		want   []string
		fails  bool
	}{
		{name: "two keys and no second file", files: [2]*string{new(two + "\n"), nil}, want: []string{"ssh-ed25519 owner", "ssh-ed25519 windkraft"}},
		{name: "no newline at the end", files: [2]*string{new(two), new("ssh-ed25519 more")}, want: []string{"ssh-ed25519 owner", "ssh-ed25519 windkraft", "ssh-ed25519 more"}},
		{name: "an empty and a missing file", files: [2]*string{new(""), nil}},
		{name: "a file that others can write", files: [2]*string{new(two), nil}, mode: 0o666, want: []string{setup.WritableMarker + "FIRST"}},
		{name: "cat fails before a readable file", files: [2]*string{new(two), new(two)}, broken: "cat", fails: true},
		{name: "find fails before a readable file", files: [2]*string{new(two), new(two)}, broken: "find", fails: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			dir := filepath.Join(home, ".ssh")
			// The modes are set again, since the umask of the run takes bits away.
			chmod := func(path string, mode os.FileMode) {
				if err := os.Chmod(path, mode); err != nil { //nolint:gosec // A file that others can write is the case under test.
					t.Fatal(err)
				}
			}
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			chmod(home, 0o700)
			files := []string{filepath.Join(dir, "authorized_keys"), filepath.Join(dir, "authorized_keys2")}
			for i, content := range tt.files {
				if content == nil {
					continue
				}
				if err := os.WriteFile(files[i], []byte(*content), 0o600); err != nil {
					t.Fatal(err)
				}
				mode := os.FileMode(0o600)
				if tt.mode != 0 {
					mode = tt.mode
				}
				chmod(files[i], mode)
			}
			cmd := exec.CommandContext(t.Context(), "sh", "-c", setup.KeyScript(files, home)) //nolint:gosec // The script of the setup on files of the test.
			if tt.broken != "" {
				// A stand-in first in PATH: root reads a file of mode 000, so that would not fail.
				path, err := exec.LookPath(tt.broken)
				if err != nil {
					t.Fatal(err)
				}
				bin := t.TempDir()
				script := "#!/bin/sh\nfor a; do case $a in */authorized_keys) exit 1 ;; esac; done\nexec " + path + " \"$@\"\n"
				if err := os.WriteFile(filepath.Join(bin, tt.broken), []byte(script), 0o700); err != nil { //nolint:gosec // The stand-in must run.
					t.Fatal(err)
				}
				cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			}
			out, err := cmd.Output()
			if (err != nil) != tt.fails {
				t.Fatalf("error = %v, want one: %v (output %q)", err, tt.fails, out)
			}
			if tt.fails {
				return
			}
			var got []string
			for l := range strings.SplitSeq(string(out), "\n") {
				if l != "" {
					got = append(got, l)
				}
			}
			want := strings.ReplaceAll(strings.Join(tt.want, "\n"), "FIRST", files[0])
			if strings.Join(got, "\n") != want {
				t.Errorf("output = %q, want %q", out, want)
			}
		})
	}
}
