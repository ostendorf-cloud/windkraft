// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// reportIndexes tells the server the decision records and the concept of the
// repositories it asked for and that this run prepared. An error is logged and
// does not fail the run. A report that does not go out is not kept: the next
// run makes it again.
func (r *Runner) reportIndexes(ctx context.Context, run *run, f *wire.Start, prep workspace.Prepared) {
	own, err := wire.ParseRepository(f.RepositoryURL)
	if err != nil {
		return
	}
	for _, want := range f.IndexRepositories {
		repo, err := wire.ParseRepository(want.RepositoryURL)
		if err != nil {
			continue
		}
		branch := f.DefaultBranch
		if repo.Key() != own.Key() {
			i := slices.IndexFunc(f.ReadonlyRepositories, func(ro wire.ReadonlyRepository) bool {
				other, err := wire.ParseRepository(ro.RepositoryURL)
				return err == nil && other.Key() == repo.Key()
			})
			if i < 0 || !slices.Contains(prep.ReadonlyPrepared, repo.Key()) {
				continue
			}
			branch = f.ReadonlyRepositories[i].DefaultBranch
		}
		index, err := r.o.Workspace.ReadIndex(ctx, want.RepositoryURL, branch, want.Commit)
		if err != nil {
			run.log.Warn("read the decision records", "repository", repo.Slug(), "error", err)
			continue
		}
		if index == nil {
			continue
		}
		report, err := indexReport(run, want.RepositoryURL, index)
		if err != nil {
			run.log.Warn("report the decision records", "repository", repo.Slug(), "error", err)
			continue
		}
		if !r.sendNow(report) {
			run.log.Warn("the report of the decision records did not go out", "repository", repo.Slug())
		}
	}
}

// indexReport makes the frame of an index. Each text goes through the secret
// filter of the run without reporting a secret: the text was committed before.
// The files are taken in their order while the frame stays within its limit,
// and the others are named as over it.
func indexReport(run *run, repositoryURL string, index *workspace.Index) (wire.RepositoryIndex, error) {
	report := wire.RepositoryIndex{
		Type: wire.TypeRepositoryIndex, RunID: run.id, RepositoryURL: repositoryURL, Commit: index.Commit,
		Files: []wire.IndexFile{}, Skipped: slices.Clone(index.Skipped),
	}
	// The frame is measured with every file as not read. A file that fits takes
	// the place of its entry.
	entries := make([]int, len(index.Files))
	all := report
	for i, f := range index.Files {
		entry := wire.SkippedFile{Path: f.Path, Reason: wire.SkipOverLimit}
		size, err := encodedSize(entry)
		if err != nil {
			return wire.RepositoryIndex{}, err
		}
		entries[i] = size
		all.Skipped = append(all.Skipped, entry)
	}
	total, err := encodedSize(all)
	if err != nil {
		return wire.RepositoryIndex{}, err
	}
	for i, f := range index.Files {
		f.Content, _ = run.secretSet().Redact(f.Content)
		size, err := encodedSize(f)
		if err != nil {
			return wire.RepositoryIndex{}, err
		}
		// One more byte for the comma between two entries.
		if total-entries[i]+size+1 > wire.MaxTextFrame {
			report.Skipped = append(report.Skipped, wire.SkippedFile{Path: f.Path, Reason: wire.SkipOverLimit})
			continue
		}
		total += size + 1 - entries[i]
		report.Files = append(report.Files, f)
	}
	return report, nil
}

// encodedSize is the number of bytes of a value in a frame.
func encodedSize(v any) (int, error) {
	var n countWriter
	enc := json.NewEncoder(&n)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return 0, fmt.Errorf("encode frame: %w", err)
	}
	return int(n) - 1, nil // Without the line end.
}

type countWriter int

func (c *countWriter) Write(p []byte) (int, error) {
	*c += countWriter(len(p))
	return len(p), nil
}
