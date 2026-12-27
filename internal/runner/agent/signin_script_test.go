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
	return fakeProgramWithStderr(t, output, "", code)
}

// fakeProgramWithStderr writes a script that also prints to standard error.
func fakeProgramWithStderr(t *testing.T, output, errOutput string, code int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "program")
	script := "#!/bin/sh\nprintf '%s' '" + output + "'\nprintf '%s' '" + errOutput + "' >&2\nexit " + strconv.Itoa(code) + "\n"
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
	const (
		none    = "Not logged in\n"
		stored  = "API key configured - ***\n"
		chatGPT = "Logged in using ChatGPT\n"
		broken  = "Error loading configuration: invalid config.toml\n"
		warning = "WARNING: something else\n"
	)
	var (
		codexKey  = []string{"CODEX_API_KEY=made-up"}
		openaiKey = []string{"OPENAI_API_KEY=made-up"}

		subscription = agent.SignInStatus{State: "signed_in", Kind: "subscription"}
		apiKey       = agent.SignInStatus{State: "signed_in", Kind: "api_key"}
		signedOut    = agent.SignInStatus{State: "signed_out", Reason: "not_signed_in"}
		failed       = agent.SignInStatus{State: "unknown", Reason: "status_failed"}
	)
	tests := []struct {
		name   string
		exit   int
		stderr string
		env    []string
		want   agent.SignInStatus
	}{
		{"chatgpt login", 0, chatGPT, nil, subscription},
		{"chatgpt login and codex key", 0, chatGPT, codexKey, apiKey},
		{"stored api key", 0, stored, nil, apiKey},
		{"stored api key after a warning", 0, warning + stored, nil, apiKey},
		{"signed out", 1, none, nil, signedOut},
		{"codex key only", 1, none, codexKey, apiKey},
		{"codex key after a warning", 1, warning + none, codexKey, apiKey},
		{"openai key only", 1, none, openaiKey, signedOut},
		{"openai key and chatgpt login", 0, chatGPT, openaiKey, subscription},
		{"openai key and stored api key", 0, stored, openaiKey, apiKey},
		{"empty key does not count", 1, none, []string{"CODEX_API_KEY="}, signedOut},
		{"codex key and broken configuration", 1, broken, codexKey, signedOut},
		{"other exit code", 2, "", nil, failed},
		{"other exit code with a key", 2, none, codexKey, failed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := agent.Codex{Binary: fakeProgramWithStderr(t, "", tt.stderr, tt.exit)}
			if got := c.SignInStatus(context.Background(), tt.env, nil); got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCodexSignInStatusOfAMissingProgram(t *testing.T) {
	t.Parallel()
	got := agent.Codex{Binary: filepath.Join(t.TempDir(), "missing")}.SignInStatus(context.Background(), nil, nil)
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
			if got := a.SignInStatus(context.Background(), tt.env, nil); got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestClaudeSignInStatusUsesTheOutputNotTheExitCode(t *testing.T) {
	t.Parallel()
	c := agent.Claude{Binary: fakeProgram(t, `{"loggedIn": false}`, 1)}
	if got := c.SignInStatus(context.Background(), nil, nil); got.State != "signed_out" {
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
		{"sign-in status", func(ctx context.Context, path string) { agent.Codex{Binary: path}.SignInStatus(ctx, nil, nil) }},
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

func TestCodexChecksTheEffectiveCredential(t *testing.T) {
	t.Parallel()
	c := agent.Codex{Binary: fakeProgram(t, "", 0)}
	dir := t.TempDir()
	for data, want := range map[string]string{
		`{"auth_mode":"chatgpt"}`:                                                          "",
		`{"tokens":{"access_token":" ","refresh_token":"marker"}}`:                         "",
		`{"tokens":{"access_token":"marker"}}`:                                             "",
		`{"tokens":{"id_token":"a.bad.c","access_token":"marker","refresh_token":"test"}}`: "",
		`{"tokens":{"id_token":"a.e30.c","access_token":"marker","refresh_token":"test"}}`: agent.KindSubscription,
		`{"tokens":{"id_token":"a.e30.c","access_token":"marker"}}`:                        "",
		`{"openai_api_key":"marker"}`:                                                      "",
		`{"OPENAI_API_KEY":"marker","tokens":{"access_token":"test"}}`:                     "",
		`{"auth_mode":"apikey","OPENAI_API_KEY":"marker"}`:                                 agent.KindAPIKey,
	} {
		if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		env := []string{"CODEX_HOME=" + dir}
		st := c.SignInStatus(t.Context(), env, nil)
		if st.Kind != want || want == "" && (st.State != agent.StateSignedOut || st.Reason != agent.ReasonIncomplete) {
			t.Error("wrong credential status")
		}
		if c.SignInStatus(t.Context(), append(env, "CODEX_API_KEY=override"), nil).Kind != agent.KindAPIKey {
			t.Error("key did not take precedence")
		}
	}
}

func TestCodexKeyringIgnoresStaleFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"config.toml": `cli_auth_credentials_store = "keyring"`,
		"auth.json":   `{"auth_mode":"chatgpt"}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := agent.Codex{Binary: fakeProgram(t, "", 0)}
	st := c.SignInStatus(t.Context(), []string{"CODEX_HOME=" + dir}, nil)
	if st.State != agent.StateSignedIn || st.Kind != agent.KindSubscription {
		t.Fatal("an unused login file overrode keyring status")
	}
}
