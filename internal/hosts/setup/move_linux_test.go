// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package setup_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
	"github.com/ostendorf-cloud/windkraft/internal/seal"
)

// shellMachine runs the commands of a move with a real shell. It leaves out only the change of the
// user, lists its own accounts and has no sshd.
type shellMachine struct{ passwd string }

var reRunuser = regexp.MustCompile(`^runuser -u \S+ -- `)

func (m shellMachine) Run(ctx context.Context, command string, stdin []byte) (ops.Result, error) {
	return m.Sudo(ctx, command, stdin)
}

func (m shellMachine) Sudo(ctx context.Context, command string, stdin []byte) (ops.Result, error) {
	switch {
	case command == "getent passwd":
		return ops.Result{Stdout: m.passwd}, nil
	case strings.HasPrefix(command, "test -x /usr/sbin/sshd"):
		return ops.Result{ExitCode: 1}, nil
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", reRunuser.ReplaceAllString(command, "")) //nolint:gosec // The commands of the setup on files of the test.
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return ops.Result{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: exit.ExitCode()}, nil
	}
	return ops.Result{Stdout: stdout.String(), Stderr: stderr.String()}, err
}

func (shellMachine) Root() bool   { return true }
func (shellMachine) Close() error { return nil }

type noRunner struct{ ops.Registrar }

func (noRunner) HasRunner(context.Context, uuid.UUID) (bool, error) { return false, nil }

// Debian and Ubuntu have accounts whose home does not exist, and the move must pass them.
func TestMoveWithAccountsWithoutAHome(t *testing.T) {
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) + " " + seal.KeyComment
	run := func(t *testing.T, passwd string) (bool, []string) {
		t.Helper()
		built, err := setup.New(setup.Options{Registrar: noRunner{}})
		if err != nil {
			t.Fatal(err)
		}
		steps, err := built.MoveSteps(ops.Target{}, uuid.New(), line)
		if err != nil {
			t.Fatal(err)
		}
		var messages []string
		ok := ops.Run(t.Context(), steps, &ops.Session{Remote: shellMachine{passwd: passwd}}, time.Now, func(r []gen.HostStep) {
			messages = messages[:0]
			for _, s := range r {
				messages = append(messages, s.Key+": "+s.Message)
			}
		})
		return ok, messages
	}
	account := func(name, home string) string { return name + ":x:1000:1000::" + home + ":/bin/sh\n" }
	withKey := func(t *testing.T) (string, string) {
		t.Helper()
		home := t.TempDir()
		if err := os.Mkdir(filepath.Join(home, ".ssh"), 0o700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(home, ".ssh", "authorized_keys")
		if err := os.WriteFile(file, []byte(line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return home, file
	}

	t.Run("the home does not exist", func(t *testing.T) {
		home, file := withKey(t)
		missing := filepath.Join(t.TempDir(), "nonexistent")
		ok, messages := run(t, account("nobody", missing)+account("admin", home))
		if !ok {
			t.Fatalf("the move failed: %v", messages)
		}
		if got, err := os.ReadFile(file); err != nil || len(got) != 0 { //nolint:gosec // A file of the test.
			t.Fatalf("authorized_keys = %q, %v", got, err)
		}
	})
	t.Run("a file cannot be read", func(t *testing.T) {
		home, file := withKey(t)
		// A file where the script reads, but no read of it: a stand-in, since root reads any mode.
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, "cat"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil { //nolint:gosec // The stand-in must run.
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		ok, messages := run(t, account("admin", home))
		if ok || !strings.Contains(strings.Join(messages, "\n"), "read "+file+" failed") {
			t.Fatalf("the move = %v: %v", ok, messages)
		}
	})
}
