// SPDX-License-Identifier: Elastic-2.0

// The preflight judges only an ELF or Mach-O program, and Windows finds a
// program only by its extension, so it reports nothing there. These tests need
// the other systems.

//go:build !windows

package host_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
)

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
			found := host.Preflight(t.Context(), s.exec, host.Input{Agents: []host.Agent{{Type: "codex", Program: program}}, Dir: t.TempDir()})
			// A missing second program stops only Codex runs.
			if len(found.Problems) != 0 {
				t.Fatalf("problems of the host = %q, want none", found.Problems)
			}
			got := found.AgentOnly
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
