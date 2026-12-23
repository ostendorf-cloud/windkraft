// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// readsToo is a box that reads one more directory, as every box reads /etc.
type readsToo struct {
	boundary.Boundary
	dir string
}

func (r readsToo) Command(ctx context.Context, box boundary.Box, path string, args ...string) (*boundary.Command, error) {
	box.Read = append(box.Read, r.dir)
	return r.Boundary.Command(ctx, box, path, args...)
}

// What git runs for a clone gets no file the runner hides and no network. Not
// parallel: GitRemote sets the configuration of git for the process.
func TestTheGitOfACloneSeesNoHiddenFileAndNoNetwork(t *testing.T) {
	sandbox := boundary.New()
	if err := sandbox.Probe(t.Context()); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal(err)
		}
		t.Skipf("no box on this host: %v", err)
	}
	remote := testutil.GitRemote(t, "example", "shop")
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	system := t.TempDir()
	if err := os.Mkdir(filepath.Join(system, "secrets"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(system, "secrets", "token"), "secret-of-the-runner\n")
	// The runner may know a file by a link to it.
	link := filepath.Join(system, "linked")
	write(t, filepath.Join(system, "elsewhere"), "secret-behind-a-link\n")
	if err := os.Symlink("elsewhere", link); err != nil {
		t.Fatal(err)
	}
	ws.Boundary = boundary.Select(readsToo{sandbox, system}, false, filepath.Join(system, "secrets"), link)

	taskID := uuid.New()
	p, err := ws.Prepare(t.Context(), input(taskID, 7))
	if err != nil {
		t.Fatal(err)
	}
	filter := filepath.Join(p.Worktree, ".git", "probe.sh")
	seen := filepath.Join(p.Worktree, ".git", "seen")
	script := "#!/bin/sh\n{ cat '" + system + "/secrets/token' '" + system + "/elsewhere'; readlink /proc/self/ns/net; } >>'" + seen + "' 2>/dev/null\ncat\n"
	if err := os.WriteFile(filter, []byte(script), 0o700); err != nil { //nolint:gosec // a filter must run
		t.Fatal(err)
	}
	testutil.Git(t, p.Worktree, "config", "filter.x.clean", filter)
	testutil.Git(t, p.Worktree, "config", "filter.x.smudge", filter)
	write(t, filepath.Join(p.Worktree, ".git", "info", "attributes"), "* filter=x\n")
	// The default branch moves on, so the next run checks files out in the clone.
	other := filepath.Join(t.TempDir(), "other")
	testutil.Git(t, ws.Root(), "clone", "--quiet", remote, other)
	write(t, filepath.Join(other, "README.md"), "moved on\n")
	testutil.Git(t, other, "commit", "--quiet", "-am", "docs: move on")
	testutil.Git(t, other, "push", "--quiet", "origin", "main")

	next := input(taskID, 7)
	next.BranchPushed = false
	if _, err := ws.Prepare(t.Context(), next); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(seen) //nolint:gosec // a file of the test
	if err != nil {
		t.Fatalf("the filter did not run, so the test proves nothing: %v", err)
	}
	if strings.Contains(string(data), "secret-") {
		t.Errorf("git of the clone read a hidden file:\n%s", data)
	}
	host, err := os.Readlink("/proc/self/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "net:[") || strings.Contains(string(data), host) {
		t.Errorf("git of the clone ran in the network of the host %s:\n%s", host, data)
	}
}
