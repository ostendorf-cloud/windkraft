// SPDX-License-Identifier: Elastic-2.0

package host_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
)

// script answers a call by its words: the program and its arguments joined by
// a space, with directory arguments cut to their last element. An unknown call
// is a program that is not installed.
type script struct {
	answers map[string]checks.Output
	calls   []string
}

func (s *script) exec(_ context.Context, name string, args ...string) (checks.Output, error) {
	words := []string{name}
	for i, a := range args {
		if a == "-C" || (i > 0 && args[i-1] == "-C") {
			continue // the directory differs in every test
		}
		words = append(words, a)
	}
	key := strings.Join(words, " ")
	s.calls = append(s.calls, key)
	out, ok := s.answers[key]
	if !ok {
		return checks.Output{}, errors.New("program " + name + " not found")
	}
	return out, nil
}

const pluginList = `[{"id":"skills@market","version":"1.2.0","enabled":true,"installPath":""}]`

func hostScript() *script {
	return &script{answers: map[string]checks.Output{
		"claude --version":                                 {Stdout: "2.1.0"},
		"claude plugin list --json":                        {Stdout: pluginList},
		"git init --quiet":                                 {},
		"git commit --quiet --allow-empty -S -m preflight": {},
	}}
}

func hostInput(required ...config.PluginRequirement) host.Input {
	return host.Input{
		Agents:   []host.Agent{{Type: "claude", Program: "claude", PluginProgram: "claude"}},
		Required: required, Dir: "",
	}
}

func TestHostPreflight(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		mutate   func(*script)
		required []config.PluginRequirement
		want     []string
	}{
		{name: "everything passes"},
		{name: "required plugin loaded", required: []config.PluginRequirement{{ID: "skills@market"}}},
		{name: "required plugin with its version", required: []config.PluginRequirement{{ID: "skills@market", Version: "1.2.0"}}},
		{
			name:   "the agent binary is missing",
			mutate: func(s *script) { delete(s.answers, "claude --version") },
			want:   []string{"the agent program claude does not run"},
		},
		{
			name:   "the agent binary fails",
			mutate: func(s *script) { s.answers["claude --version"] = checks.Output{ExitCode: 3, Stderr: "boom\n"} },
			want:   []string{"the agent program claude does not run: --version exited with code 3: boom"},
		},
		{
			name:     "a required plugin is missing",
			required: []config.PluginRequirement{{ID: "other@market"}},
			want:     []string{"the required plugin other@market is not loaded"},
		},
		{
			name:     "a required plugin has another version",
			required: []config.PluginRequirement{{ID: "skills@market", Version: "2.0.0"}},
			want:     []string{"the required plugin skills@market needs version 2.0.0, loaded: 1.2.0"},
		},
		{
			name: "only another worktree has the required version",
			mutate: func(s *script) {
				s.answers["claude plugin list --json"] = checks.Output{Stdout: `[
				 {"id":"skills@market","version":"2.0.0","enabled":true,"projectPath":"/work/other"},
				 {"id":"skills@market","version":"1.2.0","enabled":true}]`}
			},
			required: []config.PluginRequirement{{ID: "skills@market", Version: "2.0.0"}},
			want:     []string{"the required plugin skills@market needs version 2.0.0, loaded: 1.2.0"},
		},
		{
			name: "only another worktree has the required plugin",
			mutate: func(s *script) {
				s.answers["claude plugin list --json"] = checks.Output{Stdout: `[{"id":"skills@market","version":"1.2.0","enabled":true,"projectPath":"/work/other"}]`}
			},
			required: []config.PluginRequirement{{ID: "skills@market"}},
			want:     []string{"the required plugin skills@market is not loaded"},
		},
		{
			name:     "the plugins cannot be listed",
			mutate:   func(s *script) { delete(s.answers, "claude plugin list --json") },
			required: []config.PluginRequirement{{ID: "skills@market"}},
			want:     []string{"the loaded plugins cannot be listed"},
		},
		{
			name: "git cannot sign",
			mutate: func(s *script) {
				s.answers["git commit --quiet --allow-empty -S -m preflight"] = checks.Output{ExitCode: 128, Stderr: "error: gpg failed to sign the data\n"}
			},
			want: []string{"git cannot sign a commit: error: gpg failed to sign the data"},
		},
		{
			name:   "git cannot init",
			mutate: func(s *script) { s.answers["git init --quiet"] = checks.Output{ExitCode: 1} },
			want:   []string{"git signing cannot be tested"},
		},
		{
			name:     "plugins are not checked for an agent that loads none",
			mutate:   func(s *script) { delete(s.answers, "claude plugin list --json") },
			required: []config.PluginRequirement{{ID: "skills@market"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := hostScript()
			if tt.mutate != nil {
				tt.mutate(s)
			}
			in := hostInput(tt.required...)
			in.Dir = t.TempDir()
			if tt.name == "plugins are not checked for an agent that loads none" {
				in.Agents[0].PluginProgram = ""
			}
			got := host.Preflight(t.Context(), s.exec, in)
			if len(got) != len(tt.want) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			for i, want := range tt.want {
				if !strings.HasPrefix(got[i], want) {
					t.Errorf("problem %d = %q, want it to start with %q", i, got[i], want)
				}
			}
			// The scratch directory of the signing check is removed.
			if entries, err := os.ReadDir(in.Dir); err != nil || len(entries) != 0 {
				t.Errorf("scratch directory holds %v, %v", entries, err)
			}
		})
	}
}

