// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package host_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
)

// fakeInstalls is a mise whose `install` always ends with code 0 and leaves the
// folders as they are. Only a forced install fills one. `ls` is the real one.
type fakeInstalls struct {
	t    *testing.T
	root string
	// tools is what `mise ls` lists, by name.
	tools map[string][]map[string]any
	// list replaces the answer of `mise ls`.
	list *checks.Output
	// force replaces what a forced install does.
	force func(ctx context.Context, selector string) (checks.Output, error)
	// forced are the selectors of the forced installs in their order.
	forced []string
	locked bool
}

func newFakeInstalls(t *testing.T) *fakeInstalls {
	return &fakeInstalls{t: t, root: t.TempDir(), tools: map[string][]map[string]any{}}
}

func (m *fakeInstalls) path(selector string) string {
	return filepath.Join(m.root, strings.ReplaceAll(selector, "/", "-"))
}

// add lists an installed version whose folder holds entries.
func (m *fakeInstalls) add(tool, version string, entries ...string) {
	m.t.Helper()
	dir := m.path(tool + "@" + version)
	if err := os.Mkdir(dir, 0o700); err != nil {
		m.t.Fatal(err)
	}
	for _, name := range entries {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			m.t.Fatal(err)
		}
	}
	m.tools[tool] = append(m.tools[tool], map[string]any{"version": version, "installed": true, "install_path": dir})
}

func (m *fakeInstalls) exec(ctx context.Context, name string, args ...string) (checks.Output, error) {
	if !m.locked {
		m.t.Errorf("%s %q runs without the lock", name, args)
	}
	if err := ctx.Err(); err != nil {
		return checks.Output{}, err
	}
	if name == "ls" {
		return checks.OSExec(m.root)(ctx, name, args...)
	}
	if name != "mise" || len(args) < 3 || args[0] != "-C" {
		return checks.Output{}, fmt.Errorf("unknown call %s %q", name, args)
	}
	switch args = args[2:]; {
	case slices.Equal(args, []string{"install"}):
		return checks.Output{}, nil
	case slices.Equal(args, []string{"ls", "--current", "--json"}):
		if m.list != nil {
			return *m.list, nil
		}
		data, err := json.Marshal(m.tools)
		return checks.Output{Stdout: string(data)}, err
	case len(args) == 4 && slices.Equal(args[:3], []string{"install", "--force", "--"}):
		m.forced = append(m.forced, args[3])
		if m.force != nil {
			return m.force(ctx, args[3])
		}
		return checks.Output{}, os.WriteFile(filepath.Join(m.path(args[3]), "bin"), nil, 0o600)
	}
	return checks.Output{}, fmt.Errorf("unknown call mise %q", args)
}

func (m *fakeInstalls) preflight(ctx context.Context) host.RepositoryResult {
	m.t.Helper()
	worktree := miseWorktree(m.t)
	git := func(context.Context, string, ...string) (checks.Output, error) {
		if m.locked {
			m.t.Error("the lock is held outside the install")
		}
		return checks.Output{}, nil
	}
	result := host.RepositoryPreflight(ctx, git, m.exec, host.Checkout{
		Worktree: worktree, Mirror: worktree, Ref: "HEAD", RunID: "run1",
		LockInstall: func(context.Context) (func(), error) {
			m.locked = true
			return func() { m.locked = false }, nil
		},
	})
	if m.locked {
		m.t.Error("the lock is not released")
	}
	return result
}

func TestAnEmptyToolFolderIsRepairedOnce(t *testing.T) {
	t.Parallel()
	const (
		vuln  = "go:golang.org/x/vuln/cmd/govulncheck"
		shell = "$(touch pwned); rm *"
	)
	m := newFakeInstalls(t)
	m.add(vuln, "1.11.0")
	m.add("oapi-codegen", "2.9.0")
	m.add("go", "1.27.5", "bin")
	m.add("go", "1.26.0")
	m.add("hidden", "1.0.0", ".only")
	m.add("--yes", "1 0")
	m.add("odd", shell)
	// Tools of the host have no folder of mise.
	m.tools["node"] = []map[string]any{{"version": "system", "installed": true, "install_path": m.root + "/none"}}
	m.tools["python"] = []map[string]any{{"version": "path:/opt/python", "installed": true, "install_path": m.root + "/none"}}

	if result := m.preflight(t.Context()); len(result.Problems) != 0 {
		t.Fatalf("problems = %q", result.Problems)
	}
	// The tool that builds others comes before the tool of a backend.
	want := []string{"--yes@1 0", "go@1.26.0", "oapi-codegen@2.9.0", "odd@" + shell, vuln + "@1.11.0"}
	if diff := cmp.Diff(want, m.forced); diff != "" {
		t.Errorf("forced installs (-want +got):\n%s", diff)
	}
	m.forced = nil
	if result := m.preflight(t.Context()); len(result.Problems) != 0 || len(m.forced) != 0 {
		t.Errorf("the second run: problems = %q, forced installs = %q, want none", result.Problems, m.forced)
	}
}

