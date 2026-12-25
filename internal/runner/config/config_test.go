// SPDX-License-Identifier: Elastic-2.0

package config_test

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
)

func lookup(env map[string]string) config.Lookup {
	return func(name string) (string, bool) {
		v, ok := env[name]
		return v, ok
	}
}

// absPath is the absolute form of a path as the config makes it. On Windows that adds the drive.
func absPath(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestResolve(t *testing.T) {
	t.Parallel()
	tokenFile := writeFile(t, "token", "  file-token\n")
	tests := []struct {
		name    string
		flags   config.Sources
		file    config.File
		env     map[string]string
		check   func(*testing.T, config.Config)
		wantErr string
	}{
		{
			name: "env only",
			env:  map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://api.example.com", "WINDKRAFT_RUNNER_TOKEN": "t0k", "WINDKRAFT_RUNNER_WORK_DIR": "/var/lib/wk"},
			check: func(t *testing.T, c config.Config) {
				if c.ServerURL != "https://api.example.com" || c.Token.Reveal() != "t0k" || c.WorkDir != absPath(t, "/var/lib/wk") || c.ClaudeBinary != "claude" || c.LogLevel != slog.LevelInfo {
					t.Fatalf("unexpected %+v", c)
				}
			},
		},
		{
			name:  "flag beats env beats file",
			flags: config.Sources{ServerURL: "https://flag.example.com", LogLevel: "debug"},
			file:  config.File{Server: "https://file.example.com", WorkDir: "/file", LogLevel: "error"},
			env:   map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://env.example.com", "WINDKRAFT_RUNNER_WORK_DIR": "/env", "WINDKRAFT_RUNNER_TOKEN": "x"},
			check: func(t *testing.T, c config.Config) {
				if c.ServerURL != "https://flag.example.com" || c.WorkDir != absPath(t, "/env") || c.LogLevel != slog.LevelDebug {
					t.Fatalf("unexpected %+v", c)
				}
			},
		},
		{
			name: "token from file",
			env:  map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://a.example.com", "WINDKRAFT_RUNNER_TOKEN_FILE": tokenFile},
			check: func(t *testing.T, c config.Config) {
				if c.Token.Reveal() != "file-token" {
					t.Fatal("token not read from file")
				}
			},
		},
		{name: "loopback http allowed", env: map[string]string{"WINDKRAFT_RUNNER_SERVER": "http://127.0.0.1:8080", "WINDKRAFT_RUNNER_TOKEN": "x"}},
		{name: "remote http refused", env: map[string]string{"WINDKRAFT_RUNNER_SERVER": "http://api.example.com", "WINDKRAFT_RUNNER_TOKEN": "x"}, wantErr: "https"},
		{name: "wss refused", env: map[string]string{"WINDKRAFT_RUNNER_SERVER": "wss://api.example.com", "WINDKRAFT_RUNNER_TOKEN": "x"}, wantErr: `scheme "wss" is not https`},
		{name: "loopback ws refused", env: map[string]string{"WINDKRAFT_RUNNER_SERVER": "ws://127.0.0.1:8080", "WINDKRAFT_RUNNER_TOKEN": "x"}, wantErr: `scheme "ws" is not https`},
		{name: "no server", env: map[string]string{"WINDKRAFT_RUNNER_TOKEN": "x"}, wantErr: "server URL is required"},
		{name: "no token", env: map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://a.example.com"}, wantErr: "token is required"},
		{name: "token with space", env: map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://a.example.com", "WINDKRAFT_RUNNER_TOKEN": "a b"}, wantErr: "white space"},
		{name: "bad level", env: map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://a.example.com", "WINDKRAFT_RUNNER_TOKEN": "x", "WINDKRAFT_RUNNER_LOG_LEVEL": "loud"}, wantErr: "log level"},
		{name: "server with query", env: map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://a.example.com/?x=1", "WINDKRAFT_RUNNER_TOKEN": "x"}, wantErr: "query"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := config.Resolve(tt.flags, tt.file, lookup(tt.env))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tt.check != nil {
				tt.check(t, cfg)
			}
		})
	}
}

func TestSecretNeverPrints(t *testing.T) {
	t.Parallel()
	s := config.Secret("super-secret")
	for _, out := range []string{fmt.Sprint(s), fmt.Sprintf("%v %+v %#v %s", s, s, s, s), fmt.Sprint(config.Config{Token: s})} {
		if strings.Contains(out, "super-secret") {
			t.Fatalf("secret leaked: %s", out)
		}
	}
}

func TestLoadFile(t *testing.T) {
	t.Parallel()
	p := writeFile(t, "c.yaml", "server: https://a.example.com\nlog_level: warn\nclaude_binary: /opt/claude\n")
	f, err := config.LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if f.Server != "https://a.example.com" || f.LogLevel != "warn" || f.ClaudeBinary == nil || *f.ClaudeBinary != "/opt/claude" {
		t.Fatalf("unexpected %+v", f)
	}
	if _, err := config.LoadFile(writeFile(t, "bad.yaml", "token: abc\n")); err == nil {
		t.Fatal("a token key in the file must be refused")
	}
	if _, err := config.LoadFile(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing file accepted")
	}
	if _, err := config.LoadFile(writeFile(t, "empty.yaml", "")); err != nil {
		t.Fatalf("empty file: %v", err)
	}
	if f, err := config.LoadFile(""); err != nil || f.Server != "" {
		t.Fatal("empty path must give an empty file")
	}
}

func TestConnectURL(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"https://api.example.com":       "wss://api.example.com/v1/runner/connect",
		"https://api.example.com/":      "wss://api.example.com/v1/runner/connect",
		"http://127.0.0.1:8080":         "ws://127.0.0.1:8080/v1/runner/connect",
		"https://example.com/windkraft": "wss://example.com/windkraft/v1/runner/connect",
	}
	for in, want := range tests {
		got, err := config.Config{ServerURL: in}.ConnectURL()
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v, want %q", in, got, err, want)
		}
	}
}

