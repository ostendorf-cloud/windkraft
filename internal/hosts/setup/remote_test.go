// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/hosts"
)

// shellRemote records the commands. With run set it gives them to a real sh, without root.
type shellRemote struct {
	hosts.Remote
	run      bool
	env      []string
	commands []string
}

func (s *shellRemote) Sudo(ctx context.Context, command string, stdin []byte) (hosts.Result, error) {
	s.commands = append(s.commands, command)
	if !s.run {
		return hosts.Result{}, nil
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", command) //nolint:gosec // The command under test.
	cmd.Env = append(os.Environ(), s.env...)
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return hosts.Result{}, err
	}
	return hosts.Result{ExitCode: cmd.ProcessState.ExitCode(), Stdout: stdout.String(), Stderr: stderr.String()}, nil
}

// The install of uutils (Ubuntu 26.04) fails on /dev/stdin when the destination exists, and no
// user but the login user can open the pipe by that name. The command reads the input it has.
func TestWriteFileNeverOpensStdinByName(t *testing.T) {
	for _, path := range []string{"/etc/windkraft-runner/token", homeDir + "/.gitconfig"} {
		r := &shellRemote{}
		if err := (host{r: r}).writeFile(t.Context(), path, "0600", runnerUser, runnerUser, []byte("x")); err != nil {
			t.Fatal(err)
		}
		if len(r.commands) != 1 || strings.Contains(r.commands[0], "/dev/stdin") || !strings.Contains(r.commands[0], "mv -fT") {
			t.Errorf("%s: commands = %q", path, r.commands)
		}
	}
}

func TestWriteFileInShell(t *testing.T) {
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	group, err := user.LookupGroupId(me.Gid)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		prepare func(t *testing.T, path, target string)
	}{
		{"new file", func(*testing.T, string, string) {}},
		{"existing file", func(t *testing.T, path, _ string) {
			if err := os.WriteFile(path, []byte("old content, longer than the new one"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"link", func(t *testing.T, path, target string) {
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			// writeFile runs runuser, which needs root, for a path in the home of the runner user.
			// A relative path is never inside it, wherever the temporary folder is.
			t.Chdir(dir)
			path, target := "it's a file", "target"
			if err := os.WriteFile(target, []byte("untouched"), 0o600); err != nil {
				t.Fatal(err)
			}
			tt.prepare(t, path, target)
			r := &shellRemote{run: true}
			if err := (host{r: r}).writeFile(t.Context(), path, "0640", me.Username, group.Name, []byte("new\n")); err != nil {
				t.Fatal(err)
			}
			info, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !info.Mode().IsRegular() || info.Mode().Perm() != 0o640 {
				t.Errorf("mode = %v", info.Mode())
			}
			for p, want := range map[string]string{path: "new\n", target: "untouched"} {
				if got, err := os.ReadFile(p); err != nil || string(got) != want { //nolint:gosec // A file of t.TempDir.
					t.Errorf("%s = %q (%v), want %q", p, got, err, want)
				}
			}
			if left, err := os.ReadDir(dir); err != nil || len(left) != 2 {
				t.Errorf("files = %v (%v), want only the file and the target", left, err)
			}
		})
	}
}
