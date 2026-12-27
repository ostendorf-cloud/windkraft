// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
)

// The warning of check is the answer of the box: a login that a run does not get is missing there,
// also when the host has it. It sets HOME and newBoundary, so it does not run in parallel.
func TestCheckAsksForTheSignInInTheBox(t *testing.T) {
	if err := boundary.New().Probe(t.Context()); err != nil {
		if os.Getenv("CI") != "" && runtime.GOOS == "linux" {
			t.Fatalf("no box in CI: %v", err)
		}
		t.Skipf("no box on this host: %v", err)
	}
	newBoundary = boundary.New
	t.Cleanup(func() { newBoundary = func() boundary.Boundary { return boundary.None{} } })

	const warning = "warning: the agent codex reports that it is not signed in"
	for name, tt := range map[string]struct {
		login string
		data  string
		warns bool
	}{
		"a login the box gets":  {"auth.json", `{"tokens":{"id_token":"a.e30.c","refresh_token":"test","access_token":"synthetic"}}`, false},
		"an incomplete login":   {"auth.json", `{}`, true},
		"a login the box lacks": {"auth-renamed.json", `{"OPENAI_API_KEY":"synthetic"}`, true},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("CODEX_HOME", "")
			t.Setenv("CODEX_API_KEY", "")
			login := filepath.Join(home, ".codex", tt.login)
			if err := os.MkdirAll(filepath.Dir(login), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(login, []byte(tt.data), 0o600); err != nil {
				t.Fatal(err)
			}
			program := filepath.Join(t.TempDir(), "codex")
			script := "#!/bin/sh\ncase \"$1\" in --version | app-server) exit 0 ;; esac\n[ -f \"$HOME/.codex/" + tt.login + "\" ]\n"
			if err := os.WriteFile(program, []byte(script), 0o700); err != nil { //nolint:gosec // a test script
				t.Fatal(err)
			}
			var out strings.Builder
			execute(t.Context(), []string{
				"check", "--claude-binary", filepath.Join(home, "no-claude"), "--codex-binary", program,
				"--antigravity-binary", "", "--opencode-binary", "", "--work-dir", filepath.Join(home, "work"),
			}, &out, &out, func(name string) (string, bool) {
				if name == "HOME" {
					return home, true
				}
				return "", false
			})
			if got := strings.Contains(out.String(), warning); got != tt.warns {
				t.Errorf("warned = %v, want %v\n%s", got, tt.warns, out.String())
			}
		})
	}
}