func TestResolvePolicy(t *testing.T) {
	t.Parallel()
	base := map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://a.example.com", "WINDKRAFT_RUNNER_TOKEN": "x"}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	cfg, err := config.Resolve(config.Sources{}, config.File{AllowedRepositories: []string{"file"}},
		lookup(with(map[string]string{"WINDKRAFT_RUNNER_ALLOWED_REPOSITORIES": "example/shop"})))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Policy.Repositories[0] != "example/shop" {
		t.Fatalf("policy %+v", cfg.Policy)
	}
}

func TestResolveFlagsAndMergeSetting(t *testing.T) {
	t.Parallel()
	base := map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://a.example.com", "WINDKRAFT_RUNNER_TOKEN": "x"}
	cfg, err := config.Resolve(config.Sources{}, config.File{}, lookup(base))
	if err != nil || cfg.AllowMergeWithoutChecks {
		t.Fatalf("%+v %v", cfg, err)
	}
	base["WINDKRAFT_RUNNER_ALLOW_MERGE_WITHOUT_CHECKS"] = "true"
	if cfg, err = config.Resolve(config.Sources{}, config.File{}, lookup(base)); err != nil || !cfg.AllowMergeWithoutChecks {
		t.Fatalf("%+v %v", cfg, err)
	}
	// A flag wins over the environment, the environment over the file.
	yes, no := true, false
	if cfg, err = config.Resolve(config.Sources{AllowMergeWithoutChecks: &yes}, config.File{}, lookup(map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://a.example.com", "WINDKRAFT_RUNNER_TOKEN": "x", "WINDKRAFT_RUNNER_ALLOW_MERGE_WITHOUT_CHECKS": "false"})); err != nil || !cfg.AllowMergeWithoutChecks {
		t.Fatalf("flag true with environment false: %+v %v", cfg, err)
	}
	if cfg, err = config.Resolve(config.Sources{AllowMergeWithoutChecks: &no}, config.File{AllowMergeWithoutChecks: true}, lookup(base)); err != nil || cfg.AllowMergeWithoutChecks {
		t.Fatalf("flag false with environment true and file true: %+v %v", cfg, err)
	}
	if cfg, err = config.Resolve(config.Sources{}, config.File{AllowMergeWithoutChecks: true}, lookup(map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://a.example.com", "WINDKRAFT_RUNNER_TOKEN": "x", "WINDKRAFT_RUNNER_ALLOW_MERGE_WITHOUT_CHECKS": "false"})); err != nil || cfg.AllowMergeWithoutChecks {
		t.Fatalf("environment false with file true: %+v %v", cfg, err)
	}
	base["WINDKRAFT_RUNNER_ALLOW_MERGE_WITHOUT_CHECKS"] = "maybe"
	if _, err = config.Resolve(config.Sources{}, config.File{}, lookup(base)); err == nil {
		t.Fatal("a bad boolean was accepted")
	}
}

func TestUsageCollectionIsOnByDefaultAndSwitchable(t *testing.T) {
	t.Parallel()
	base := map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://a.example.com", "WINDKRAFT_RUNNER_TOKEN": "x"}
	cfg, err := config.Resolve(config.Sources{}, config.File{}, lookup(base))
	if err != nil || !cfg.Usage {
		t.Fatalf("default: %+v %v", cfg, err)
	}
	yes, no := true, false
	if cfg, err = config.Resolve(config.Sources{}, config.File{Usage: &no}, lookup(base)); err != nil || cfg.Usage {
		t.Fatalf("file false: %+v %v", cfg, err)
	}
	base["WINDKRAFT_RUNNER_USAGE"] = "false"
	if cfg, err = config.Resolve(config.Sources{}, config.File{Usage: &yes}, lookup(base)); err != nil || cfg.Usage {
		t.Fatalf("environment false over file true: %+v %v", cfg, err)
	}
	if cfg, err = config.Resolve(config.Sources{Usage: &yes}, config.File{}, lookup(base)); err != nil || !cfg.Usage {
		t.Fatalf("flag true over environment false: %+v %v", cfg, err)
	}
	base["WINDKRAFT_RUNNER_USAGE"] = "maybe"
	if _, err = config.Resolve(config.Sources{}, config.File{}, lookup(base)); err == nil {
		t.Fatal("a bad boolean was accepted")
	}
}

func TestAgentBinaries(t *testing.T) {
	t.Parallel()
	base := map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://api.example.com", "WINDKRAFT_RUNNER_TOKEN": "t0k", "WINDKRAFT_RUNNER_WORK_DIR": "/var/lib/wk"}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	tests := []struct {
		name  string
		flags config.Sources
		file  config.File
		env   map[string]string
		want  config.Binaries
	}{
		{"default: claude on, the others off", config.Sources{}, config.File{}, nil, config.Binaries{Claude: "claude"}},
		{"an empty claude_binary in the file turns claude off", config.Sources{}, config.File{ClaudeBinary: new("")}, nil, config.Binaries{}},
		{"the environment wins over an empty claude_binary", config.Sources{}, config.File{ClaudeBinary: new("")}, map[string]string{"WINDKRAFT_RUNNER_CLAUDE_BINARY": "/env/claude"}, config.Binaries{Claude: "/env/claude"}},
		{"a flag wins over an empty claude_binary", config.Sources{ClaudeBinary: "/flag/claude"}, config.File{ClaudeBinary: new("")}, nil, config.Binaries{Claude: "/flag/claude"}},
		{"env", config.Sources{}, config.File{}, map[string]string{"WINDKRAFT_RUNNER_CODEX_BINARY": "/env/codex", "WINDKRAFT_RUNNER_OPENCODE_BINARY": "/env/opencode"}, config.Binaries{Claude: "claude", Codex: "/env/codex", OpenCode: "/env/opencode"}},
		{"file", config.Sources{}, config.File{CodexBinary: "/file/codex", OpenCodeBinary: "/file/opencode"}, nil, config.Binaries{Claude: "claude", Codex: "/file/codex", OpenCode: "/file/opencode"}},
		{
			"flag beats env beats file",
			config.Sources{CodexBinary: "/flag/codex"},
			config.File{CodexBinary: "/file/codex", OpenCodeBinary: "/file/opencode"},
			map[string]string{"WINDKRAFT_RUNNER_CODEX_BINARY": "/env/codex", "WINDKRAFT_RUNNER_OPENCODE_BINARY": "/env/opencode"},
			config.Binaries{Claude: "claude", Codex: "/flag/codex", OpenCode: "/env/opencode"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := with(tt.env)
			cfg, err := config.Resolve(tt.flags, tt.file, lookup(env))
			if err != nil {
				t.Fatal(err)
			}
			if got := (config.Binaries{Claude: cfg.ClaudeBinary, Codex: cfg.CodexBinary, OpenCode: cfg.OpenCodeBinary}); got != tt.want {
				t.Errorf("Resolve: got %+v, want %+v", got, tt.want)
			}
			if got := config.ResolveBinaries(tt.flags, tt.file, lookup(env)); got != tt.want {
				t.Errorf("ResolveBinaries: got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestLoadFileAgentBinaries(t *testing.T) {
	t.Parallel()
	p := writeFile(t, "c.yaml", "codex_binary: /opt/codex\nopencode_binary: /opt/opencode\n")
	f, err := config.LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if f.CodexBinary != "/opt/codex" || f.OpenCodeBinary != "/opt/opencode" {
		t.Fatalf("unexpected %+v", f)
	}
}

func TestRequireEnabledPluginsIsOnByDefaultAndSwitchable(t *testing.T) {
	t.Parallel()
	yes, no := true, false
	for _, tc := range []struct {
		name      string
		flag      *bool
		env, file string
		want      bool
		wantErr   bool
	}{
		{name: "default", want: true},
		{name: "file false", file: "require_enabled_plugins: false\n"},
		{name: "file true", file: "require_enabled_plugins: true\n", want: true},
		{name: "a file without the key", file: "log_level: debug\n", want: true},
		{name: "environment true over file false", file: "require_enabled_plugins: false\n", env: "true", want: true},
		{name: "environment false", env: "false"},
		{name: "flag false over environment true", flag: &no, env: "true"},
		{name: "flag true over environment false", flag: &yes, env: "false", want: true},
		{name: "a bad boolean", env: "maybe", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://a.example.com", "WINDKRAFT_RUNNER_TOKEN": "x"}
			if tc.env != "" {
				env["WINDKRAFT_RUNNER_REQUIRE_ENABLED_PLUGINS"] = tc.env
			}
			file, err := config.LoadFile(writeFile(t, "c.yaml", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Resolve(config.Sources{RequireEnabledPlugins: tc.flag}, file, lookup(env))
			if tc.wantErr {
				if err == nil {
					t.Fatal("a bad boolean was accepted")
				}
				return
			}
			if err != nil || cfg.RequireEnabledPlugins != tc.want {
				t.Fatalf("got %v %v, want %v", cfg.RequireEnabledPlugins, err, tc.want)
			}
		})
	}
}

func TestResolveRequiredPlugins(t *testing.T) {
	t.Parallel()
	base := map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://a.example.com", "WINDKRAFT_RUNNER_TOKEN": "x"}
	with := func(key, value string) map[string]string {
		m := map[string]string{key: value}
		for k, v := range base {
			m[k] = v
		}
		return m
	}
	skills := config.PluginRequirement{ID: "skills@market"}
	pinned := config.PluginRequirement{ID: "tools@market", Version: "1.2.3"}

	tests := []struct {
		name    string
		flags   config.Sources
		file    config.File
		env     map[string]string
		want    []config.PluginRequirement
		wantErr string
	}{
		{name: "unset", env: base},
		{name: "file", file: config.File{RequiredPlugins: []string{"skills@market", "tools@market:1.2.3"}}, env: base, want: []config.PluginRequirement{skills, pinned}},
		{name: "environment wins over the file", file: config.File{RequiredPlugins: []string{"tools@market:1.2.3"}}, env: with("WINDKRAFT_RUNNER_REQUIRED_PLUGINS", "skills@market"), want: []config.PluginRequirement{skills}},
		{name: "environment is a comma list", env: with("WINDKRAFT_RUNNER_REQUIRED_PLUGINS", "skills@market, tools@market:1.2.3"), want: []config.PluginRequirement{skills, pinned}},
		{name: "flag wins over the environment", flags: config.Sources{RequiredPlugins: []string{"tools@market:1.2.3"}}, env: with("WINDKRAFT_RUNNER_REQUIRED_PLUGINS", "skills@market"), want: []config.PluginRequirement{pinned}},
		{name: "no marketplace", file: config.File{RequiredPlugins: []string{"skills"}}, env: base, wantErr: `required plugin "skills"`},
		{name: "empty version", file: config.File{RequiredPlugins: []string{"skills@market:"}}, env: base, wantErr: `required plugin "skills@market:"`},
		{name: "a space", flags: config.Sources{RequiredPlugins: []string{"skills @market"}}, env: base, wantErr: `required plugin "skills @market"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := config.Resolve(tt.flags, tt.file, lookup(tt.env))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want one with %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(cfg.RequiredPlugins, tt.want) {
				t.Fatalf("required plugins = %+v, want %+v", cfg.RequiredPlugins, tt.want)
			}
		})
	}
}

func TestRequiredPluginString(t *testing.T) {
	t.Parallel()
	if got := (config.PluginRequirement{ID: "a@b", Version: "1"}).String(); got != "a@b:1" {
		t.Fatal(got)
	}
	if got := (config.PluginRequirement{ID: "a@b"}).String(); got != "a@b" {
		t.Fatal(got)
	}
}

func TestLoadFileTellsAMissingClaudeBinaryFromAnEmptyOne(t *testing.T) {
	t.Parallel()
	for content, want := range map[string]*string{"log_level: info\n": nil, "claude_binary: \"\"\n": new("")} {
		f, err := config.LoadFile(writeFile(t, "c.yaml", content))
		if err != nil {
			t.Fatal(err)
		}
		if (f.ClaudeBinary == nil) != (want == nil) || (want != nil && *f.ClaudeBinary != *want) {
			t.Errorf("%q: claude_binary = %v", content, f.ClaudeBinary)
		}
	}
}

func TestAgentEnvFromFlagEnvironmentAndFile(t *testing.T) {
	t.Parallel()
	base := map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://a.example.com", "WINDKRAFT_RUNNER_TOKEN": "x"}
	with := map[string]string{"WINDKRAFT_RUNNER_SERVER": "https://a.example.com", "WINDKRAFT_RUNNER_TOKEN": "x", "WINDKRAFT_RUNNER_AGENT_ENV": "FROM_ENV, SECOND"}
	file, err := config.LoadFile(writeFile(t, "config.yaml", "agent_env:\n  - FROM_FILE\n"))
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		flags []string
		env   map[string]string
		want  []string
	}{
		"file":                  {env: base, want: []string{"FROM_FILE"}},
		"environment over file": {env: with, want: []string{"FROM_ENV", "SECOND"}},
		"flag over environment": {flags: []string{"FROM_FLAG"}, env: with, want: []string{"FROM_FLAG"}},
	} {
		cfg, err := config.Resolve(config.Sources{AgentEnv: c.flags}, file, lookup(c.env))
		if err != nil || !slices.Equal(cfg.AgentEnv, c.want) {
			t.Errorf("%s: %v %v, want %v", name, cfg.AgentEnv, err, c.want)
		}
	}
	for _, bad := range []string{"WINDKRAFT_TOKEN", "WINDKRAFT_RUNNER_TOKEN", "WK_RUN_ID", "TERM", "1A", "A=B", "A*", "A B"} {
		if _, err := config.Resolve(config.Sources{AgentEnv: []string{bad}}, config.File{}, lookup(base)); err == nil || !strings.Contains(err.Error(), "agent env") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// check --run reads the list without the rest of the settings.
func TestAgentEnv(t *testing.T) {
	t.Parallel()
	file := config.File{AgentEnv: []string{"FROM_FILE"}}
	env := map[string]string{"WINDKRAFT_RUNNER_AGENT_ENV": "FROM_ENV, SECOND"}
	for name, c := range map[string]struct {
		flags []string
		env   map[string]string
		want  []string
	}{
		"file":                  {want: []string{"FROM_FILE"}},
		"environment over file": {env: env, want: []string{"FROM_ENV", "SECOND"}},
		"flag over environment": {flags: []string{"FROM_FLAG"}, env: env, want: []string{"FROM_FLAG"}},
	} {
		got, err := config.AgentEnv(config.Sources{AgentEnv: c.flags}, file, lookup(c.env))
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v %v, want %v", name, got, err, c.want)
		}
	}
	if _, err := config.AgentEnv(config.Sources{AgentEnv: []string{"TERM"}}, config.File{}, lookup(nil)); err == nil {
		t.Error("TERM was not refused")
	}
}

// The check of a host starts programs with these settings, so a refused value must not reach them.
func TestReadLeavesRefusedValuesOut(t *testing.T) {
	t.Parallel()
	home, tools := t.TempDir(), t.TempDir()
	cfg, missing, wrong := config.Read(config.Sources{}, config.File{
		AgentEnv:          []string{"GOOD", "WINDKRAFT_RUNNER_TOKEN", "TERM"},
		BoundaryReadPaths: []string{tools, home},
	}, lookup(map[string]string{"HOME": home}))
	if !slices.Equal(cfg.AgentEnv, []string{"GOOD"}) || !slices.Equal(cfg.BoundaryReadPaths, []string{tools}) {
		t.Errorf("agent env %v, read paths %v", cfg.AgentEnv, cfg.BoundaryReadPaths)
	}
	if len(missing) != 2 || len(wrong) != 3 {
		t.Errorf("missing %v, wrong %v, want the server and the token, and one error for each refused value", missing, wrong)
	}
}
