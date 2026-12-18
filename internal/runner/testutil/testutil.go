// SPDX-License-Identifier: Elastic-2.0

// Package testutil holds helpers for the tests of the runner: test programs
// built with go build and a local git repository that stands in for GitHub.
package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

var (
	toolMu  sync.Mutex
	toolDir string
	built   = map[string]string{}
)

// Main is for TestMain: it runs the tests and removes the built programs.
func Main(m *testing.M) {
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
	out := filepath.Join(toolDir, name)
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", out, "./internal/runner/testdata/"+name) //nolint:gosec // a fixed program, the name is a constant of the tests
	cmd.Dir = moduleRoot(t)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", name, err, b)
	}
	built[name] = out
	return out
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