func repositoryScript() *script {
	return &script{answers: map[string]checks.Output{
		"mise --version": {Stdout: "2026.1.0"},
		"mise install":   {},
		"git push --dry-run origin HEAD:refs/heads/windkraft-preflight-run1": {},
	}}
}

const pushDryRun = "git push --dry-run origin HEAD:refs/heads/windkraft-preflight-run1"

func TestRepositoryPreflight(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		miseFile string
		mutate   func(*script)
		want     []string
		noMise   bool
		cause    gen.RunnerNotReadyCause
		push     bool
	}{
		{name: "no mise file calls no mise", noMise: true},
		{name: "mise.toml and everything passes", miseFile: "mise.toml"},
		{name: ".mise.toml counts", miseFile: ".mise.toml"},
		{
			name: "mise is not installed", miseFile: "mise.toml",
			mutate: func(s *script) { delete(s.answers, "mise --version") },
			want:   []string{"the repository has a mise.toml and mise is not installed"},
		},
		{
			name: "mise install fails", miseFile: "mise.toml",
			mutate: func(s *script) {
				s.answers["mise install"] = checks.Output{ExitCode: 1, Stderr: "one\ntwo\nmise ERROR tool x not found\n"}
			},
			want: []string{"mise install failed in the repository: one / two / mise ERROR tool x not found"},
		},
		{
			name: "push dry run fails",
			mutate: func(s *script) {
				s.answers[pushDryRun] = checks.Output{ExitCode: 128, Stderr: "remote: denied\n"}
			},
			want:   []string{"git cannot push to the repository: remote: denied"},
			noMise: true,
		},
		{
			name: "push fails with an error of the host",
			mutate: func(s *script) {
				s.answers[pushDryRun] = checks.Output{ExitCode: 128, Stderr: "fatal: Authentication failed for 'x'\n"}
			},
			want:   []string{"git cannot push to the repository"},
			noMise: true, cause: gen.Login, push: true,
		},
		{
			name: "mise install fails with an error of the host", miseFile: "mise.toml",
			mutate: func(s *script) {
				s.answers["mise install"] = checks.Output{ExitCode: 1, Stderr: "curl: (6) Could not resolve host: example.com\n"}
			},
			want:  []string{"mise install failed in the repository"},
			cause: gen.Network,
		},
		{
			name: "both fail without an error of the host", miseFile: "mise.toml",
			mutate: func(s *script) {
				s.answers["mise install"] = checks.Output{ExitCode: 1, Stderr: "mise ERROR tool x not found\n"}
				s.answers[pushDryRun] = checks.Output{ExitCode: 128, Stderr: "remote: Authentication failed\n"}
			},
			want: []string{"mise install failed in the repository", "git cannot push to the repository"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			worktree := t.TempDir()
			if tt.miseFile != "" {
				if err := os.WriteFile(filepath.Join(worktree, tt.miseFile), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			s := repositoryScript()
			// The install call carries the worktree after -C: the script drops it.
			if tt.mutate != nil {
				tt.mutate(s)
			}
			result := host.RepositoryPreflight(t.Context(), s.exec, s.exec, worktree, "run1")
			if result.Cause != tt.cause || result.Push != tt.push {
				t.Errorf("cause = %q, push = %v, want %q, %v", result.Cause, result.Push, tt.cause, tt.push)
			}
			got := result.Problems
			if len(got) != len(tt.want) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			for i, want := range tt.want {
				if !strings.HasPrefix(got[i], want) {
					t.Errorf("problem %d = %q, want it to start with %q", i, got[i], want)
				}
			}
			for _, call := range s.calls {
				if tt.miseFile == "" && strings.HasPrefix(call, "mise") {
					t.Errorf("called %q for a repository without mise.toml", call)
				}
			}
		})
	}
}

func TestSignInProblems(t *testing.T) {
	t.Parallel()
	agents := []host.Agent{
		{Type: "claude", Program: "claude"},
		{Type: "codex", Program: "codex"},
		{Type: "opencode", Program: "opencode"},
	}
	signedIn := map[string]checks.Output{
		"claude auth status": {Stdout: `{"loggedIn": true, "authMethod": "oauth"}`},
		"codex login status": {Stdout: "Logged in"},
		"opencode auth list": {Stdout: "1 credentials"},
	}
	tests := []struct {
		name   string
		mutate func(map[string]checks.Output)
		want   []string
	}{
		{name: "all signed in"},
		{
			name: "claude signed out",
			mutate: func(m map[string]checks.Output) {
				m["claude auth status"] = checks.Output{ExitCode: 1, Stdout: `{"loggedIn": false, "authMethod": "none"}`}
			},
			want: []string{"the agent claude reports that it is not signed in"},
		},
		{
			name: "claude answer that cannot be read",
			mutate: func(m map[string]checks.Output) {
				m["claude auth status"] = checks.Output{ExitCode: 1, Stdout: "garbage"}
			},
		},
		{
			name:   "codex signed out",
			mutate: func(m map[string]checks.Output) { m["codex login status"] = checks.Output{ExitCode: 1} },
			want:   []string{"the agent codex reports that it is not signed in"},
		},
		{
			name:   "opencode without credentials",
			mutate: func(m map[string]checks.Output) { m["opencode auth list"] = checks.Output{Stdout: "0 credentials"} },
			want:   []string{"the agent opencode reports that it is not signed in"},
		},
		{
			name:   "a program that is missing gives no problem",
			mutate: func(m map[string]checks.Output) { delete(m, "codex login status") },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			answers := map[string]checks.Output{}
			for k, v := range signedIn {
				answers[k] = v
			}
			if tt.mutate != nil {
				tt.mutate(answers)
			}
			s := &script{answers: answers}
			got := host.SignInProblems(t.Context(), s.exec, agents)
			if len(got) != len(tt.want) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			for i, want := range tt.want {
				if !strings.HasPrefix(got[i], want) {
					t.Errorf("problem %d = %q, want it to start with %q", i, got[i], want)
				}
			}
		})
	}
}

