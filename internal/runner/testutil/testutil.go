// SPDX-License-Identifier: Elastic-2.0

// Package testutil holds helpers for the tests of the runner: test programs
// built with go build and a local git repository that stands in for GitHub.
package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

var (
	toolMu  sync.Mutex
	toolDir string
	built   = map[string]string{}
)

// Main is for TestMain: it runs the tests and removes the built programs.
//
// An agent of windkraft that works on this repository runs these tests inside
// its own run. The variables of that run go first: a test that starts the fake
// agent must never read the real brief or write the real result file, because
// the runner ends the session of the agent when that file appears.
func Main(m *testing.M) {
	for _, kv := range os.Environ() {
		if name, _, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(name, "WINDKRAFT_") {
			_ = os.Unsetenv(name)
		}
	}
	code := m.Run()
	Cleanup()
	os.Exit(code)
}

// Cleanup removes the built programs. A package that has its own TestMain
// calls it after the tests.
func Cleanup() {
	toolMu.Lock()
	if toolDir != "" {
		_ = os.RemoveAll(toolDir)
	}
	toolMu.Unlock()
}

// BuildTool builds a program of internal/runner/testdata with go build and
// returns its path. The result is cached for the test binary. The package
// under test must call Main in its TestMain.
func BuildTool(t *testing.T, name string) string {
	t.Helper()
	toolMu.Lock()
	defer toolMu.Unlock()
	if p, ok := built[name]; ok {
		return p
	}
	if toolDir == "" {
		dir, err := os.MkdirTemp("", "windkraft-runner-tools-")
		if err != nil {
			t.Fatal(err)
		}
		toolDir = dir
	}
	out := filepath.Join(toolDir, name+exeSuffix())
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", out, "./internal/runner/testdata/"+name) //nolint:gosec // a fixed program, the name is a constant of the tests
	cmd.Dir = moduleRoot(t)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", name, err, b)
	}
	built[name] = out
	return out
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// InstallTool copies a built program into dir under name and returns the path. A link would
// need rights that Windows gives only to administrators, and Windows finds a program by its
// .exe suffix, so the copy has it there.
func InstallTool(t *testing.T, tool, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(tool) //nolint:gosec // the path comes from BuildTool
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, name+exeSuffix())
	if err := os.WriteFile(dst, data, 0o700); err != nil { //nolint:gosec // an executable test program in a test directory
		t.Fatal(err)
	}
	return dst
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot find the module root")
	}
	// <root>/internal/runner/testutil/testutil.go
	return filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(file))))
}
