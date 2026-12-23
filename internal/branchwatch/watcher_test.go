// SPDX-License-Identifier: Elastic-2.0

package branchwatch

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/githubapp"
)

type fakeProjects []sqlcgen.ListWatchedProjectsRow

func (f fakeProjects) ListWatchedProjects(context.Context) ([]sqlcgen.ListWatchedProjectsRow, error) {
	return f, nil
}

type fakeGitHub struct{ looks []string }

func (f *fakeGitHub) Look(_ context.Context, owner, repo, branch string) (githubapp.Head, error) {
	f.looks = append(f.looks, owner+"/"+repo+"@"+branch)
	switch repo {
	case "gone":
		return githubapp.Head{}, githubapp.ErrNotInstalled
	case "down":
		return githubapp.Head{}, errors.New("GitHub does not answer")
	}
	return githubapp.Head{SHA: "abc", Runs: []githubapp.CheckRun{{Name: "test", Status: "completed", Conclusion: "success"}}}, nil
}

type fakeEngine map[uuid.UUID]engine.BranchLook

func (f fakeEngine) DefaultBranchSeen(_ context.Context, id uuid.UUID, look engine.BranchLook) error {
	f[id] = look
	return errors.New("an error of one project stops no other")
}

func TestOneLookPerRepositoryAndBranch(t *testing.T) {
	t.Parallel()
	a, b, gone, down := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	github, seen := &fakeGitHub{}, fakeEngine{}
	w := New(fakeProjects{
		{ID: a, RepositoryUrl: "https://github.com/o/r", DefaultBranch: "main"},
		{ID: b, RepositoryUrl: "git@github.com:O/R.git", DefaultBranch: "main"},
		{ID: gone, RepositoryUrl: "https://github.com/o/gone", DefaultBranch: "main"},
		{ID: down, RepositoryUrl: "https://github.com/o/down", DefaultBranch: "main"},
	}, github, seen, time.Hour, slog.New(slog.DiscardHandler))

	w.pass(context.Background(), true)
	if len(github.looks) != 3 || len(seen) != 4 {
		t.Fatalf("looks = %v, projects = %d", github.looks, len(seen))
	}
	if seen[b].RepositoryURL != "git@github.com:O/R.git" || seen[b].HeadSHA != "abc" || !seen[gone].NoAccess || seen[down].Error == "" {
		t.Errorf("seen = %+v", seen)
	}

	// Many wakes make one look, and only for what they name.
	github.looks = nil
	w.Project(a)
	w.Project(a)
	w.Repository("o", "R")
	w.pass(context.Background(), false)
	if len(github.looks) != 1 {
		t.Errorf("looks = %v", github.looks)
	}
	w.pass(context.Background(), false)
	if len(github.looks) != 1 {
		t.Errorf("a pass without a wake looked: %v", github.looks)
	}
}
