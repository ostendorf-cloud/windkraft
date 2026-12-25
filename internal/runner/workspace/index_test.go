// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// commitFiles commits files in dir and pushes its HEAD to a branch.
func (h *host) commitFiles(t *testing.T, dir, branch string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, path, content)
	}
	h.git(t, dir, "add", "--all")
	h.git(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.org", "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "files")
	h.git(t, dir, "push", "--quiet", "origin", "HEAD:refs/heads/"+branch)
}

func TestReadIndexReadsTheDefaultBranchOnly(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	seed := filepath.Join(t.TempDir(), "seed")
	h.git(t, t.TempDir(), "clone", "--quiet", h.remote, seed)
	if runtime.GOOS != "windows" {
		if err := os.MkdirAll(filepath.Join(seed, "decisions"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../README.md", filepath.Join(seed, "decisions", "0004-link.md")); err != nil {
			t.Fatal(err)
		}
	}
	h.commitFiles(t, seed, "main", map[string]string{
		"CONCEPT.md":              "# Shop\n",
		"decisions/0001-first.md": "one",
		"decisions/0002-big.md":   strings.Repeat("a", wire.MaxIndexFile+1),
		"decisions/0003-third.md": "three",
		"decisions/sub/0005-x.md": "nested",
		"decisions/README.md":     "no record",
	})
	ws := h.workspace(t)
	ctx := context.Background()
	in := input(uuid.New(), 3)
	p, err := ws.Prepare(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	// What the task branch and the worktree hold is not reported.
	h.commitFiles(t, p.Worktree, in.Branch, map[string]string{"decisions/0006-branch.md": "branch", "CONCEPT.md": "# Changed\n"})
	write(t, filepath.Join(p.Worktree, "decisions", "0007-dirty.md"), "dirty")

	index, err := ws.ReadIndex(ctx, repoURL, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, f := range index.Files {
		files = append(files, f.Path+"="+f.Content)
	}
	want := []string{"CONCEPT.md=# Shop\n", "decisions/0003-third.md=three", "decisions/0001-first.md=one"}
	if !slices.Equal(files, want) {
		t.Errorf("files = %q, want %q", files, want)
	}
	if len(index.Skipped) != 1 || index.Skipped[0] != (wire.SkippedFile{Path: "decisions/0002-big.md", Reason: wire.SkipTooLarge}) {
		t.Errorf("skipped = %+v", index.Skipped)
	}
	if !wire.IsCommit(index.Commit) {
		t.Errorf("commit = %q", index.Commit)
	}

	same, err := ws.ReadIndex(ctx, repoURL, "main", index.Commit)
	if err != nil || same != nil {
		t.Errorf("a known commit gives %+v, %v", same, err)
	}
	if _, err := ws.ReadIndex(ctx, repoURL, "gone", ""); err == nil {
		t.Error("a missing branch gives no error")
	}
}
