// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package agent_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

// fakeProgram writes a shell script that prints the output and exits with the code.
func fakeProgram(t *testing.T, output string, code int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "program")
	script := "#!/bin/sh\nprintf '%s' '" + output + "'\nexit " + strconv.Itoa(code) + "\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil { //nolint:gosec // a test script
		t.Fatal(err)
	}
	waitExecutable(t, path)
	return path
}

// waitExecutable runs the script once until the system stops answering "text file busy". A test that
// runs in parallel can fork while this one still holds the script open for writing.
func waitExecutable(t *testing.T, path string) {
	t.Helper()
	for range 50 {
		err := exec.CommandContext(t.Context(), path).Run() //nolint:gosec // the script of this test
		if !errors.Is(err, syscall.ETXTBSY) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the script stayed busy")
}

func TestCodexSignInStatus(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		exit int
		env  []string
		want agent.SignInStatus
	}{
		{"signed in", 0, nil, agent.SignInStatus{State: "signed_in", Kind: "subscription"}},
		{"signed out", 1, nil, agent.SignInStatus{State: "signed_out", Reason: "not_signed_in"}},
		{"openai key", 0, []string{"OPENAI_API_KEY=sk-test"}, agent.SignInStatus{State: "signed_in", Kind: "api_key"}},
		{"codex key", 0, []string{"CODEX_API_KEY=sk-test"}, agent.SignInStatus{State: "signed_in", Kind: "api_key"}},
		{"empty key does not count", 0, []string{"OPENAI_API_KEY="}, agent.SignInStatus{State: "signed_in", Kind: "subscription"}},
		{"other exit code", 2, nil, agent.SignInStatus{State: "unknown", Reason: "status_failed"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := agent.Codex{Binary: fakeProgram(t, "", tt.exit)}
			if got := c.SignInStatus(context.Background(), tt.env); got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCodexSignInStatusOfAMissingProgram(t *testing.T) {
	t.Parallel()
	got := agent.Codex{Binary: filepath.Join(t.TempDir(), "missing")}.SignInStatus(context.Background(), nil)
	if got.State != "unknown" || got.Reason != "status_failed" {
		t.Fatalf("got %+v", got)
	}
}

func TestAntigravitySignInStatus(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		exit int
		env  []string
		want agent.SignInStatus
	}{
		{"signed in", 0, nil, agent.SignInStatus{State: "signed_in", Kind: "subscription"}},
		{"signed out", 1, nil, agent.SignInStatus{State: "signed_out", Reason: "not_signed_in"}},
		{"gemini key", 0, []string{"GEMINI_API_KEY=k"}, agent.SignInStatus{State: "signed_in", Kind: "api_key"}},
		{"google key", 0, []string{"GOOGLE_API_KEY=k"}, agent.SignInStatus{State: "signed_in", Kind: "api_key"}},
		{"adc on", 0, []string{"AGY_ADC_AUTH=true"}, agent.SignInStatus{State: "signed_in", Kind: "api_key"}},
		{"adc off", 0, []string{"AGY_ADC_AUTH=false"}, agent.SignInStatus{State: "signed_in", Kind: "subscription"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := agent.Antigravity{Binary: fakeProgram(t, "", tt.exit)}
			if got := a.SignInStatus(context.Background(), tt.env); got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestClaudeSignInStatusUsesTheOutputNotTheExitCode(t *testing.T) {
	t.Parallel()
	c := agent.Claude{Binary: fakeProgram(t, `{"loggedIn": false}`, 1)}
	if got := c.SignInStatus(context.Background(), nil); got.State != "signed_out" {
		t.Fatalf("got %+v", got)
	}
}

// A child of a program can hold the output open after the program was killed. Every call that reads
// the output still has to end with its context.
func TestCallsEndWhenAChildKeepsTheOutputOpen(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		call func(ctx context.Context, path string)
	}{
		{"codex limits", func(ctx context.Context, path string) { agent.Codex{Binary: path}.Limits(ctx) }},
		{"antigravity limits", func(ctx context.Context, path string) { agent.Antigravity{Binary: path}.Limits(ctx) }},
		{"sign-in status", func(ctx context.Context, path string) { agent.Codex{Binary: path}.SignInStatus(ctx, nil) }},
		{"version", func(ctx context.Context, path string) { agent.VersionWarning(ctx, agent.Codex{Binary: path}) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "program")
			// Without arguments, as waitExecutable runs it, the script ends at once.
			script := "#!/bin/sh\n[ $# -eq 0 ] && exit 0\nsleep 20 &\nwait\n"
			if err := os.WriteFile(path, []byte(script), 0o700); err != nil { //nolint:gosec // a test script
				t.Fatal(err)
			}
			waitExecutable(t, path)
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			start := time.Now()
			tt.call(ctx, path)
			if took := time.Since(start); took >= 10*time.Second {
				t.Fatalf("the call returned after %s", took)
			}
		})
	}
}
