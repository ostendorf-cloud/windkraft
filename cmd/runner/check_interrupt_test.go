// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

// interruptingCodex is a codex that interrupts this process while it is asked for its sign-in, as
// Ctrl-C does, and does not answer. A test that uses it does not run in parallel: the signal
// reaches the whole process.
func interruptingCodex(t *testing.T) string {
	t.Helper()
	program := filepath.Join(t.TempDir(), "codex")
	script := fmt.Sprintf("#!/bin/sh\ncase \"$1\" in login) kill -INT %d; exec sleep 30 ;; esac\n", os.Getpid())
	if err := os.WriteFile(program, []byte(script), 0o700); err != nil { //nolint:gosec // a test script
		t.Fatal(err)
	}
	return program
}

// noCheckHomes fails when the directory with the login copies of a check is left.
func noCheckHomes(t *testing.T, tmp string) {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(tmp, "windkraft-check-*"))
	if err != nil || len(left) != 0 {
		t.Errorf("left = %v, %v", left, err)
	}
}

func TestAnInterruptDuringTheSignInCheckEndsCheck(t *testing.T) {
	for name, further := range map[string][]string{"check": nil, "check --run": {"--run"}} {
		t.Run(name, func(t *testing.T) {
			home, tmp := t.TempDir(), t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("TMPDIR", tmp)
			program := interruptingCodex(t)
			var stdout, stderr strings.Builder
			code := execute(t.Context(), append([]string{
				"check", "--claude-binary", filepath.Join(home, "no-claude"), "--codex-binary", program,
				"--antigravity-binary", "", "--opencode-binary", "", "--work-dir", filepath.Join(home, "work"),
			}, further...), &stdout, &stderr, func(name string) (string, bool) {
				if name == "HOME" {
					return home, true
				}
				return "", false
			})
			if code == 0 || !strings.Contains(stderr.String(), "the check was interrupted") {
				t.Errorf("code %d\n%s", code, stderr.String())
			}
			for _, not := range []string{"the host is ready", "problem:", "warning:", "smoke run"} {
				if strings.Contains(stdout.String(), not) {
					t.Errorf("check went on: %q in\n%s", not, stdout.String())
				}
			}
			noCheckHomes(t, tmp)
		})
	}
}

// With --signed-in-only the smoke runs ask for the sign-in too.
func TestAnInterruptDuringTheSignInCheckStartsNoSmokeRun(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	var stdout, stderr strings.Builder
	a := &app{stdout: &stdout, stderr: &stderr}
	problems := a.smokeRuns(t.Context(), smokeSettings{workDir: filepath.Join(home, "work"), signedInOnly: true},
		[]agent.Adapter{agent.Codex{Binary: interruptingCodex(t)}}, map[string]string{})
	if len(problems) != 1 || !strings.Contains(problems[0], "interrupted") {
		t.Errorf("problems = %q", problems)
	}
	if strings.Contains(stdout.String(), "started") {
		t.Errorf("a smoke run started:\n%s", stdout.String())
	}
}
