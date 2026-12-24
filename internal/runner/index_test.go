// SPDX-License-Identifier: Elastic-2.0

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
	// the run did not prepare and one whose branch cannot be read are left out,
	// and neither fails the run.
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
