// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"slices"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestARunReportsTheIndexBeforeTheAgentStarts(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	// The remote has no record and no concept: the report says so. A repository
	// the run did not prepare is left out and does not fail the run.
	start, fin := runOne(t, g, "mode=ok\n", func(s *wire.Start) {
		s.IndexRepositories = []wire.IndexRepository{
			{RepositoryURL: "https://github.com/example/shop"},
			{RepositoryURL: "https://github.com/example/unknown"},
		}
	})
	if fin.Error != nil {
		t.Fatalf("finished with %s", *fin.Error)
	}
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if len(g.srv.indexes) != 1 {
		t.Fatalf("reports = %+v", g.srv.indexes)
	}
	got := g.srv.indexes[0]
	if got.RunID != start.RunID || got.RepositoryURL != "https://github.com/example/shop" || !wire.IsCommit(got.Commit) || len(got.Files) != 0 {
		t.Errorf("report = %+v", got)
	}
	index := slices.Index(g.srv.frames, "repository_index "+start.RunID.String())
	started := slices.Index(g.srv.frames, "started "+start.RunID.String())
	if index < 0 || started < index {
		t.Errorf("frames = %v", g.srv.frames)
	}
}

func TestARunGoesOnWhenTheIndexCannotBeRead(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	// The task branch is on the remote, so the workspace is prepared without the
	// default branch, which the mirror does not have.
	_, fin := runOne(t, g, "mode=ok\n", func(s *wire.Start) {
		g.git(g.remote, "branch", s.Branch, "main")
		s.BranchPushed = true
		s.DefaultBranch = "gone"
		s.IndexRepositories = []wire.IndexRepository{{RepositoryURL: s.RepositoryURL}}
	})
	if fin.Error != nil {
		t.Fatalf("finished with %s", *fin.Error)
	}
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if len(g.srv.indexes) != 0 {
		t.Errorf("reports = %+v", g.srv.indexes)
	}
}
