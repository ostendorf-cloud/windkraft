// SPDX-License-Identifier: Elastic-2.0

//go:build linux

// The host in memory cannot show what a real shell does with another user and a real pipe. These
// tests run the commands of the setup the way a host does: from root to another user, here nobody,
// with the input on a pipe that nobody does not own.

package setup_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
)

// otherUser stands for the runner user: it exists on every Linux and is not the user of the test.
const otherUser = "nobody"

// needSudo skips the test without sudo and runuser. In CI it fails instead, so the test cannot
// stop running unnoticed.
func needSudo(t *testing.T) {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "sudo", "-n", "runuser", "-u", otherUser, "--", "true").CombinedOutput()
	if err == nil {
		return
	}
	if os.Getenv("CI") != "" {
		t.Fatalf("sudo without a password and runuser are needed: %v: %s", err, out)
	}
	t.Skipf("needs sudo without a password and runuser, CI has both: %v: %s", err, out)
}

// sudo runs a command as root through the shell of the user of the test, with input on a pipe
// that belongs to that user, and returns what it printed.
func sudo(t *testing.T, dir, command string, input []byte) (string, error) {
	t.Helper()
	// Not t.Context: the cleanup runs commands after it ended.
	cmd := exec.CommandContext(context.Background(), "sh", "-c", "sudo -n sh -c "+ops.Quote(command)) //nolint:gosec // The commands of this test.
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func mustSudo(t *testing.T, command string) string {
	t.Helper()
	out, err := sudo(t, "", command, nil)
	if err != nil {
		t.Fatalf("%s: %v: %s", command, err, out)
	}
	return strings.TrimSpace(out)
}

// newDir makes a folder that only its owner can enter. t.TempDir does not work: the other user
// cannot pass its parent.
func newDir(t *testing.T, owner string) string {
	t.Helper()
	dir := mustSudo(t, "mktemp -d")
	t.Cleanup(func() { mustSudo(t, "rm -rf -- "+ops.Quote(dir)) })
	mustSudo(t, "chown "+owner+" "+ops.Quote(dir))
	return dir
}

// writeAs writes as the other user with the script of the setup. size is what the script expects.
func writeAs(t *testing.T, home, path string, content []byte, size int) (string, error) {
	t.Helper()
	return sudo(t, "", setup.AsUserIn(otherUser, home, setup.WriteScript(path, "0600", "", "", size)), content)
}

// state is mode, owner, group and type of a path, without following a link.
func state(t *testing.T, path string) string {
	t.Helper()
	return mustSudo(t, "stat -c '%a %U %G %F' "+ops.Quote(path))
}

func content(t *testing.T, path string) string {
	t.Helper()
	return mustSudo(t, "cat "+ops.Quote(path))
}

func TestWriteScriptOnARealHost(t *testing.T) {
	needSudo(t)
	group := mustSudo(t, "id -gn "+otherUser)
	secret := []byte("a secret\nwith two lines")
	wantFile := "600 " + otherUser + " " + group + " regular file"

	// The fault this script fixes: the other user cannot open the pipe again by its name. The
	// wording of install differs between GNU and uutils, so the same command from a file of the
	// user is the proof that only the source is at fault.
	t.Run("the input cannot be opened by name", func(t *testing.T) {
		home := newDir(t, otherUser)
		install := func(source, name string) (string, error) {
			return sudo(t, "", setup.AsUserIn(otherUser, home, "install -m 0600 "+source+" "+ops.Quote(home+"/"+name)), secret)
		}
		if out, err := install("/dev/null", "from-file"); err != nil {
			t.Fatalf("install from a file: %v: %s", err, out)
		}
		out, err := install("/dev/stdin", "from-input")
		if err == nil || !strings.Contains(out, "Permission denied") {
			t.Fatalf("install from /dev/stdin = %v: %q, want permission denied", err, out)
		}
	})

	t.Run("new file", func(t *testing.T) {
		home := newDir(t, otherUser)
		file := home + "/it's a file"
		if out, err := writeAs(t, home, file, secret, len(secret)); err != nil {
			t.Fatalf("write: %v: %s", err, out)
		}
		if got := content(t, file); got != string(secret) {
			t.Errorf("content = %q", got)
		}
		if got := state(t, file); got != wantFile {
			t.Errorf("state = %q, want %q", got, wantFile)
		}
	})

	for _, tt := range []struct{ name, target, kept string }{
		{name: "link to a file", target: "echo kept > target", kept: "target"},
		{name: "link to a folder", target: "mkdir target && echo kept > target/kept", kept: "target/kept"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := newDir(t, otherUser)
			link := home + "/link"
			mustSudo(t, setup.AsUserIn(otherUser, home, tt.target+" && ln -s target link"))
			if out, err := writeAs(t, home, link, secret, len(secret)); err != nil {
				t.Fatalf("write: %v: %s", err, out)
			}
			if got := state(t, link); got != wantFile {
				t.Errorf("state = %q, want %q", got, wantFile)
			}
			if got := content(t, home+"/"+tt.kept); got != "kept" {
				t.Errorf("target = %q, want it unchanged", got)
			}
			if got, want := mustSudo(t, "find "+home+"/target -type f"), home+"/"+tt.kept; got != want {
				t.Errorf("files at the target = %q, want %q", got, want)
			}
		})
	}

	t.Run("short input", func(t *testing.T) {
		home := newDir(t, otherUser)
		file := home + "/file"
		if out, err := writeAs(t, home, file, []byte("old"), 3); err != nil {
			t.Fatalf("write: %v: %s", err, out)
		}
		out, err := writeAs(t, home, file, secret[:4], len(secret))
		if err == nil || !strings.Contains(out, "did not arrive completely") {
			t.Fatalf("short write = %v: %q", err, out)
		}
		if got := content(t, file); got != "old" {
			t.Errorf("content = %q, want the old file", got)
		}
		if got := mustSudo(t, "ls -A "+home); got != "file" {
			t.Errorf("folder = %q, want only the old file", got)
		}
	})

	t.Run("as root", func(t *testing.T) {
		dir := newDir(t, "root")
		file := dir + "/file"
		if out, err := sudo(t, "", setup.WriteScript(file, "0640", otherUser, group, len(secret)), secret); err != nil {
			t.Fatalf("write: %v: %s", err, out)
		}
		if got := content(t, file); got != string(secret) {
			t.Errorf("content = %q", got)
		}
		if got, want := state(t, file), "640 "+otherUser+" "+group+" regular file"; got != want {
			t.Errorf("state = %q, want %q", got, want)
		}
	})

	t.Run("a command starts in the home", func(t *testing.T) {
		home := newDir(t, otherUser)
		mustSudo(t, setup.AsUserIn(otherUser, home, "touch here"))
		start := t.TempDir() + "/private"
		if err := os.Mkdir(start, 0o700); err != nil {
			t.Fatal(err)
		}
		out, err := sudo(t, start, setup.AsUserIn(otherUser, home, "pwd -P; ls ."), nil)
		if err != nil || out != home+"\nhere\n" {
			t.Fatalf("output = %q, %v, want the home and its file", out, err)
		}
	})
}
