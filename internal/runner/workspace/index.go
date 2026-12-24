// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// Index is what the default branch of a repository holds of decision records
// and the concept, as the files are.
type Index struct {
	Commit string
	// Files starts with the concept, then come the records from the highest
	// number down.
	Files   []wire.IndexFile
	Skipped []wire.SkippedFile
}

type indexEntry struct {
	path, object string
	size         int64
}

// ReadIndex reads the decision records and the concept of the default branch
// from the mirror of a repository, never from a worktree: an agent cannot
// change what is read. It returns nil when the default branch is at the commit
// known. The repository must have a mirror. It takes at most the short timeout
// of git, the wait for the lock of the repository included.
func (w *Workspace) ReadIndex(ctx context.Context, repositoryURL, defaultBranch, known string) (*Index, error) {
	repo, err := wire.ParseRepository(repositoryURL)
	if err != nil {
		return nil, err
	}
	if !wire.ValidBranch(defaultBranch) {
		return nil, errors.New("default branch is not valid")
	}
	dir, err := w.repoDir(repo)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, gitQuickTimeout)
	defer cancel()
	release, err := w.lockContext(ctx, repo.Key())
	if err != nil {
		return nil, err
	}
	defer release()

	commit, err := w.revParse(ctx, dir, "refs/remotes/origin/"+defaultBranch)
	if err != nil {
		return nil, err
	}
	if commit == known {
		return nil, nil //nolint:nilnil // Nothing changed is an answer.
	}
	listing, err := w.gitOutput(ctx, gitQuickTimeout, dir, "ls-tree", "-l", "-z", commit, "--", wire.ConceptFile, wire.DecisionsDir+"/")
	if err != nil {
		return nil, err
	}
	concept, records := indexEntries(listing)

	index := &Index{Commit: commit, Files: []wire.IndexFile{}, Skipped: []wire.SkippedFile{}}
	skip := func(path, reason string) {
		if len(index.Skipped) < wire.MaxIndexSkipped {
			index.Skipped = append(index.Skipped, wire.SkippedFile{Path: path, Reason: reason})
		}
	}
	var read []indexEntry
	if concept != nil {
		if concept.size > wire.MaxIndexFile {
			skip(concept.path, wire.SkipTooLarge)
		} else {
			read = append(read, *concept)
		}
	}
	count := 0
	for _, e := range records {
		switch {
		case e.size > wire.MaxIndexFile:
			skip(e.path, wire.SkipTooLarge)
		case count == wire.MaxDecisionRecords:
			skip(e.path, wire.SkipOverLimit)
		default:
			count++
			read = append(read, e)
		}
	}
	if len(read) == 0 {
		return index, nil
	}
	var names strings.Builder
	for _, e := range read {
		names.WriteString(e.object + "\n")
	}
	out, err := w.gitInput(ctx, gitQuickTimeout, dir, strings.NewReader(names.String()), "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	for _, e := range read {
		// Each object is "<name> blob <size>\n<content>\n".
		header, rest, ok := strings.Cut(out, "\n")
		if !ok || !strings.HasPrefix(header, e.object+" blob ") || int64(len(rest)) <= e.size {
			return nil, fmt.Errorf("git cat-file: unexpected answer for %s", e.path)
		}
		index.Files = append(index.Files, wire.IndexFile{Path: e.path, Content: rest[:e.size]})
		out = rest[e.size+1:]
	}
	return index, nil
}

// indexEntries reads the output of "git ls-tree -l -z". A symbolic link, a
// submodule, a folder and a file of another name are left out. The records
// come from the highest number down.
func indexEntries(listing string) (concept *indexEntry, records []indexEntry) {
	for _, line := range strings.Split(listing, "\x00") {
		meta, path, ok := strings.Cut(line, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 4 || (fields[0] != "100644" && fields[0] != "100755") || !wire.IndexPath(path) {
			continue
		}
		size, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil || size < 0 {
			continue
		}
		e := indexEntry{path: path, object: fields[2], size: size}
		if path == wire.ConceptFile {
			concept = &e
		} else {
			records = append(records, e)
		}
	}
	slices.SortFunc(records, func(a, b indexEntry) int { return strings.Compare(b.path, a.path) })
	return concept, records
}

// lockContext takes the lock of one repository, or gives up when ctx ends.
func (w *Workspace) lockContext(ctx context.Context, key string) (func(), error) {
	w.mu.Lock()
	l, ok := w.locks[key]
	if !ok {
		l = &sync.Mutex{}
		w.locks[key] = l
	}
	w.mu.Unlock()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for !l.TryLock() {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("wait for the repository: %w", ctx.Err())
		case <-tick.C:
		}
	}
	return l.Unlock, nil
}