// The server loses a run that stays starting for engine.StartingTimeout. The
// preflight, the clone between its two parts and the start of the agent must
// fit in it with a margin.
func TestPreflightLimitsFitInTheStartingTimeout(t *testing.T) {
	t.Parallel()
	const margin = 3 * time.Minute // for the clone and the start of the agent
	if host.MiseTimeout >= host.RepositoryTimeout {
		t.Errorf("mise install (%s) must end before the repository checks (%s)", host.MiseTimeout, host.RepositoryTimeout)
	}
	if total := host.HostTimeout + host.RepositoryTimeout + margin; total > engine.StartingTimeout {
		t.Errorf("host %s + repository %s + margin %s = %s, more than the starting timeout %s",
			host.HostTimeout, host.RepositoryTimeout, margin, total, engine.StartingTimeout)
	}
}

// installCodex writes files into a folder: a native program starts as an ELF
// file does, and the mode says whether it can be run.
func installCodex(t *testing.T, dir, name, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPreflightCodeModeHost(t *testing.T) {
	t.Parallel()
	const native, wrapper = "\x7fELF program", "#!/bin/sh\nexec codex\n"
	const second = "codex-code-mode-host"
	tests := []struct {
		name string
		// files installs into dir and returns the program the runner is configured with.
		files   func(t *testing.T, dir string) string
		version string
		missing bool
	}{
		{name: "both files", files: func(t *testing.T, dir string) string {
			installCodex(t, dir, second, native, 0o700)
			return installCodex(t, dir, "codex", native, 0o700)
		}},
		{name: "the second file is missing", missing: true, files: func(t *testing.T, dir string) string {
			return installCodex(t, dir, "codex", native, 0o700)
		}},
		{name: "a newer version", version: "codex-cli 1.0.0", missing: true, files: func(t *testing.T, dir string) string {
			return installCodex(t, dir, "codex", native, 0o700)
		}},
		{name: "the name of a release asset", missing: true, files: func(t *testing.T, dir string) string {
			return installCodex(t, dir, "codex-x86_64-unknown-linux-musl", native, 0o700)
		}},
		{name: "the second file cannot be run", missing: true, files: func(t *testing.T, dir string) string {
			installCodex(t, dir, second, native, 0o600)
			return installCodex(t, dir, "codex", native, 0o700)
		}},
		{name: "a link to the program is followed", missing: true, files: func(t *testing.T, dir string) string {
			link := filepath.Join(t.TempDir(), "codex")
			if err := os.Symlink(installCodex(t, dir, "codex", native, 0o700), link); err != nil {
				t.Fatal(err)
			}
			return link
		}},
		{name: "a script", files: func(t *testing.T, dir string) string {
			return installCodex(t, dir, "codex", wrapper, 0o700)
		}},
		{name: "a link to another program", files: func(t *testing.T, dir string) string {
			link := filepath.Join(dir, "codex")
			if err := os.Symlink(installCodex(t, dir, "mise", native, 0o700), link); err != nil {
				t.Fatal(err)
			}
			return link
		}},
		{name: "an older version", version: "codex-cli 0.178.9", files: func(t *testing.T, dir string) string {
			return installCodex(t, dir, "codex", native, 0o700)
		}},
		{name: "a version that cannot be read", version: "codex", files: func(t *testing.T, dir string) string {
			return installCodex(t, dir, "codex", native, 0o700)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// The temporary directory can lie behind a link, and the text names the resolved folder.
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			program := tt.files(t, dir)
			version := tt.version
			if version == "" {
				version = "codex-cli 0.179.0"
			}
			s := hostScript()
			s.answers[program+" --version"] = checks.Output{Stdout: version + "\n"}
			got := host.Preflight(t.Context(), s.exec, host.Input{Agents: []host.Agent{{Type: "codex", Program: program}}, Dir: t.TempDir()})
			if !tt.missing {
				if len(got) != 0 {
					t.Fatalf("problems = %q, want none", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("problems = %q, want one", got)
			}
			number := strings.TrimPrefix(version, "codex-cli ")
			for _, want := range []string{
				"the agent program codex cannot run shell commands: " + second + " is missing",
				"Host set up by windkraft: run Update",
				"/releases/download/rust-v" + number + "/codex-package-",
				"-C '" + dir + "' --strip-components=1 --no-same-owner bin/" + second,
			} {
				if !strings.Contains(got[0], want) {
					t.Errorf("problem = %q, want it to hold %q", got[0], want)
				}
			}
		})
	}
}

// The runner cuts a problem after 500 bytes, and a cut command fails when
// somebody pastes it.
func TestCodeModeHostTextFitsTheRunnersPage(t *testing.T) {
	t.Parallel()
	const second = "codex-code-mode-host"
	tests := []struct {
		name, dir     string
		command, path bool
	}{
		{name: "the folder of the host setup", dir: "/opt/windkraft-runner/agents/codex/rust-v0.179.0", command: true},
		{name: "an install in a home directory", dir: "/home/build-runner/.local/share/mise/installs/codex/0.179.0", command: true},
		{name: "a folder too long for the command", dir: "/srv/" + strings.Repeat("a", 300), path: true},
		{name: "a folder too long to name", dir: "/srv/" + strings.Repeat("a", 600)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := host.CodeModeHostText(tt.dir, "0.179.0")
			if len(got) > 500 {
				t.Errorf("%d bytes: %q", len(got), got)
			}
			whole := strings.Contains(got, "curl ") && strings.HasSuffix(got, "-C '"+tt.dir+"' --strip-components=1 --no-same-owner bin/"+second)
			if whole != tt.command || strings.Contains(got, "curl") != tt.command {
				t.Errorf("command = %v, want %v: %q", whole, tt.command, got)
			}
			if tt.path && !strings.Contains(got, tt.dir+"/"+second) {
				t.Errorf("the path is not named: %q", got)
			}
			if !tt.command && !strings.Contains(got, "add the file from the same Codex release") {
				t.Errorf("no hint: %q", got)
			}
		})
	}
}