func TestAToolThatStaysUnusableRefusesTheRun(t *testing.T) {
	t.Parallel()
	entry := func(fields string) *checks.Output {
		return &checks.Output{Stdout: `{"task":[{` + fields + `}]}`}
	}
	tests := []struct {
		name   string
		setUp  func(*fakeInstalls)
		want   []string
		forced []string
		cause  gen.RunnerNotReadyCause
	}{
		{
			name: "the folder stays empty",
			setUp: func(m *fakeInstalls) {
				m.add("task", "3.55.0")
				m.force = func(context.Context, string) (checks.Output, error) { return checks.Output{}, nil }
			},
			want:   []string{"the folder of task@3.55.0 is still empty after mise install --force"},
			forced: []string{"task@3.55.0"},
		},
		{
			name: "a failed forced install is not repeated and the next tool is repaired",
			setUp: func(m *fakeInstalls) {
				m.add("sqlc", "1.31.1")
				m.add("task", "3.55.0")
				m.force = func(_ context.Context, selector string) (checks.Output, error) {
					if selector == "sqlc@1.31.1" {
						return checks.Output{ExitCode: 1, Stderr: "curl: (6) Could not resolve host: example.com\n"}, nil
					}
					return checks.Output{}, os.WriteFile(filepath.Join(m.path(selector), "bin"), nil, 0o600)
				}
			},
			want:   []string{"the folder of sqlc@1.31.1 was empty and mise install --force failed: curl: (6) Could not resolve host: example.com"},
			forced: []string{"sqlc@1.31.1", "task@3.55.0"},
			cause:  gen.Network,
		},
		{
			name: "the folder is gone",
			setUp: func(m *fakeInstalls) {
				m.add("task", "3.55.0")
				if err := os.Remove(m.path("task@3.55.0")); err != nil {
					m.t.Fatal(err)
				}
			},
			want: []string{"the folder of task@3.55.0 cannot be read: "},
		},
		{
			name: "a file is no folder",
			setUp: func(m *fakeInstalls) {
				m.add("task", "3.55.0", "file")
				m.tools["task"][0]["install_path"] = filepath.Join(m.path("task@3.55.0"), "file")
			},
			want: []string{"the folder of task@3.55.0 cannot be read: "},
		},
		{
			name:  "the list fails",
			setUp: func(m *fakeInstalls) { m.list = &checks.Output{ExitCode: 1, Stderr: "mise ERROR no config\n"} },
			want:  []string{"mise cannot list the tools of the repository: mise ERROR no config"},
		},
		{
			name:  "the list is no JSON",
			setUp: func(m *fakeInstalls) { m.list = &checks.Output{Stdout: "hunter2"} },
			want:  []string{"the tools of the repository cannot be checked: mise ls gave no valid list"},
		},
		{
			name:  "the list is null",
			setUp: func(m *fakeInstalls) { m.list = &checks.Output{Stdout: "null"} },
			want:  []string{"the tools of the repository cannot be checked: mise ls gave no valid list"},
		},
		{
			name:  "a tool without a version",
			setUp: func(m *fakeInstalls) { m.list = entry(`"installed":true,"install_path":"/x"`) },
			want:  []string{"the tools of the repository cannot be checked: mise ls gave a tool without a name or a version"},
		},
		{
			name:  "a tool without a folder",
			setUp: func(m *fakeInstalls) { m.list = entry(`"version":"3.55.0","installed":true`) },
			want:  []string{"the tools of the repository cannot be checked: mise ls gave no folder for task@3.55.0"},
		},
		{
			name:  "a tool that is not installed",
			setUp: func(m *fakeInstalls) { m.list = entry(`"version":"3.55.0","installed":false,"install_path":"/x"`) },
			want:  []string{"the tools of the repository cannot be checked: task@3.55.0 is not installed after mise install"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := newFakeInstalls(t)
			tt.setUp(m)
			result := m.preflight(t.Context())
			if len(result.Problems) != len(tt.want) {
				t.Fatalf("problems = %q, want %q", result.Problems, tt.want)
			}
			for i, want := range tt.want {
				if !strings.HasPrefix(result.Problems[i], want) {
					t.Errorf("problem = %q, want it to start with %q", result.Problems[i], want)
				}
			}
			if result.Cause != tt.cause {
				t.Errorf("cause = %q, want %q", result.Cause, tt.cause)
			}
			if diff := cmp.Diff(tt.forced, m.forced); diff != "" {
				t.Errorf("forced installs (-want +got):\n%s", diff)
			}
		})
	}
}

func TestACanceledRepairEndsTheCheckOfTheTools(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m := newFakeInstalls(t)
	m.add("sqlc", "1.31.1")
	m.add("task", "3.55.0")
	m.force = func(ctx context.Context, _ string) (checks.Output, error) {
		cancel()
		<-ctx.Done()
		return checks.Output{}, ctx.Err()
	}
	result := m.preflight(ctx)
	want := []string{"the folder of sqlc@1.31.1 was empty and mise install --force failed: " + context.Canceled.Error()}
	if diff := cmp.Diff(want, result.Problems); diff != "" {
		t.Errorf("problems (-want +got):\n%s", diff)
	}
	if len(m.forced) != 1 {
		t.Errorf("forced %q, want no install after the end of the run", m.forced)
	}
}
