// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// killedGit puts a git first on the PATH that kills itself on ls-remote while
// the returned flag file exists, like a git that is killed at its time limit.
func killedGit(t *testing.T) (flag string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	flag = filepath.Join(dir, "killed")
	if err := os.WriteFile(flag, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nif [ \"$1\" = ls-remote ] && [ -e '" + flag + "' ]; then kill -9 $$; fi\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700); err != nil { //nolint:gosec // the shim must run
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return flag
}

func TestTheCheckDoesNotPassWhenGitGivesNoAnswer(t *testing.T) {
	flag := killedGit(t)
	results := make(chan bool, 100)
	g := newRig(t, checked(results))
	g.srv.notReady = &wire.NotReadyCheck{RepositoryURL: "https://github.com/example/shop"}
	g.start()
	awaitResult(t, results, false)
	g.srv.mu.Lock()
	ready := g.srv.ready
	g.srv.mu.Unlock()
	if ready != 0 {
		t.Fatal("ready although git gave no answer")
	}
	if err := os.Remove(flag); err != nil {
		t.Fatal(err)
	}
	awaitResult(t, results, true)
	g.srv.waitFor("a ready frame", func() bool { return g.srv.ready == 1 })
}

func TestTheCheckPassesForARepositoryThatIsGone(t *testing.T) {
	results := make(chan bool, 100)
	g := newRig(t, checked(results))
	g.srv.notReady = &wire.NotReadyCheck{RepositoryURL: "https://github.com/example/gone"}
	g.start()
	awaitResult(t, results, true)
	g.srv.waitFor("a ready frame", func() bool { return g.srv.ready == 1 })
}
