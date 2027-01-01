// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package agent_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/accounts"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// hostEnv is the environment of a host with an empty home and nothing else.
func hostEnv(home string) []string {
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + home + "/.config", "TERM=xterm-256color", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1"}
}

// run runs a real program and returns its output.
func run(t *testing.T, env []string, path string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), path, args...) //nolint:gosec // the program of the test
	cmd.Env, cmd.Dir = env, t.TempDir()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", filepath.Base(path), strings.Join(args, " "), err, out)
	}
	return string(out)
}

// A new login directory is signed out for the real programs, so a further account never uses
// the login of another one.
func TestRealSignInStatusOfANewLoginDirectory(t *testing.T) {
	for _, tt := range []struct {
		program string
		adapter func(path string) agent.Adapter
		kind    gen.AgentType
	}{
		{"claude", func(p string) agent.Adapter { return agent.Claude{Binary: p} }, gen.Claude},
		{"codex", func(p string) agent.Adapter { return agent.Codex{Binary: p} }, gen.Codex},
	} {
		t.Run(tt.program, func(t *testing.T) {
			path := realProgram(t, tt.program)
			if err := exec.CommandContext(t.Context(), path, "--version").Run(); err != nil { //nolint:gosec // the program of the test
				t.Skipf("%s does not run: %v", tt.program, err)
			}
			home := t.TempDir()
			dir, _, err := accounts.Prepare(home, tt.kind, "work-2", t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			a := tt.adapter(path).(agent.MultiAccount).ForLogin(dir)
			env := a.(agent.LoginEnv).LoginEnv(append(hostEnv(home), "ANTHROPIC_API_KEY=of-the-host", "OPENAI_API_KEY=of-the-host"))
			if got := a.(agent.SignInReporter).SignInStatus(context.Background(), env, nil); got.State != agent.StateSignedOut {
				t.Fatalf("state = %q (reason %q), want %q", got.State, got.Reason, agent.StateSignedOut)
			}
		})
	}
}

// A host may hold logins that CLAUDE_CONFIG_DIR does not move: a profile of the Claude Console in
// the home directory, and a login store that a variable names. A further account takes neither.
func TestRealClaudeAccountTakesNoLoginFromOutsideItsDirectory(t *testing.T) {
	path := realProgram(t, "claude")
	if err := exec.CommandContext(t.Context(), path, "--version").Run(); err != nil { //nolint:gosec // the program of the test
		t.Skipf("claude does not run: %v", err)
	}
	home, store := t.TempDir(), t.TempDir()
	// Made up logins: the status command reads them and asks no server.
	for file, content := range map[string]string{
		filepath.Join(home, ".config/anthropic/configs/default.json"):     `{"version":"1.0","organization_id":"00000000-0000-0000-0000-000000000000","authentication":{"type":"user_oauth","client_id":"test"}}`,
		filepath.Join(home, ".config/anthropic/credentials/default.json"): `{"version":"1.0","type":"oauth_token","access_token":"test","refresh_token":"test","expires_at":4102444800}`,
		filepath.Join(store, ".credentials.json"):                         `{"claudeAiOauth":{"accessToken":"test","refreshToken":"test","expiresAt":4102444800000,"scopes":["user:inference","user:profile"],"subscriptionType":"max"}}`,
	} {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir, _, err := accounts.Prepare(home, gen.Claude, "work-2", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := agent.Claude{Binary: path}.ForLogin(dir)
	env := a.(agent.LoginEnv).LoginEnv(append(hostEnv(home), "CLAUDE_SECURESTORAGE_CONFIG_DIR="+store))
	if got := a.(agent.SignInReporter).SignInStatus(context.Background(), env, nil); got.State != agent.StateSignedOut {
		t.Fatalf("state = %q (reason %q), want %q", got.State, got.Reason, agent.StateSignedOut)
	}
}

// The plugins of the host are installed once, in the default directory, and every account of
// Claude Code loads them through the links.
func TestRealClaudeAccountSharesThePluginsOfTheHost(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	path := realProgram(t, "claude")
	if err := exec.CommandContext(t.Context(), path, "--version").Run(); err != nil { //nolint:gosec // the program of the test
		t.Skipf("claude does not run: %v", err)
	}
	market := localPlugin(t)
	home := t.TempDir()
	run(t, hostEnv(home), path, "plugin", "marketplace", "add", market)
	run(t, hostEnv(home), path, "plugin", "install", "shared@local")

	dir, warnings, err := accounts.Prepare(home, gen.Claude, "work-2", t.TempDir())
	if err != nil || len(warnings) > 0 {
		t.Fatal(err, warnings)
	}
	out := run(t, agent.Claude{Dir: dir}.LoginEnv(hostEnv(home)), path, "plugin", "list")
	if !strings.Contains(out, "shared@local") || !strings.Contains(out, "enabled") || strings.Contains(out, "disabled") {
		t.Fatalf("plugin list of the account:\n%s", out)
	}
}

// A first start of a further account shows no dialog a person would have to answer: the
// onboarding is done and the work directory trusted.
func TestRealClaudeFirstStartOfAnAccount(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	path := realProgram(t, "claude")
	if err := exec.CommandContext(t.Context(), path, "--version").Run(); err != nil { //nolint:gosec // the program of the test
		t.Skipf("claude does not run: %v", err)
	}
	home := t.TempDir()
	// startRealClaude works in home/work and reads the login directory given to it.
	dir, _, err := accounts.Prepare(home, gen.Claude, "work-2", filepath.Join(home, "work"))
	if err != nil {
		t.Fatal(err)
	}
	dialogs, end, screen := startRealClaude(t, path, home, dir)
	t.Logf("dialogs seen: %v, end: %s", dialogs, end)
	if slices.Contains(dialogs, "theme") || slices.Contains(dialogs, "workspace trust") || (end != "blocked: not logged in" && end != "working") {
		t.Fatalf("dialogs %v, end %q; the last screen:\n%s", dialogs, end, screen)
	}
}

func localPlugin(t *testing.T) string {
	t.Helper()
	market := t.TempDir()
	for name, content := range map[string]string{
		".claude-plugin/marketplace.json":   `{"name":"local","owner":{"name":"test"},"plugins":[{"name":"shared","source":"./shared"}]}`,
		"shared/.claude-plugin/plugin.json": `{"name":"shared","version":"1.0.0"}`,
	} {
		file := filepath.Join(market, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return market
}

func TestRealCodexAccountSharesThePluginsOfTheHost(t *testing.T) {
	path := realProgram(t, "codex")
	home := t.TempDir()
	env := hostEnv(home)
	early, _, err := accounts.Prepare(home, gen.Codex, "work-2", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(early, "plugins"), 0o700); err != nil {
		t.Fatal(err)
	}
	run(t, env, path, "plugin", "marketplace", "add", localPlugin(t))
	run(t, env, path, "plugin", "add", "shared@local")
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	check := runner.PluginCheck{Programs: []gen.AgentType{gen.Codex}, Required: []string{"shared@local"}, Accounts: []wire.AccountRef{{AgentType: gen.Codex, Login: "work-2"}, {AgentType: gen.Codex, Login: "new"}}}
	before := check.Run(t.Context(), home)
	if len(before.Warnings) != 1 || len(before.Problems) != 1 || !strings.Contains(before.Problems[0], "work-2 requires shared@local") {
		t.Fatalf("before update: %+v", before)
	}
	if _, err := os.Lstat(filepath.Join(home, accounts.Dir, "codex", "new")); !os.IsNotExist(err) {
		t.Fatal("check created an account")
	}
	if info, err := os.Lstat(filepath.Join(early, "plugins")); err != nil || !info.IsDir() {
		t.Fatal("check changed the private directory")
	}
	check.Prepare = true
	after := check.Run(t.Context(), home)
	if len(after.Problems)+len(after.Warnings) != 0 {
		t.Fatalf("after update: %+v", after)
	}
	dir, warnings, err := accounts.Prepare(home, gen.Codex, "work-2", t.TempDir())
	if err != nil || len(warnings) > 0 {
		t.Fatal(err, warnings)
	}
	out := run(t, agent.Codex{Dir: dir}.LoginEnv(env), path, "plugin", "list", "--json", "--disable", "remote_plugin")
	if !strings.Contains(out, "shared@local") || !strings.Contains(out, "1.0.0") {
		t.Fatalf("inventory %s", out)
	}
}

func TestClaudeCheckUsesAccountInstallRecord(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	program := fakeProgram(t, `[{"id":"shared@local","enabled":true}]`, 0)
	if err := os.Symlink(program, filepath.Join(home, "claude")); err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(home, accounts.Dir, "claude", "work", "plugins")
	var valid []byte
	for _, dir := range []string{filepath.Join(home, ".claude", "plugins"), private} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		record := `{"plugins":{"shared@local":[{"installPath":"` + filepath.Join(dir, "payload") + `"}]}}`
		if err := os.WriteFile(filepath.Join(dir, "installed_plugins.json"), []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
		if dir == private {
			valid = []byte(record)
		} else {
			if err := os.Mkdir(filepath.Join(dir, "payload"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}
	check := runner.PluginCheck{Programs: []gen.AgentType{gen.Claude}, Accounts: []wire.AccountRef{{AgentType: gen.Claude, Login: "work"}}, Required: []string{"shared@local"}}
	recordPath := filepath.Join(private, "installed_plugins.json")
	for _, tc := range []struct {
		name   string
		record []byte
		ready  bool
	}{
		{"missing payload", valid, false},
		{"malformed record", []byte("{"), false},
		{"missing record", nil, false},
		{"restored", valid, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.record == nil {
				if err := os.Remove(recordPath); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(recordPath, tc.record, 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.ready {
				if err := os.Mkdir(filepath.Join(private, "payload"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for _, check.Prepare = range []bool{false, true} {
				report := check.Run(t.Context(), home)
				if tc.ready && len(report.Problems) != 0 || !tc.ready && (len(report.Problems) != 1 || !strings.Contains(report.Problems[0], "claude account work requires shared@local")) {
					t.Errorf("prepare %v: %+v", check.Prepare, report)
				}
			}
		})
	}
}

func TestCodexUpdateKeepsAccountLinks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	if err := os.Symlink(fakeProgram(t, `{"installed":[]}`, 0), filepath.Join(home, "codex")); err != nil {
		t.Fatal(err)
	}
	dir, _, err := accounts.Prepare(home, gen.Codex, "work", "")
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"config.toml", ".tmp/marketplaces", "skills"}
	for _, name := range append(names, "plugins") {
		if err := os.MkdirAll(filepath.Join(home, ".codex", name), 0o700); err != nil {
			t.Fatal(err)
		}
		local := filepath.Join(dir, name)
		if name == "plugins" {
			if err := os.Mkdir(local, 0o700); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Symlink("personal", local); err != nil {
			t.Fatal(err)
		}
	}
	check := runner.PluginCheck{Programs: []gen.AgentType{gen.Codex}, Accounts: []wire.AccountRef{{AgentType: gen.Codex, Login: "work"}}, Prepare: true}
	if report := check.Run(t.Context(), home); len(report.Problems)+len(report.Warnings) != 0 {
		t.Fatal(report)
	}
	for _, name := range names {
		if got, err := os.Readlink(filepath.Join(dir, name)); err != nil || got != "personal" {
			t.Errorf("%s link = %q, %v", name, got, err)
		}
	}
	if got, err := os.Readlink(filepath.Join(dir, "plugins")); err != nil || got != filepath.Join(home, ".codex", "plugins") {
		t.Errorf("plugins link = %q, %v", got, err)
	}
}
